// ESPHome Native API. Protocol IDs and protobuf schema from the pinned LVA tree.
// All connections and audio transitions are serialized on the panel thread.
#include "assist.hpp"
#include "device.hpp"
#include "protocol/proto_ids.h"
#include "speaker.hpp"
#include "wire.pb-c.h"
#include <algorithm>
#include <arpa/inet.h>
#include <bit>
#include <chrono>
#include <cmath>
#include <cstring>
#include <fstream>
#include <iostream>
#include <ifaddrs.h>
#include <netinet/tcp.h>
#include <noise/protocol.h>
#include <sodium.h>
#include <stdexcept>
#include <sys/socket.h>
#include <unistd.h>
#include <vector>
#include <webrtc/common_audio/vad/include/webrtc_vad.h>
using namespace lva::proto;
using namespace std::chrono_literals;
using Time = std::chrono::steady_clock;
using Bytes = std::vector<uint8_t>;
namespace {
void verify(bool ok, const char *msg) {
    if (!ok)
        throw std::runtime_error(msg);
}
void check(int rc) {
    verify(rc == NOISE_ERROR_NONE, "noise");
}
#ifdef ASTRA_FLEET
char hostname[64], mac[18], device[96], peer[INET_ADDRSTRLEN];
char project[] = "dimensi.astra-mini", version[] = "1.2.0",
     vendor[] = "VK", board[] = "Capsula Mini A113X";
in_addr stationAddress() {
    std::ifstream config("/etc/astra-mini.conf");
    config.getline(peer, sizeof peer);
    config.getline(device, sizeof device);
    in_addr address{};
    verify(config && *device && inet_pton(AF_INET, peer, &address) == 1, "station profile");
    verify(!gethostname(hostname, sizeof hostname) && !strncmp(hostname, "astra-", 6), "node");
    std::ifstream wlan("/sys/class/net/wlan0/address");
    wlan.getline(mac, sizeof mac);
    verify(wlan && strlen(mac) == 17 && strcmp(mac, "00:00:00:00:00:00"), "wlan mac");
    for (auto &c : mac)
        if (c >= 'a' && c <= 'f')
            c -= 'a' - 'A';
    ifaddrs *head = nullptr;
    verify(!getifaddrs(&head), "interfaces");
    std::unique_ptr<ifaddrs, decltype(&freeifaddrs)> owner(head, freeifaddrs);
    for (auto *p = head; p; p = p->ifa_next)
        if (p->ifa_addr && p->ifa_addr->sa_family == AF_INET && !strcmp(p->ifa_name, "wlan0"))
            return reinterpret_cast<sockaddr_in *>(p->ifa_addr)->sin_addr;
    throw std::runtime_error("waiting for wlan0");
}
#define ASTRA_PEER peer
#else
char hostname[] = "astra-mini", mac[] = ASTRA_MAC;
char project[] = "dimensi.astra-mini", version[] = "1.2.0", device[] = "Капсула Мини",
     vendor[] = "VK", board[] = "Capsula Mini A113X";
#endif
char word[] = "Астра";
const uint32_t caps = 1 | 2 | 4;
template <class M> auto decode(const ProtobufCMessageDescriptor &desc, std::span<uint8_t> payload) {
    auto *x = protobuf_c_message_unpack(&desc, nullptr, payload.size(), payload.data());
    verify(x != nullptr, "protobuf");
    return std::unique_ptr<M, void (*)(M *)>(reinterpret_cast<M *>(x), [](M *t) {
        protobuf_c_message_free_unpacked(&t->base, nullptr);
    });
}
} // namespace
struct Assist::Impl {
    int listener = -1, fd = -1;
    bool bench = false, hello = false, sub = false, run = false, acceptAudio = false,
         stream = false, played = false, finished = false, expectTts = false;
    uint32_t sent = 0, received = 0;
    std::string conversation;
    Time::time_point since, lastRx, deadline, lastPing, quietUntil;
    Notify notify;
    static constexpr uint32_t playerKey = 0x4d494e49, sourceKey = 0x53524331,
                              temperatureKey = 0x54454d50;
    Action action;
    std::string source, playback;
    int volume = -1;
    bool states = false, collecting = false, ready = false;
    static constexpr uint32_t labKey = 0x4c414231, readyKey = 0x4d494331;
    std::array<uint8_t, 32> key{};
    Bytes incoming;
    NoiseCipherState *tx = nullptr, *rx = nullptr;
    Speaker speaker;
    std::unique_ptr<VadInst, decltype(&WebRtcVad_Free)> vad{WebRtcVad_Create(), WebRtcVad_Free};
    unsigned speech = 0;
    // Track only the room level, never idle PCM. Candidate audio starts
    // at the first positive speech frame inside an active follow-up.
    double floor = 175;
    bool prepared = false;
    bool wantsReply = false, waitingForSpeech = false;
    std::array<Frame, 16> candidate{};
    size_t used = 0;
    void clearCandidate() {
        speech = 0;
        used = 0;
        sodium_memzero(candidate.data(), sizeof(candidate));
    }
    static double level(const Frame &f) {
        double ss = 0;
        for (double x : f)
            ss += x * x;
        return std::sqrt(ss / f.size());
    }
    Impl(Notify n, bool sim) : bench(sim), notify(std::move(n)) {
        verify(sodium_init() >= 0 && noise_init_framework() == 0, "noise-init");
        verify(bool(vad), "vad");
        std::ifstream f(bench ? "/tmp/bench.psk" : "/etc/astra-mini.psk", std::ios::binary);
        verify(bool(f.read(reinterpret_cast<char *>(key.data()), key.size())) && f.peek() == EOF,
               "key");
        sockaddr_in addr{};
        addr.sin_family = AF_INET;
#ifdef ASTRA_FLEET
        addr.sin_addr = stationAddress();
#else
        addr.sin_addr.s_addr = inet_addr(bench ? "127.0.0.1" : ASTRA_BIND);
#endif
        listener = socket(AF_INET, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
        int yes = 1;
        setsockopt(listener, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
        addr.sin_port = htons(bench ? 16053 : 6053);
        if (listener < 0 || bind(listener, reinterpret_cast<sockaddr *>(&addr), sizeof(addr)) ||
            listen(listener, 3)) {
            if (listener >= 0)
                close(listener);
            throw std::runtime_error("listen");
        }
        std::cerr << "Assist interface ready\n";
    }
    ~Impl() {
        drop();
        close(listener);
        sodium_memzero(key.data(), key.size());
    }
    void reset() {
        run = acceptAudio = stream = finished = played = expectTts = false;
        wantsReply = waitingForSpeech = false;
        speaker.stop();
        clearCandidate();
        prepared = false;
    }
    void drop() noexcept {
        reset();
        conversation.clear();
        if (fd >= 0)
            close(fd);
        fd = -1;
        states = sub = hello = false;
        incoming.clear();
        if (tx)
            noise_cipherstate_free(tx);
        if (rx)
            noise_cipherstate_free(rx);
        tx = rx = nullptr;
    }
    void writeFrame(std::span<const uint8_t> body) {
        const uint8_t head[] = {1, uint8_t(body.size() >> 8), uint8_t(body.size())};
        iovec vec[] = {{const_cast<uint8_t *>(head), 3},
                       {const_cast<uint8_t *>(body.data()), body.size()}};
        msghdr m{};
        m.msg_iov = vec;
        m.msg_iovlen = 2;
        // Never queue speech for a stalled link or for the next connection.
        verify(sendmsg(fd, &m, MSG_NOSIGNAL) == ssize_t(body.size() + 3), "send");
    }
    void handshake(std::span<uint8_t> body) {
        if (!hello) {
            verify(body.empty(), "client-hello");
            Bytes h{1};
            h.insert(h.end(), hostname, hostname + strlen(hostname) + 1);
            h.insert(h.end(), mac, mac + strlen(mac) + 1);
            writeFrame(h);
            hello = true;
            return;
        }
        verify(body.size() > 1 && body.front() == 0, "handshake");
        NoiseHandshakeState *st = nullptr;
        check(noise_handshakestate_new_by_name(&st, "Noise_NNpsk0_25519_ChaChaPoly_SHA256",
                                               NOISE_ROLE_RESPONDER));
        std::unique_ptr<NoiseHandshakeState, decltype(&noise_handshakestate_free)> guard(
            st, noise_handshakestate_free);
        check(noise_handshakestate_set_pre_shared_key(st, key.data(), key.size()));
        static constexpr char prologue[] = "NoiseAPIInit\0";
        check(noise_handshakestate_set_prologue(st, prologue, sizeof(prologue)));
        check(noise_handshakestate_start(st));
        NoiseBuffer msg;
        noise_buffer_set_input(msg, body.data() + 1, body.size() - 1);
        int rc = noise_handshakestate_read_message(st, &msg, nullptr);
        if (rc != 0) {
            constexpr char failure[] = "\x01"
                                       "Handshake MAC failure";
            writeFrame({reinterpret_cast<const uint8_t *>(failure), sizeof(failure) - 1});
            check(rc);
        }
        uint8_t reply[128]{};
        noise_buffer_set_output(msg, reply + 1, sizeof(reply) - 1);
        check(noise_handshakestate_write_message(st, &msg, nullptr));
        check(noise_handshakestate_split(st, &tx, &rx));
        writeFrame({reply, msg.size + 1});
    }
    void transmit(unsigned id, ProtobufCMessage *msg = nullptr) {
        auto n = msg ? protobuf_c_message_get_packed_size(msg) : 0;
        verify(tx && n <= 4096, "encode");
        uint8_t buf[4120] = {uint8_t(id >> 8), uint8_t(id), uint8_t(n >> 8), uint8_t(n)};
        if (msg)
            protobuf_c_message_pack(msg, buf + 4);
        NoiseBuffer block;
        noise_buffer_set_inout(block, buf, n + 4, sizeof(buf));
        check(noise_cipherstate_encrypt(tx, &block));
        writeFrame({buf, block.size});
    }
    void abortRun() {
        if (run && sub && tx) {
            VoiceAssistantRequest req = VOICE_ASSISTANT_REQUEST__INIT;
            transmit(kIdVoiceAssistantRequest, &req.base);
        }
        reset();
    }
    void event(VoiceAssistantEventResponse &ev) {
        if (!run)
            return;
        auto field = [&](const char *name) -> std::string {
            for (size_t i = 0; i < ev.n_data; ++i)
                if (!strcmp(ev.data[i]->name, name))
                    return ev.data[i]->value;
            return {};
        };
        std::cerr
            << "Assist event " << int(ev.event_type) << " +"
            << std::chrono::duration_cast<std::chrono::milliseconds>(Time::now() - since).count()
            << "ms\n";
        switch (int(ev.event_type)) {
        case 0:
        case 13:
            reset();
            notify("error");
            break;
        case 2:
            if (!expectTts && !stream) {
                reset();
                notify("idle");
            }
            break;
        case 11: // Server VAD confirmed onset.
            if (action)
                action("vad", 1);
            waitingForSpeech = false;
            break;
        case 12:
        case 4:
        case 5:
            waitingForSpeech = false;
            if (acceptAudio) {
                if (action)
                    action("vad", 0);
                if (int(ev.event_type) == 12) {
                    VoiceAssistantAudio end = VOICE_ASSISTANT_AUDIO__INIT;
                    end.end = true;
                    transmit(kIdVoiceAssistantAudio, &end.base);
                }
                acceptAudio = false;
                notify("thinking");
                deadline = Time::now() + 60s;
            }
            break;
        case 6:
            conversation = field("conversation_id");
            wantsReply = field("continue_conversation") == "1" && !conversation.empty();
            break;
        case 8:
            expectTts = !field("url").empty();
            break;
        case 98:
            acceptAudio = false;
            stream = true;
            deadline = Time::now() + 30s;
            break;
        case 99:
            finished = true;
            break;
        }
    }
    // Only advertise operations backed by marusia-d. In particular the
    // receiver has no URL transport, queue, or power switch.
    void listEntities() {
        ListEntitiesMediaPlayerResponse m = LIST_ENTITIES_MEDIA_PLAYER_RESPONSE__INIT;
        static char mediaId[] = "player";
        m.object_id = mediaId;
        m.key = playerKey;
        m.supports_pause = true;
        m.feature_flags = 1 | 4 | 1024 | 4096 | 16384; // pause, volume, step, stop, play
        transmit(kIdListEntitiesMediaPlayerResponse, &m.base);
        ListEntitiesTextSensorResponse s = LIST_ENTITIES_TEXT_SENSOR_RESPONSE__INIT;
        static char sourceId[] = "source", name[] = "Источник";
        s.object_id = sourceId;
        s.name = name;
        s.key = sourceKey;
        transmit(18, &s.base);
        ListEntitiesServicesArgument arg = LIST_ENTITIES_SERVICES_ARGUMENT__INIT;
        static char degrees[] = "degrees", service[] = "show_temperature";
        arg.name = degrees;
        arg.type = SERVICE_ARG_TYPE__SERVICE_ARG_TYPE_INT;
        auto ptr = &arg;
        ListEntitiesServicesResponse t = LIST_ENTITIES_SERVICES_RESPONSE__INIT;
        t.name = service;
        t.key = temperatureKey;
        t.n_args = 1;
        t.args = &ptr;
        transmit(41, &t.base);
        ListEntitiesSwitchResponse sw = LIST_ENTITIES_SWITCH_RESPONSE__INIT;
        static char labId[] = "astra_learning", labName[] = "Astra learning";
        sw.key = labKey;
        sw.object_id = labId;
        sw.name = labName;
        transmit(17, &sw.base);
        ListEntitiesBinarySensorResponse sensor = LIST_ENTITIES_BINARY_SENSOR_RESPONSE__INIT;
        static char readyId[] = "microphone_ready", readyName[] = "Microphone ready";
        sensor.key = readyKey;
        sensor.object_id = readyId;
        sensor.name = readyName;
        transmit(12, &sensor.base);
        transmit(kIdListEntitiesDoneResponse);
    }
    void publishLearning() {
        if (!states)
            return;
        SwitchStateResponse sw = SWITCH_STATE_RESPONSE__INIT;
        sw.key = labKey;
        sw.state = collecting;
        transmit(26, &sw.base);
        BinarySensorStateResponse s = BINARY_SENSOR_STATE_RESPONSE__INIT;
        s.key = readyKey;
        s.state = ready;
        transmit(21, &s.base);
    }
    void publishMedia() {
        if (!states || source.empty())
            return;
        MediaPlayerStateResponse m = MEDIA_PLAYER_STATE_RESPONSE__INIT;
        m.key = playerKey;
        m.state = playback == "playing"  ? MEDIA_PLAYER_STATE__MEDIA_PLAYER_STATE_PLAYING
                  : playback == "paused" ? MEDIA_PLAYER_STATE__MEDIA_PLAYER_STATE_PAUSED
                                         : MEDIA_PLAYER_STATE__MEDIA_PLAYER_STATE_IDLE;
        m.volume = std::max(volume, 0) / 100.f;
        m.muted = volume == 0;
        TextSensorStateResponse s = TEXT_SENSOR_STATE_RESPONSE__INIT;
        s.key = sourceKey;
        s.state = source.data();
        transmit(27, &s.base);
        transmit(kIdMediaPlayerStateResponse, &m.base);
    }
    void control(const MediaPlayerCommandRequest &r) {
        if (!action || r.key != playerKey || r.device_id || r.has_media_url || r.has_announcement ||
            r.has_command == r.has_volume)
            return;
        if (r.has_volume) {
            if (std::isfinite(r.volume) && r.volume >= 0 && r.volume <= 1)
                action("volume", std::lround(r.volume * 100));
            return;
        }
        switch (r.command) {
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_PLAY:
            action("resume", 0);
            break;
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_PAUSE:
            action("pause", 0);
            break;
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_STOP:
            action("stop", 0);
            break;
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_TOGGLE:
            action(playback == "playing" ? "pause" : "resume", 0);
            break;
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_VOLUME_UP:
            action("up", 0);
            break;
        case MEDIA_PLAYER_COMMAND__MEDIA_PLAYER_COMMAND_VOLUME_DOWN:
            action("down", 0);
            break;
        default:
            break;
        }
    }
    void handle(std::span<uint8_t> body) {
        if (!rx) {
            handshake(body);
            return;
        }
        NoiseBuffer block;
        noise_buffer_set_input(block, body.data(), body.size());
        check(noise_cipherstate_decrypt(rx, &block));
        verify(block.size >= 4 && block.size == 4u + body[2] * 256 + body[3], "size");
        auto payload = body.subspan(4, block.size - 4);
        int type = body[0] * 256 + body[1];
        switch (type) {
        case kIdHelloRequest: {
            HelloResponse r = HELLO_RESPONSE__INIT;
            r.api_version_major = 1;
            r.api_version_minor = 15;
            r.name = hostname;
            r.server_info = project;
            transmit(kIdHelloResponse, &r.base);
            break;
        }
        case kIdAuthenticationRequest:
            transmit(kIdAuthenticationResponse);
            break;
        case kIdPingRequest:
            transmit(kIdPingResponse);
            break;
        case kIdDisconnectRequest:
            transmit(kIdDisconnectResponse);
            drop();
            break;
        case kIdDeviceInfoRequest: {
            DeviceInfoResponse r = DEVICE_INFO_RESPONSE__INIT;
            r.name = hostname;
            r.mac_address = mac;
            r.manufacturer = vendor;
            r.model = board;
            r.friendly_name = device;
            r.project_name = project;
            r.project_version = version;
            r.voice_assistant_feature_flags = caps;
            r.api_encryption_supported = true;
            transmit(kIdDeviceInfoResponse, &r.base);
            break;
        }
        case kIdDeviceCapabilitiesRequest: {
            VoiceAssistantCapabilities v = VOICE_ASSISTANT_CAPABILITIES__INIT;
            v.feature_flags = caps;
            DeviceCapabilitiesResponse r = DEVICE_CAPABILITIES_RESPONSE__INIT;
            r.voice_assistant = &v;
            transmit(kIdDeviceCapabilitiesResponse, &r.base);
            break;
        }
        case kIdListEntitiesRequest:
            listEntities();
            break;
        case kIdSubscribeStatesRequest:
            states = true;
            publishLearning();
            publishMedia();
            break;
        case 33: {
            auto r = decode<SwitchCommandRequest>(switch_command_request__descriptor, payload);
            if (action && !r->device_id && r->key == labKey)
                action("learning", r->state);
            publishLearning();
            break;
        }
        case kIdMediaPlayerCommandRequest: {
            auto r = decode<MediaPlayerCommandRequest>(media_player_command_request__descriptor,
                                                       payload);
            control(*r);
            break;
        }
        case 42: { // ExecuteServiceRequest
            auto r = decode<ExecuteServiceRequest>(execute_service_request__descriptor, payload);
            if (action && r->key == temperatureKey && r->n_args == 1 && r->args[0]->int_ >= -60 &&
                r->args[0]->int_ <= 60)
                action("show_temperature", r->args[0]->int_);
            break;
        }
        case kIdSubscribeVoiceAssistantRequest: {
            auto r = decode<SubscribeVoiceAssistantRequest>(
                subscribe_voice_assistant_request__descriptor, payload);
            sub = r->subscribe && (r->flags & 4);
            if (!sub)
                reset();
            std::cerr << "Assist subscription " << sub << "\n";
            break;
        }
        case kIdVoiceAssistantResponse: {
            auto r = decode<VoiceAssistantResponse>(voice_assistant_response__descriptor, payload);
            if (run && (r->error || r->port)) {
                reset();
                notify("error");
            }
            break;
        }
        case kIdVoiceAssistantEventResponse: {
            auto r = decode<VoiceAssistantEventResponse>(voice_assistant_event_response__descriptor,
                                                         payload);
            event(*r);
            break;
        }
        case kIdVoiceAssistantAudio: {
            if (!run || !stream || finished)
                break;
            auto r = decode<VoiceAssistantAudio>(voice_assistant_audio__descriptor, payload);
            if (!r->data.len)
                break;
            if (!played) {
                std::cerr << "First TTS audio +"
                          << std::chrono::duration_cast<std::chrono::milliseconds>(Time::now() -
                                                                                   since)
                                 .count()
                          << "ms\n";
                played = true;
                notify("speaking");
            }
            if (!bench)
                speaker.push({r->data.data, r->data.len});
            received += r->data.len;
            deadline = Time::now() + 15s;
            break;
        }
        }
    }
    void pump() {
        auto now = Time::now();
        if (fd < 0) {
            sockaddr_in client{};
            socklen_t len = sizeof(client);
            fd = accept4(listener, reinterpret_cast<sockaddr *>(&client), &len,
                         SOCK_NONBLOCK | SOCK_CLOEXEC);
            if (fd < 0)
                return;
            if (client.sin_addr.s_addr != inet_addr(bench ? "127.0.0.1" : ASTRA_PEER)) {
                drop();
                return;
            }
            int one = 1;
            setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof(one));
            lastRx = lastPing = now;
        }
        uint8_t input[8192];
        for (int i = 0; i < 8 && fd >= 0; ++i) {
            ssize_t n = recv(fd, input, sizeof(input), 0);
            if (n < 0 && (errno == EAGAIN || errno == EINTR))
                break;
            verify(n > 0, "peer-closed");
            incoming.insert(incoming.end(), input, input + n);
            while (incoming.size() >= 3) {
                if (incoming[0] == 0 && !hello) {
                    uint8_t response[] = {1, 0, 0};
                    send(fd, response, sizeof(response), MSG_NOSIGNAL);
                    drop();
                    return;
                }
                verify(incoming[0] == 1, "noise-only");
                size_t count = incoming[1] * 256 + incoming[2];
                verify(count <= 16384, "limit");
                if (incoming.size() < count + 3)
                    break;
                lastRx = now;
                handle({incoming.data() + 3, count});
                if (fd < 0)
                    return;
                incoming.erase(incoming.begin(), incoming.begin() + 3 + count);
            }
        }
        if (fd < 0)
            return;
        if (now - lastRx > (tx ? 35s : 5s))
            throw std::runtime_error("heartbeat");
        if (tx && now - lastPing > 12s) {
            transmit(kIdPingRequest);
            lastPing = now;
        }
        // A spurious local VAD edge must not turn into a 15 s open mic.
        if (run && waitingForSpeech && now > since + 2s) {
            abortRun();
            notify("idle");
        }
        if (run && now > deadline) {
            abortRun();
            notify("error");
        }
        if (run && stream && speaker.drain(finished)) {
            const bool follow = played && wantsReply;
            std::cerr << "Assist done bytes " << sent << "/" << received << "\n";
            reset();
            quietUntil = now + 200ms;
            notify(follow ? "followup" : "idle");
        }
    }
};
Assist::Assist(Notify n, bool bench) : p(std::make_unique<Impl>(std::move(n), bench)) {
}
Assist::~Assist() = default;
bool Assist::connected() const {
    return p->sub;
}
void Assist::onAction(Action action) {
    p->action = std::move(action);
}
void Assist::media(const std::string &source, const std::string &playback, int volume) {
    if (p->source == source && p->playback == playback && p->volume == volume)
        return;
    p->source = source;
    p->playback = playback;
    p->volume = volume;
    try {
        p->publishMedia();
    } catch (const std::exception &) {
        p->drop();
    }
}
void Assist::learning(bool enabled, bool ready) {
    if (enabled == p->collecting && ready == p->ready)
        return;
    p->collecting = enabled;
    p->ready = ready;
    try {
        p->publishLearning();
    } catch (const std::exception &) {
        p->drop();
    }
}
void Assist::poll() {
    try {
        p->pump();
    } catch (const std::exception &e) {
        std::cerr << "Assist disconnected: " << e.what() << "\n";
        p->drop();
    }
}
void Assist::cancel() noexcept {
    try {
        p->abortRun();
    } catch (...) {
        p->drop();
    }
    p->conversation.clear();
    p->clearCandidate();
    p->prepared = false;
}
void Assist::start(bool followup, bool byButton) {
    if (!p->sub)
        return;
    if (!followup)
        cancel();
    if (!p->sub)
        return;
    VoiceAssistantRequest q = VOICE_ASSISTANT_REQUEST__INIT;
    q.start = true;
    q.flags = 1;
    if (followup)
        q.conversation_id = p->conversation.data();
    if (!followup && !byButton)
        q.wake_word_phrase = word;
    std::cerr << "Assist start " << (followup ? "followup" : byButton ? "button" : "wake") << "\n";
    p->since = Time::now();
    p->deadline = p->since + 30s;
    p->transmit(kIdVoiceAssistantRequest, &q.base);
    p->run = p->acceptAudio = true;
    p->waitingForSpeech = followup;
    p->received = p->sent = 0;
    if (followup) {
        for (size_t i = 0; i < p->used; ++i)
            audio(p->candidate[i]);
        p->clearCandidate();
    }
}
void Assist::audio(const Frame &pcm) {
    if (!p->run || !p->sub || !p->acceptAudio)
        return;
    VoiceAssistantAudio chunk = VOICE_ASSISTANT_AUDIO__INIT;
    chunk.data = {sizeof(Frame), reinterpret_cast<uint8_t *>(const_cast<int16_t *>(pcm.data()))};
    p->transmit(kIdVoiceAssistantAudio, &chunk.base);
    p->sent += sizeof(Frame);
}
void Assist::ambient(const Frame &frame) {
    double value = Impl::level(frame);
    // Rise slowly on speech, catch quiet surroundings faster.
    double delta = std::clamp(value - p->floor, -p->floor, p->floor);
    p->floor = std::clamp(p->floor + delta * (delta < 0 ? .025 : .002), 35., 600.);
}
bool Assist::onset(const Frame &frame) {
    if (!p->prepared) {
        if (WebRtcVad_Init(p->vad.get()) || WebRtcVad_set_mode(p->vad.get(), 2))
            return false;
        p->prepared = true;
    }
    // Prime the model on the echo tail instead of treating its first
    // positive frames as a new turn. Require sustained speech above room noise.
    bool voice = WebRtcVad_Process(p->vad.get(), 16000, frame.data(), frame.size()) == 1;
    if (Time::now() < p->quietUntil)
        return false;
    bool active = voice && Impl::level(frame) > p->floor * 2.35;
    if (!p->used && !active)
        return false;
    if (p->used == p->candidate.size()) {
        std::move(p->candidate.begin() + 1, p->candidate.end(), p->candidate.begin());
        --p->used;
    }
    p->candidate[p->used++] = frame;
    p->speech = ((p->speech << 1) | unsigned(active)) & 0xffff;
    if ((p->speech & 0x1f) == 0)
        p->clearCandidate();
    return std::popcount(p->speech) >= 10;
}

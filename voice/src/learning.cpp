#include "learning.hpp"
#include <algorithm>
#include <arpa/inet.h>
#include <array>
#include <chrono>
#include <cstring>
#include <deque>
#include <fcntl.h>
#include <fstream>
#include <iostream>
#include <openssl/evp.h>
#include <openssl/rand.h>
#include <poll.h>
#include <sys/socket.h>
#include <unistd.h>
#include <vector>

using namespace std::chrono_literals;
using Clock = std::chrono::steady_clock;
namespace {
using Bytes = std::vector<unsigned char>;
constexpr size_t framesPerClip = 200, ringFrames = 1000;
static_assert(sizeof(Frame) == 320);
constexpr char config[] = "/var/lib/astra-mini/learning";
constexpr char configTmp[] = "/var/lib/astra-mini/.learning.next";
void wipe(Bytes &v) {
    if (!v.empty())
        explicit_bzero(v.data(), v.size());
    v.clear();
}
struct Clip {
    Bytes bytes;
    Clock::time_point expires = Clock::now() + 4s;
    ~Clip() { wipe(bytes); }
};
} // namespace
struct Learning::Impl {
    bool test, configured = false, on = false;
    std::array<unsigned char, 32> key{};
    std::array<Frame, ringFrames> ring{};
    uint64_t head = 0, due = 0, nearAfter = 0, begin = 0;
    int kind = 0, peak = 0;
    bool inCommand = false;
    std::deque<Clip> queue;
    int fd = -1;
    size_t pos = 0;
    unsigned count = 0;
    std::array<unsigned char, 16> challenge{};
    Bytes wire;
    enum Stage { Connecting, Challenge, Sending, Ack } stage = Connecting;

    explicit Impl(bool mock) : test(mock) {
        std::ifstream f(mock ? "/tmp/lab-test.key" : "/etc/astra-lab.key", std::ios::binary);
        configured = f.read(reinterpret_cast<char *>(key.data()), key.size()) && f.peek() == EOF;
        if (configured && !mock) {
            std::ifstream input(config);
            on = input.get() == '1';
        }
    }
    ~Impl() {
        clear();
        explicit_bzero(key.data(), key.size());
    }
    void closeSocket() {
        if (fd >= 0)
            close(fd);
        fd = -1;
        pos = 0;
        wipe(wire);
    }
    void clear() {
        closeSocket();
        queue.clear();
        head = due = nearAfter = begin = 0;
        kind = peak = 0;
        inCommand = false;
        explicit_bzero(ring.data(), sizeof(ring));
    }
    bool save(bool v) {
        if (test)
            return true;
        int out = open(configTmp, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | O_NOFOLLOW, 0600);
        if (out < 0)
            return false;
        bool ok = write(out, v ? "1\n" : "0\n", 2) == 2 && fsync(out) == 0;
        ok = close(out) == 0 && ok && rename(configTmp, config) == 0;
        if (!ok)
            unlink(configTmp);
        return ok;
    }
    void clip(int type, size_t n, int score = 0) {
        if (!on || head < n || n < 25 || n > 700 || queue.size() >= 3)
            return;
        auto &b = queue.emplace_back().bytes;
        b.resize(2 + n * sizeof(Frame));
        b[0] = type;
        b[1] = std::clamp(score, -100, 155) + 100;
        for (size_t i = 0; i < n; ++i)
            std::memcpy(b.data() + 2 + i * sizeof(Frame), ring[(head - n + i) % ringFrames].data(),
                        sizeof(Frame));
    }
    bool seal() {
        auto &b = queue.front().bytes;
        // Shared Astra Lab protocol. One random nonce per clip, with the
        // receiver's challenge bound as associated data by OpenSSL EVP.
        uint32_t size = htonl(b.size());
        wire.resize(4 + 12 + b.size() + 16);
        std::memcpy(wire.data(), &size, 4);
        unsigned char *iv = wire.data() + 4, *out = iv + 12;
        std::unique_ptr<EVP_CIPHER_CTX, decltype(&EVP_CIPHER_CTX_free)> ctx(EVP_CIPHER_CTX_new(),
                                                                            EVP_CIPHER_CTX_free);
        auto *c = ctx.get();
        int n = 0, last = 0;
        if (!c || RAND_bytes(iv, 12) != 1 ||
            EVP_EncryptInit_ex(c, EVP_aes_256_gcm(), nullptr, key.data(), iv) != 1 ||
            EVP_EncryptUpdate(c, nullptr, &n, challenge.data(), challenge.size()) != 1 ||
            EVP_EncryptUpdate(c, out, &n, b.data(), b.size()) != 1 ||
            EVP_EncryptFinal_ex(c, out + n, &last) != 1 || size_t(n + last) != b.size() ||
            EVP_CIPHER_CTX_ctrl(c, EVP_CTRL_GCM_GET_TAG, 16, out + n + last) != 1)
            return false;
        auto type = b[0];
        wipe(b);
        std::cerr << "Lab event " << int(type) << " bytes " << wire.size() - 34 << "\n";
        return true;
    }
    void finish(bool ok) {
        if (ok)
            ++count;
        std::cerr << "Lab " << (ok ? "stored" : "dropped") << " accepted=" << count << "\n";
        closeSocket();
        queue.pop_front();
    }
    void pump() {
        if (!on || queue.empty())
            return;
        if (Clock::now() >= queue.front().expires)
            return finish(false);
        if (fd < 0) {
            fd = socket(AF_INET, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
            if (fd < 0)
                return finish(false);
            sockaddr_in addr{};
            addr.sin_family = AF_INET;
            addr.sin_port = htons(test ? 45674 : 45673);
            if (inet_pton(AF_INET, test ? "127.0.0.1" : ASTRA_LAB_HOST, &addr.sin_addr) != 1)
                return finish(false);
            int rc = connect(fd, reinterpret_cast<sockaddr *>(&addr), sizeof(addr));
            if (rc < 0 && errno != EINPROGRESS)
                return finish(false);
            stage = Connecting;
        }
        if (stage == Connecting) {
            pollfd pfd{fd, POLLOUT, 0};
            if (poll(&pfd, 1, 0) <= 0)
                return;
            int err = 0;
            socklen_t len = sizeof(err);
            if (getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &len) < 0 || err)
                return finish(false);
            stage = Challenge;
        }
        unsigned char ack = 0;
        ssize_t n;
        if (stage == Challenge)
            n = recv(fd, challenge.data() + pos, challenge.size() - pos, 0);
        else if (stage == Sending)
            n = send(fd, wire.data() + pos, std::min<size_t>(16384, wire.size() - pos),
                     MSG_NOSIGNAL);
        else
            n = recv(fd, &ack, 1, 0);
        if (n < 0 && (errno == EINTR || errno == EAGAIN))
            return;
        if (n <= 0)
            return finish(false);
        pos += n;
        if (stage == Challenge && pos == challenge.size()) {
            if (!seal())
                return finish(false);
            stage = Sending;
            pos = 0;
        } else if (stage == Sending && pos == wire.size()) {
            stage = Ack;
            pos = 0;
        } else if (stage == Ack)
            finish(ack == 1);
    }
};
Learning::Learning(bool test) : p(std::make_unique<Impl>(test)) {
}
Learning::~Learning() = default;
bool Learning::enabled() const {
    return p->on;
}
unsigned Learning::accepted() const {
    return p->count;
}
void Learning::enable(bool v) {
    if (!p->configured || p->on == v)
        return;
    p->clear();
    bool persisted = p->save(v);
    p->on = v && persisted;
    if (!persisted)
        std::cerr << "Lab setting not persisted\n";
}
void Learning::clear() {
    p->clear();
}
void Learning::frame(const Frame &f, int score, bool wake, bool nearAllowed, bool stopped) {
    if (!enabled())
        return;
    auto &s = *p;
    s.ring[s.head++ % ringFrames] = f;
    if (stopped)
        s.clip(3, framesPerClip);
    if (wake || (!s.kind && nearAllowed && score >= 25 && s.head >= s.nearAfter)) {
        s.kind = wake ? 1 : 2;
        s.due = s.head + 40;
        s.peak = score;
    }
    if (s.kind) {
        s.peak = std::max(s.peak, score);
        if (s.head >= s.due) {
            s.clip(s.kind, framesPerClip, s.peak);
            s.kind = 0;
            s.nearAfter = s.head + 3000;
        }
    }
}
void Learning::vad(bool start) {
    if (!enabled())
        return;
    auto &s = *p;
    if (start) {
        s.begin = s.head > 40 ? s.head - 40 : 0;
        s.inCommand = true;
    } else if (s.inCommand) {
        if (s.head - s.begin <= 840)
            s.clip(4, std::min<uint64_t>(700, s.head - s.begin));
        s.inCommand = false;
    }
}
void Learning::cancelCommand() {
    p->inCommand = false;
}
void Learning::pump() {
    p->pump();
}

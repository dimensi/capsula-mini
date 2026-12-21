#include "controller.hpp"
#include <algorithm>
#include <iostream>
#include <set>
using namespace std::chrono_literals;
namespace {
int stepped(const std::string &role, int value, bool up) {
    int direction = up ? 1 : -1;
    if (role == "airplay")
        return std::clamp(value + 5 * direction, 0, 100);
    int displayed = value ? std::max(1, (value + 5) / 10) : 0;
    return std::clamp(10 * (displayed + direction), 0, 100);
}
void require(bool ok) {
    if (!ok)
        throw std::runtime_error("protocol");
}
void fields(const Json &d, std::initializer_list<const char *> keys) {
    require(d.is_object() && d.size() == keys.size());
    for (auto k : keys)
        require(d.contains(k));
}
bool one(const Json &item, std::initializer_list<const char *> keys) {
    return item.is_string() && std::find(keys.begin(), keys.end(), item) != keys.end();
}
Json parse(const std::string &s) {
    std::vector<std::set<std::string>> keys;
    return Json::parse(s, [&](int depth, Json::parse_event_t event, Json &j) {
        require(depth < 8);
        if (event == Json::parse_event_t::object_start)
            keys.emplace_back();
        if (event == Json::parse_event_t::key)
            require(keys.back().insert(j.get<std::string>()).second);
        if (event == Json::parse_event_t::object_end)
            keys.pop_back();
        return true;
    });
}
void validate(const Json &d, bool mock) {
    fields(d, {"v", "mock", "session", "rev", "mic", "source", "playback", "levels", "controls",
               "volume_target", "ducked"});
    if (!d.at("v").is_number_unsigned() || d.at("v") != 1 || d.at("mock") != mock)
        throw Incompatible("mode-version");
    require(d.at("session").is_string() && d.at("session") != "" &&
            d.at("rev").is_number_unsigned() && d.at("rev") > 0);
    require(one(d.at("mic"), {"ready", "muted", "unavailable"}) && d.at("ducked").is_boolean());
    require(one(d.at("source"), {"none", "mpd", "airplay", "bluetooth"}));
    require(one(d.at("playback"), {"playing", "paused", "idle"}));
    fields(d.at("levels"), {"master", "airplay", "alarm", "tts"});
    for (auto &x : d.at("levels"))
        require(x.is_null() || (x.is_number_unsigned() && x <= 100));
    require(one(d.at("volume_target"), {"master", "airplay", "tts", "alarm"}));
    require(d.at("controls").is_array());
    std::set<std::string> seen;
    for (auto &x : d.at("controls")) {
        require(one(x, {"volume", "pause", "resume", "stop"}) &&
                seen.insert(x.get<std::string>()).second);
    }
}
} // namespace
Controller::Controller(bool m, Privacy &l, Capture &c, std::function<void(std::string)> s)
    : mock(m), online(m), latch(l), cap(c), send(std::move(s)), due(Clock::now() + 3s) {
}
Controller::~Controller() {
    off();
    status("closed");
}
void Controller::enableHome(bool bench) {
    require(mock == bench);
    online = false;
    ha = std::make_unique<Assist>(
        [this](std::string next) {
            if (!wake || !initialized())
                return;
            if (phase != next)
                phaseTo(next);
        },
        bench);
    lab = std::make_unique<Learning>(bench);
    ha->learning(lab->enabled(), false);
    ha->onAction([this](std::string op, int value) {
        if (op == "learning") {
            lab->enable(value);
            ha->learning(lab->enabled(), inputReady);
            return;
        }
        if (op == "vad") {
            if (inputReady)
                lab->vad(value);
            return;
        }
        if (!initialized() || !pending.empty())
            return;
        if (op == "show_temperature") {
            request({{"op", op}, {"target", "outdoor"}, {"value", value}});
            return;
        }
        const auto &controls = state.at("controls");
        auto supports = [&](const std::string &name) {
            return std::find(controls.begin(), controls.end(), name) != controls.end();
        };
        if (op == "volume" || op == "up" || op == "down") {
            // HA's media entity always represents the music path. TTS and
            // alarm have separate hardware controls even while music is ducked.
            std::string role = state.at("source") == "airplay" ? "airplay" : "master";
            auto level = state.at("levels").at(role);
            if ((role == "airplay" && !supports("volume")) || level.is_null())
                return;
            if (op != "volume")
                value = stepped(role, level.get<int>(), op == "up");
            request({{"op", "set_level"}, {"target", role}, {"value", value}});
        } else if (supports(op)) {
            request({{"op", op}, {"target", state.at("source")}});
        }
    });
}
void Controller::begin(bool button, bool followup) {
    if (!wake || alarm)
        return;
    if (ha && online)
        ha->start(followup, button);
    phaseTo(online ? "listening" : "error");
}
void Controller::off() {
    if (lab && inputReady)
        lab->clear();
    inputReady = false;
    if (ha && lab)
        ha->learning(lab->enabled(), false);
    if (ha)
        ha->cancel();
    cap.close();
    wake.reset();
    phase = "idle";
}
void Controller::status(const std::string &event) {
    Json out = {{"event", event},
                {"phase", phase},
                {"alarm", alarm},
                {"capture", bool(wake)},
                {"ha", online}};
    if (mock) {
        out.update(Json{
            {"frames", local}, {"data", data}, {"data2", data2}, {"latched", latch.pendingMute}});
        if (initialized())
            out.update(state);
    }
    std::cout << out.dump() << std::endl;
}
void Controller::voice() {
    send(Json{
        {"event", "voice_state"},
        {"data",
         {{"session", state.at("session")}, {"phase", phase}, {"ha", online}, {"alarm", alarm}}}}
             .dump());
    status("voice");
}
void Controller::phaseTo(std::string name) {
    if (ha && (name == "idle" || name == "error"))
        ha->cancel();
    if (lab && name != "listening")
        lab->cancelCommand();
    phase = std::move(name);
    if (phase == "followup")
        endFollowup = Clock::now() + 5s;
    if (phase == "listening")
        listenEnd = Clock::now() + 30s;
    if (phase == "error")
        listenEnd = Clock::now() + 1500ms;
    voice();
}
void Controller::snapshot(const Json &d) {
    validate(d, mock);
    bool first = !initialized();
    if (first)
        require(d.at("rev") == 1);
    else {
        require(d.at("session") == state.at("session") && d.at("rev") >= state.at("rev"));
        if (d.at("rev") == state.at("rev"))
            require(state == d);
    }
    if (resultRev) {
        require(d.at("rev") >= resultRev);
        pending.clear();
        resultRev = 0;
    }
    state = d;
    if (ha) {
        auto &volume = d.at("levels").at(d.at("source") == "airplay" ? "airplay" : "master");
        ha->media(d.at("source"), d.at("playback"), volume.is_null() ? -1 : volume.get<int>());
    }
    auto mic = d.at("mic");
    if (latch.pendingMute) {
        if (mic == "muted")
            latch.confirmed = true;
        else if (mic == "ready" && latch.confirmed && !first)
            latch = {};
    }
    bool changed = false;
    if (mic != "ready" || latch.pendingMute) {
        changed = phase != "idle";
        off();
    } else if (!wake) {
        auto w = std::make_unique<Wake>();
        cap.open();
        wake = std::move(w);
    }
    if (first || changed)
        voice();
    // A new session may be ready after an unconfirmed mic_off. Never replay
    // the old operation, keep capture closed until an observed mute -> ready.
    status("state");
}
void Controller::receive(const std::string &raw) {
    Json msg = parse(raw);
    if (!initialized() && msg.value("command", "") != "panel_state")
        throw Incompatible("not-panel-v1");
    fields(msg, {"command", "data"});
    auto &cmd = msg.at("command");
    auto &d = msg.at("data");
    if (cmd == "panel_state") {
        snapshot(d);
        return;
    }
    require(initialized() && d.is_object() && d.contains("session") && d.at("session").is_string());
    if (d.at("session") != state.at("session"))
        return;
    if (cmd == "panel_result") {
        fields(d, {"session", "id", "rev", "status"});
        require(!pending.empty() && !resultRev && d.at("id") == pending);
        require(d.at("rev").is_number_unsigned() && d.at("rev") > 0);
        require(
            one(d.at("status"), {"ok", "stale", "unsupported", "unavailable", "invalid", "error"}));
        resultRev = d.at("rev").get<uint64_t>();
        if (ha)
            std::cerr << "Panel result " << pending << " " << d.at("status") << "\n";
        status("result-" + d.at("status").get<std::string>());
    } else if (cmd == "start_listening") {
        fields(d, {"session"});
        if (phase != "listening" && phase != "thinking")
            begin(true);
    } else if (cmd == "cancel") {
        fields(d, {"session", "target"});
        auto &target = d.at("target");
        require(one(target, {"all", "voice", "alarm"}));
        if (target != "voice")
            alarm = false;
        if (target != "alarm") {
            if (ha)
                ha->cancel();
            phase = "idle";
        }
        voice();
    } else
        throw std::runtime_error("protocol");
}
void Controller::request(Json d) {
    if (!pending.empty()) {
        status("busy");
        return;
    }
    if (serial >= 4096)
        throw std::runtime_error("id-limit");
    pending = "a" + std::to_string(++serial);
    d.update(Json{{"session", state.at("session")}, {"rev", state.at("rev")}, {"id", pending}});
    if (ha)
        std::cerr << "Panel request " << pending << " " << d.at("op") << "\n";
    due = Clock::now() + 3s;
    send(Json{{"event", "panel_request"}, {"data", d}}.dump());
}
void Controller::act(const std::string &op) {
    if (!initialized())
        return;
    if (op == "mic_off") {
        latch = {true, false};
        off();
        if (!pending.empty())
            throw std::runtime_error("local-mute");
        request({{"op", "mic_off"}});
        voice();
        return;
    }
    if (!wake)
        return;
    if (op == "wake") {
        if (!alarm && phase != "listening" && phase != "thinking")
            begin(false);
        return;
    }
    if (op == "stop") {
        if (alarm) {
            alarm = false;
            voice();
            return;
        }
        if (phase != "idle") {
            phaseTo("idle");
            return;
        }
    }
    auto controls = state.at("controls");
    auto supports = [&](const std::string &x) {
        return std::find(controls.begin(), controls.end(), x) != controls.end();
    };
    if (op == "up" || op == "down") {
        std::string role = state.at("volume_target");
        auto val = state.at("levels").at(role);
        const std::string expected = alarm                             ? "alarm"
                                     : phase == "speaking"             ? "tts"
                                     : state.at("source") == "airplay" ? "airplay"
                                                                       : "master";
        // A local TTS/alarm transition can race the next panel snapshot.
        if (role != expected || val.is_null() || (role == "airplay" && !supports("volume")) ||
            (role == "master" && (state.at("source") == "airplay" || !supports("volume"))) ||
            (role == "master" && state.at("playback") != "playing") ||
            (role == "tts" && phase != "speaking") || (role == "alarm" && !alarm)) {
            status("unsupported");
            return;
        }
        int level = stepped(role, val.get<int>(), op == "up");
        request({{"op", "set_level"}, {"target", role}, {"value", level}});
    } else if (supports(op))
        request({{"op", op}, {"target", state.at("source")}});
    else
        status("unsupported");
}
void Controller::frame(const Frame &pcm) {
    if (!wake)
        return;
    ++local;
    const bool active = phase == "listening" && online;
    if (ha && phase == "idle" && state.at("playback") != "playing")
        ha->ambient(pcm);
    auto h = wake->push(pcm);
    // Ignore a second wake edge from the same utterance during playback.
    // Only the acoustic wake is gated. The panel button and stop still work.
    const auto now = Clock::now();
    if (now < musicGuard)
        h.astra = false;
    if (lab) {
        if (!inputReady) {
            inputReady = true;
            ha->learning(lab->enabled(), true);
        }
        lab->frame(pcm, h.score, h.astra && !alarm && (phase == "idle" || phase == "error"),
                   phase == "idle" && !alarm,
                   h.stop && (alarm || phase == "speaking" || phase == "followup"));
    }
    if (h.stop && (alarm || phase == "speaking" || phase == "followup" ||
                   (phase == "idle" && state.at("playback") == "playing")))
        act("stop");
    else if (h.astra && phase != "speaking" && phase != "followup") {
        if (!mock && !alarm && phase == "idle" && state.at("playback") == "playing")
            musicGuard = now + 1500ms;
        act("wake");
    } else if (ha && phase == "followup" && online && ha->onset(pcm))
        begin(false, true);
    // No pre-roll, no server wake verification. A frame crossing an activation
    // boundary cannot enter either channel. The bench has a counting sink only.
    if (ha && active && phase == "listening")
        ha->audio(pcm);
    if (mock && active && phase == "listening") {
        data += sizeof(Frame);
        data2 += sizeof(Frame);
    }
}
bool Controller::tick() {
    const auto now = Clock::now();
    if ((!initialized() || !pending.empty()) && now >= due)
        throw std::runtime_error("deadline");
    if (ha && initialized()) {
        ha->poll();
        if (online != ha->connected()) {
            online = ha->connected();
            if (!online)
                phaseTo("idle");
            else
                voice();
        }
    }
    if (phase == "followup" && now >= endFollowup)
        phaseTo("idle");
    if ((phase == "listening" || phase == "error") && now >= listenEnd)
        phaseTo("idle");
    if (!wake)
        return false;
    Frame pcm{};
    bool consumed = cap.next(pcm);
    if (consumed)
        frame(pcm);
    explicit_bzero(pcm.data(), sizeof(pcm));
    if (lab && inputReady)
        lab->pump();
    return consumed;
}
void Controller::simulation(const std::string &cmd) {
    require(mock);
    if (cmd == "stats") {
        status("stats");
        return;
    }
    if (!initialized())
        return;
    if (cmd == "offline" || cmd == "online") {
        online = cmd == "online";
        phaseTo("idle");
    } else if (cmd == "ring") {
        alarm = true;
        voice();
    } else if (cmd == "lost")
        throw std::runtime_error("input-lost");
    else if (cmd == "speech" && phase == "followup" && Clock::now() < endFollowup)
        phaseTo("listening");
    else if (cmd == "end" && phase == "listening")
        phaseTo("thinking");
    else if (cmd == "reply" && phase == "thinking")
        phaseTo("speaking");
    else if (cmd == "done" && phase == "speaking")
        phaseTo("followup");
    else if (cmd == "frames") {
        for (int i = 0; i < 10; ++i)
            frame(Frame{});
        status("fed");
    } else if (one(cmd, {"wake", "up", "down", "stop", "pause", "resume", "mic_off"}))
        act(cmd);
}

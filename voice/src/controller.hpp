#pragma once
#include "assist.hpp"
#include "learning.hpp"
#include "wake.hpp"
#include <chrono>
#include <functional>
#include <memory>
#include <nlohmann/json.hpp>
#include <stdexcept>
#include <string>
using Json = nlohmann::json;
using Clock = std::chrono::steady_clock;
struct Incompatible : std::runtime_error {
    using std::runtime_error::runtime_error;
};
struct Capture {
    virtual ~Capture() = default;
    virtual void open() = 0;
    virtual void close() noexcept = 0;
    virtual bool next(Frame &) = 0;
};
struct Privacy {
    bool pendingMute = false;
    bool confirmed = false;
};
struct Controller {
    Controller(bool mock, Privacy &latch, Capture &cap, std::function<void(std::string)> send);
    ~Controller();
    void enableHome(bool bench = false);
    void receive(const std::string &);
    bool tick();
    void simulation(const std::string &);
    bool initialized() const { return !state.is_null(); }

  private:
    bool mock, online = false, alarm = false;
    Privacy &latch;
    Capture &cap;
    std::function<void(std::string)> send;
    std::unique_ptr<Wake> wake;
    std::unique_ptr<Assist> ha;
    std::unique_ptr<Learning> lab;
    Clock::time_point musicGuard{};
    bool inputReady = false;
    void begin(bool button, bool followup = false);
    Json state;
    std::string phase = "idle", pending;
    uint64_t serial = 0, resultRev = 0;
    Clock::time_point due, endFollowup, listenEnd;
    // Mock HA sink collects byte counts only. No audio is stored.
    uint64_t local = 0, data = 0, data2 = 0;
    void status(const std::string &);
    void voice();
    void phaseTo(std::string);
    void off();
    void act(const std::string &);
    void request(Json);
    void frame(const Frame &);
    void snapshot(const Json &);
};

#pragma once
#include "wake.hpp"
#include <functional>
#include <memory>
#include <string>
class Assist {
    struct Impl;
    std::unique_ptr<Impl> p;

  public:
    using Notify = std::function<void(std::string)>;
    explicit Assist(Notify notify, bool bench = false);
    ~Assist();
    using Action = std::function<void(std::string, int)>;
    void onAction(Action);
    void media(const std::string &source, const std::string &playback, int volume);
    void learning(bool enabled, bool ready);
    void poll();
    bool connected() const;
    void start(bool followup, bool byButton);
    void audio(const Frame &);
    void cancel() noexcept;
    void ambient(const Frame &);
    bool onset(const Frame &);
};

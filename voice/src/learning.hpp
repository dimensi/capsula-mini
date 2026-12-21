#pragma once
#include "wake.hpp"
#include <memory>
#include <string>

// All methods run on the existing panel event loop. No worker can continue
// reading samples or starting uploads once the microphone gate closes.
class Learning {
    struct Impl;
    std::unique_ptr<Impl> p;

  public:
    explicit Learning(bool test);
    ~Learning();
    bool enabled() const;
    void enable(bool value);
    void clear();
    void frame(const Frame &, int score, bool wake, bool nearAllowed, bool stopped);
    void vad(bool start);
    void cancelCommand();
    void pump();
    unsigned accepted() const;
};

#pragma once
#include <cstdint>
#include <span>
#include <sys/types.h>
#include <vector>
class Speaker {
    pid_t player = -1;
    int out = -1;
    std::vector<uint8_t> pending;

  public:
    ~Speaker() { stop(); }
    void stop() noexcept;
    void push(std::span<const uint8_t> pcm);
    bool drain(bool done);
};

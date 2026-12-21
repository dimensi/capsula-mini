#pragma once
#include <array>
#include <cstdint>
#include <memory>
using Frame = std::array<int16_t, 160>;
struct Hits {
    bool astra, stop;
    int score = -1000;
};
class Wake {
    struct Engine;
    std::unique_ptr<Engine> engine;

  public:
    Wake();
    ~Wake();
    Hits push(const Frame &);
};

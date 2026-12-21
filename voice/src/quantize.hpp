#pragma once
#include <algorithm>
#include <cmath>
#include <cstdint>

inline int8_t quantizeFeature(float value) {
    int raw = std::lround(value * 25.6f);
    return static_cast<int8_t>(std::clamp((raw * 256 + 333) / 666, 0, 255) - 128);
}

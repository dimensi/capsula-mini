#include "wake.hpp"
#include "astra.h"
#include "audio/MicroFeatures.h"
#include "hvatit.h"
#include <algorithm>
#include <cmath>
#include <cstring>
#include <stdexcept>
struct Wake::Engine {
    lva::audio::MicroFeatures frontend;
    astra::Stream lab5;
    hvatit::Stream h2;
    std::vector<float> values;
    bool wasAstra = false, wasStop = false;
    Engine() {
        if (!frontend.Ok())
            throw std::runtime_error("frontend");
        values.reserve(40);
    }
    ~Engine() {
        // Stream::reset only clears counters and sums, not convolution history.
        explicit_bzero(&lab5, sizeof(lab5));
        explicit_bzero(&h2, sizeof(h2));
        if (!values.empty())
            explicit_bzero(values.data(), values.size() * sizeof(float));
    }
};
Wake::Wake() : engine(std::make_unique<Engine>()) {
}
Wake::~Wake() = default;
Hits Wake::push(const Frame &frame) {
    auto &e = *engine;
    e.values.clear();
    if (!e.frontend.Process(frame.data(), frame.size(), e.values))
        return {};
    if (e.values.size() != 40)
        throw std::runtime_error("feature-size");
    int8_t q[40];
    for (int i = 0; i < 40; ++i) {
        int raw = std::lround(e.values[i] * 25.6f);
        q[i] = static_cast<int8_t>(std::clamp((raw * 256 + 333) / 666, 0, 255) - 128);
    }
    bool a = e.lab5.step(q), h = e.h2.step(q);
    explicit_bzero(q, sizeof(q));
    if (e.lab5.phase)
        return {};
    Hits edges{a && !e.wasAstra, h && !e.wasStop, int(e.lab5.score * 10)};
    e.wasAstra = a;
    e.wasStop = h;
    return edges;
}

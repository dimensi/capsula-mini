#include "learning.hpp"
#include <chrono>
#include <iostream>
#include <string>
#include <thread>
using namespace std::chrono_literals;
int main(int argc, char **argv) {
    bool test = argc == 2 && std::string(argv[1]) == "--test";
    if (!test && !(argc == 2 && std::string(argv[1]) == "--synthetic-once"))
        return 2;
    Learning lab(test);
    if (test)
        lab.enable(true);
    if (!lab.enabled())
        return 3;
    auto feed = [&](int n, int k = -1000, bool wake = false, bool stop = false) {
        for (int i = 0; i < n; i++) {
            Frame f{};
            for (int j = 0; j < 160; j++)
                f[j] = i * 160 + j;
            lab.frame(f, k, wake && !i, true, stop && !i);
        }
    };
    auto flush = [&](unsigned total) {
        for (int i = 0; i < 2200 && lab.accepted() < total; i++) {
            lab.pump();
            std::this_thread::sleep_for(2ms);
        }
        if (lab.accepted() != total)
            throw std::runtime_error("missing test acknowledgement");
    };
    lab.vad(true);
    feed(37);
    lab.vad(false);
    flush(1);
    if (!test)
        return 0;
    lab.clear();
    feed(200);
    feed(10, 27);
    feed(41, 52, true);
    flush(2);
    feed(1, 26);
    feed(50);
    feed(1, -1000, false, true);
    flush(3);
    lab.clear();
    feed(200);
    feed(41, 28);
    flush(4);
    lab.clear();
    feed(200);
    feed(41, 51, true);
    lab.clear();
    lab.vad(true);
    feed(37);
    lab.vad(false);
    lab.enable(false);
    lab.vad(true);
    feed(37);
    lab.vad(false);
    for (int i = 0; i < 50; i++)
        lab.pump();
    return lab.accepted() == 4 ? 0 : 1;
}

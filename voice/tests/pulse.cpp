// Linked only into the isolated synthetic PA test, never into the client.
#include "pulse.hpp"
#include <iostream>
#include <thread>
using namespace std::chrono_literals;
int main() {
    auto cap = pulseCapture();
    Frame frame{};
    try {
        cap->open();
        for (int i = 0; i < 1000; ++i) {
            if (cap->next(frame)) {
                if (frame.front() != 1111 || frame.back() != 1111)
                    return 4;
                std::cout << "received" << std::endl;
                break;
            }
            std::this_thread::sleep_for(5ms);
        }
        std::string action;
        std::cin >> action;
        if (action == "loss") {
            for (int i = 0; i < 300; ++i) {
                cap->next(frame);
                std::this_thread::sleep_for(5ms);
            }
            return 5;
        }
        cap->close();
        std::cout << "closed" << std::endl;
        std::cin >> action;
        return 0;
    } catch (const std::exception &e) {
        cap->close();
        std::cout << "refused " << e.what() << std::endl;
        return 3;
    }
}

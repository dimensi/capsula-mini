#include "wake.hpp"
#include <iostream>
#include <string_view>
int main(int argc, char **argv) {
    Wake detector;
    Frame f{};
    int n = 0, a = 0, h = 0;
    bool trace = argc == 2 && std::string_view(argv[1]) == "--trace";
    while (std::cin.read(reinterpret_cast<char *>(f.data()), sizeof f)) {
        auto hits = detector.push(f);
        a += hits.astra;
        h += hits.stop;
        ++n;
        if (trace && hits.astra)
            std::cout << "a" << n << " ";
        if (trace && hits.stop)
            std::cout << "h" << n << " ";
    }
    std::cout << n << " " << a << " " << h << "\n";
}

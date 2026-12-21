#include "controller.hpp"
#include "pulse.hpp"
#include "socket.hpp"
#include <csignal>
#include <fcntl.h>
#include <iostream>
#include <random>
#include <thread>
#include <unistd.h>

#include <fstream>
using namespace std::chrono_literals;
namespace {
volatile sig_atomic_t running = 1;
void finish(int) {
    running = 0;
}
// Only the synthetic backend consumes stdin and fixed fixture names.
class Synthetic final : public Capture {
    bool opened = false;
    std::ifstream input;
    Clock::time_point due;

  public:
    void open() override { opened = true; }
    void close() noexcept override {
        input.close();
        input.clear();
        opened = false;
    }
    void play(bool wake) {
        if (!opened)
            return;
        close();
        open();
        input.open(wake ? ".build/synthetic/wake-livetts-vera-001.pcm"
                        : ".build/synthetic/stop-livetts-sergey-107.pcm",
                   std::ios::binary);
        if (!input)
            throw std::runtime_error("fixture");
        due = Clock::now();
    }
    bool next(Frame &out) override {
        if (!opened || !input.is_open() || Clock::now() < due)
            return false;
        due += 10ms;
        if (input.read(reinterpret_cast<char *>(out.data()), sizeof(out)))
            return true;
        input.close();
        return false;
    }
};
void commands(Synthetic &source, Controller &app, std::string &line) {
    char c;
    for (int n = 0; n < 128 && read(STDIN_FILENO, &c, 1) == 1; n++) {
        if (c != '\n') {
            if (line.size() >= 64)
                throw std::runtime_error("input");
            line += c;
            continue;
        }
        if (line == "astra-pcm" || line == "stop-pcm")
            source.play(line == "astra-pcm");
        else
            app.simulation(line);
        line.clear();
    }
}
} // namespace
int main(int argc, char **argv) {
    bool mock = argc == 2 && std::string_view(argv[1]) == "--mock";
    bool home = argc == 2 && std::string_view(argv[1]) == "--home";
    bool device = home || (argc == 2 && std::string_view(argv[1]) == "--device-local");
    bool bench = false;
#ifdef ASTRA_API_TEST
    if (argc == 2 && std::string_view(argv[1]) == "--test-api") {
        mock = bench = home = true;
        device = false;
    }
#endif
#ifdef ASTRA_API_TEST
    if (!bench)
        return 2;
#endif
    if (!mock && !device) {
        std::cerr
            << "Specify --home, --mock (16055, synthetic only) or --device-local (6055, local "
               "detection, HA absent)\n";
        return 2;
    }
    std::signal(SIGINT, finish);
    std::signal(SIGTERM, finish);
    std::signal(SIGPIPE, SIG_IGN);
    if (mock && fcntl(STDIN_FILENO, F_SETFL, fcntl(STDIN_FILENO, F_GETFL) | O_NONBLOCK) < 0)
        return 2;
    Privacy privacy;
    int delay = 1;
    std::mt19937 rng(std::random_device{}());
    while (running) {
        try {
            Synthetic synthetic;
            auto pa = device ? pulseCapture() : nullptr;
            Capture &cap = mock ? static_cast<Capture &>(synthetic) : *pa;
            std::string line;
            Controller *current = nullptr;
            Socket socket(mock ? 16055 : 6055, [&](auto &text) { current->receive(text); });
            Controller control(mock, privacy, cap, [&](auto msg) { socket.send(std::move(msg)); });
            current = &control;
            if (home)
                control.enableHome(bench);
            // Discard input from a prior session, including anything queued while offline.
            if (mock) {
                char b[256];
                while (read(STDIN_FILENO, b, sizeof b) > 0) {
                }
            }
            const auto started = Clock::now();
            bool consumed = false;
            while (running) {
                socket.pump(consumed);
                consumed = control.tick();
                if (mock)
                    commands(synthetic, control, line);
                if (control.initialized() && Clock::now() - started > 10s)
                    delay = 1;
            }
        } catch (const Incompatible &) {
            std::cerr << "Incompatible WS v1 or mock mode, stopping\n";
            return 3;
        } catch (const Json::exception &) {
            std::cerr << "Rejected panel JSON\n";
        } catch (const std::exception &e) {
            std::cerr << "Session ended: " << e.what() << "\n";
        }
        if (!running)
            break;
        auto until =
            Clock::now() + std::chrono::milliseconds(
                               delay * 1000 + std::uniform_int_distribution<int>(0, 150)(rng));
        while (running && Clock::now() < until)
            std::this_thread::sleep_for(25ms);
        delay = std::min(delay * 2, 15);
    }
}

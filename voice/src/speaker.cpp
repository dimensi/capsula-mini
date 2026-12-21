#include "speaker.hpp"
#include <cerrno>
#include <csignal>
#include <cstring>
#include <fcntl.h>
#include <spawn.h>
#include <stdexcept>
#include <sys/wait.h>
#include <unistd.h>
void Speaker::stop() noexcept {
    if (out >= 0)
        close(out);
    out = -1;
    pending.clear();
    if (player > 0) {
        kill(player, SIGKILL);
        while (waitpid(player, nullptr, 0) < 0 && errno == EINTR) {
        }
        player = -1;
    }
}
void Speaker::push(std::span<const uint8_t> pcm) {
    if (pcm.empty())
        return;
    if (pcm.size() % 2 || pending.size() + pcm.size() > 65536)
        throw std::runtime_error("tts-buffer");
    if (player < 0) {
        int fds[2];
        if (pipe2(fds, O_CLOEXEC))
            throw std::runtime_error("pipe");
        posix_spawn_file_actions_t a;
        posix_spawn_file_actions_init(&a);
        posix_spawn_file_actions_adddup2(&a, fds[0], STDIN_FILENO);
        const char *args[] = {"/usr/bin/pacat", "--playback",
                              "--raw",          "--server=unix:/var/run/pulse/native",
                              "--device=tts",   "--client-name=Astra",
                              "--format=s16le", "--rate=16000",
                              "--channels=1",   "--latency-msec=90",
                              nullptr};
        int rc = posix_spawn(&player, args[0], &a, nullptr, const_cast<char **>(args), environ);
        posix_spawn_file_actions_destroy(&a);
        close(fds[0]);
        if (rc) {
            close(fds[1]);
            player = -1;
            throw std::runtime_error("pacat");
        }
        out = fds[1];
        if (fcntl(out, F_SETFL, O_NONBLOCK) < 0)
            throw std::runtime_error("pipe-flags");
    }
    // Bound voice amplitude independently of the panel's volume controls.
    for (size_t i = 0; i < pcm.size(); i += 2) {
        int16_t x;
        std::memcpy(&x, pcm.data() + i, 2);
        x /= 9;
        pending.push_back(x & 255);
        pending.push_back(uint16_t(x) >> 8);
    }
}
bool Speaker::drain(bool done) {
    if (player < 0)
        return done;
    if (!pending.empty()) {
        ssize_t n = write(out, pending.data(), pending.size());
        if (n > 0)
            pending.erase(pending.begin(), pending.begin() + n);
        else if (n < 0 && errno != EAGAIN && errno != EINTR)
            throw std::runtime_error("tts-pipe");
    }
    if (done && out >= 0 && pending.empty()) {
        close(out);
        out = -1;
    }
    int status = 0;
    if (waitpid(player, &status, WNOHANG) == player) {
        player = -1;
        if (!done || !WIFEXITED(status) || WEXITSTATUS(status) != 0)
            throw std::runtime_error("tts-playback");
        return true;
    }
    return false;
}

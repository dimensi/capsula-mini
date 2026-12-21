#pragma once
#include <functional>
#include <memory>
#include <string>
class Socket {
    struct Impl;
    std::unique_ptr<Impl> p;

  public:
    using Handler = std::function<void(const std::string &)>;
    explicit Socket(int port, Handler);
    ~Socket();
    void send(std::string message);
    void pump(bool drain);
};

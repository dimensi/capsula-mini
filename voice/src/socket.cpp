#include "socket.hpp"
#include <boost/asio.hpp>
#include <boost/beast.hpp>
#include <chrono>
#include <deque>
#include <utility>
namespace asio = boost::asio;
namespace beast = boost::beast;
namespace ws = beast::websocket;
using tcp = asio::ip::tcp;
using Clock = std::chrono::steady_clock;
using namespace std::chrono_literals;
struct Socket::Impl {
    asio::io_context loop;
    ws::stream<beast::tcp_stream> channel{loop};
    beast::flat_buffer buffer{8192};
    Handler handler;
    std::deque<std::string> queue;
    Clock::time_point lastPong = Clock::now(), lastPing = lastPong;
    bool pinging = false;
    Impl(int port, Handler h) : handler(std::move(h)) {
        auto &tcpLayer = channel.next_layer();
        tcpLayer.expires_after(3s);
        tcpLayer.async_connect(tcp::endpoint(asio::ip::address_v4::loopback(), port),
                               [&](beast::error_code ec) {
                                   if (ec)
                                       throw std::runtime_error("connect");
                               });
        loop.run();
        loop.restart();
        tcpLayer.expires_never();
        channel.set_option(ws::stream_base::timeout{3s, ws::stream_base::none(), false});
        channel.read_message_max(8192);
        channel.async_handshake("127.0.0.1:" + std::to_string(port), "/", [](beast::error_code ec) {
            if (ec)
                throw std::runtime_error("handshake");
        });
        loop.run();
        loop.restart();
        channel.control_callback([this](ws::frame_type type, beast::string_view) {
            if (type == ws::frame_type::pong)
                lastPong = Clock::now();
        });
        lastPong = lastPing = Clock::now();
        read();
    }
    void read() {
        channel.async_read(buffer, [this](beast::error_code ec, std::size_t) {
            if (ec || !channel.got_text())
                throw std::runtime_error("read");
            auto message = beast::buffers_to_string(buffer.data());
            buffer.consume(buffer.size());
            handler(message);
            read();
        });
    }
    void write() {
        channel.async_write(asio::buffer(queue.front()), [this](beast::error_code ec, std::size_t) {
            if (ec)
                throw std::runtime_error("write");
            queue.pop_front();
            if (!queue.empty())
                write();
        });
    }
    void pump(bool drain) {
        // Always process mute/disconnect before the next PCM frame.
        // Do not sleep between frames already waiting in PulseAudio.
        if (drain)
            loop.poll();
        else
            loop.run_for(5ms);
        auto now = Clock::now();
        if (now - lastPong >= 3s)
            throw std::runtime_error("heartbeat");
        if (!pinging && now - lastPing >= 1s) {
            lastPing = now;
            pinging = true;
            channel.async_ping({}, [this](beast::error_code ec) {
                if (ec)
                    throw std::runtime_error("ping");
                pinging = false;
            });
        }
    }
    ~Impl() {
        beast::error_code ec;
        channel.next_layer().socket().close(ec);
        loop.stop();
    }
};
Socket::Socket(int port, Handler h) : p(std::make_unique<Impl>(port, std::move(h))) {
}
Socket::~Socket() = default;
void Socket::send(std::string s) {
    if (p->queue.size() >= 16 || s.size() > 8192)
        throw std::runtime_error("write-limit");
    p->queue.push_back(std::move(s));
    if (p->queue.size() == 1)
        p->write();
}
void Socket::pump(bool drain) {
    p->pump(drain);
}

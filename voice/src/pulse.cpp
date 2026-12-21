#include "pulse.hpp"
#include <algorithm>
#include <cstring>
#include <iostream>
#include <pulse/pulseaudio.h>
namespace {
constexpr char source[] = "micboost_echo_cancel";
constexpr char server[] = "unix:/var/run/pulse/native";
// Nonblocking PA mainloop. The WS control path runs before every capture poll.
class Pulse final : public Capture {
    pa_mainloop *loop = nullptr;
    pa_context *ctx = nullptr;
    pa_stream *stream = nullptr;
    uint32_t index = PA_INVALID_INDEX;
    bool failed = false, query = false, reported = false;
    Frame partial{};
    size_t used = 0;
    const uint8_t *chunk = nullptr;
    size_t remaining = 0;
    Clock::time_point deadline, window{};
    unsigned frames = 0, overflows = 0;
    static void info(pa_context *, const pa_source_info *s, int end, void *opaque) {
        auto &self = *static_cast<Pulse *>(opaque);
        if (end < 0 || (end && self.index == PA_INVALID_INDEX)) {
            self.failed = true;
            return;
        }
        if (end)
            return;
        if (!s || !s->name || std::strcmp(s->name, source) || s->mute ||
            s->monitor_of_sink != PA_INVALID_INDEX ||
            (self.index != PA_INVALID_INDEX && s->index != self.index)) {
            self.failed = true;
            return;
        }
        self.index = s->index;
    }
    static void onChange(pa_context *, pa_subscription_event_type_t ev, uint32_t i, void *data) {
        auto &self = *static_cast<Pulse *>(data);
        if (i != self.index)
            return;
        if ((ev & PA_SUBSCRIPTION_EVENT_TYPE_MASK) == PA_SUBSCRIPTION_EVENT_REMOVE)
            self.failed = true;
        else
            self.inspect();
    }
    void inspect() {
        auto *op = pa_context_get_source_info_by_name(ctx, source, info, this);
        if (op)
            pa_operation_unref(op);
        else
            failed = true;
    }
    void start() {
        const pa_sample_spec spec{PA_SAMPLE_S16LE, 16000, 1};
        pa_channel_map mono;
        stream = pa_stream_new(ctx, "Astra local", &spec, pa_channel_map_init_mono(&mono));
        if (!stream)
            throw std::runtime_error("stream");
        pa_stream_set_overflow_callback(
            stream, [](pa_stream *, void *self) { ++static_cast<Pulse *>(self)->overflows; }, this);
        const pa_buffer_attr attr{6400, UINT32_MAX, UINT32_MAX, UINT32_MAX, 320};
        auto flags = pa_stream_flags_t(PA_STREAM_DONT_MOVE | PA_STREAM_ADJUST_LATENCY);
        if (pa_stream_connect_record(stream, source, &attr, flags) < 0)
            throw std::runtime_error("record");
    }

  public:
    ~Pulse() override { close(); }
    void open() override {
        close();
        loop = pa_mainloop_new();
        if (!loop)
            throw std::runtime_error("pa-loop");
        ctx = pa_context_new(pa_mainloop_get_api(loop), "astra-mini");
        if (!ctx || pa_context_connect(ctx, server, PA_CONTEXT_NOAUTOSPAWN, nullptr) < 0)
            throw std::runtime_error("pa-context");
        deadline = Clock::now() + std::chrono::seconds(3);
    }
    void close() noexcept override {
        if (stream) {
            pa_stream_disconnect(stream);
            pa_stream_unref(stream);
            stream = nullptr;
        }
        if (ctx) {
            pa_context_disconnect(ctx);
            pa_context_unref(ctx);
            ctx = nullptr;
        }
        if (loop) {
            pa_mainloop_free(loop);
            loop = nullptr;
        }
        explicit_bzero(partial.data(), sizeof(partial));
        chunk = nullptr;
        remaining = used = frames = overflows = 0;
        window = {};
        failed = query = false;
        index = PA_INVALID_INDEX;
    }
    bool next(Frame &frame) override {
        if (!loop || pa_mainloop_iterate(loop, 0, nullptr) < 0 || failed || Clock::now() > deadline)
            throw std::runtime_error("source-lost");
        auto cs = pa_context_get_state(ctx);
        if (!PA_CONTEXT_IS_GOOD(cs))
            throw std::runtime_error("pa-disconnected");
        if (cs != PA_CONTEXT_READY)
            return false;
        if (!query) {
            query = true;
            pa_context_set_subscribe_callback(ctx, onChange, this);
            auto *op = pa_context_subscribe(
                ctx, PA_SUBSCRIPTION_MASK_SOURCE,
                [](pa_context *, int ok, void *p) {
                    if (!ok)
                        static_cast<Pulse *>(p)->failed = true;
                },
                this);
            if (!op)
                throw std::runtime_error("subscribe");
            pa_operation_unref(op);
            inspect();
            return false;
        }
        if (index == PA_INVALID_INDEX)
            return false;
        if (!stream) {
            start();
            return false;
        }
        auto ss = pa_stream_get_state(stream);
        if (!PA_STREAM_IS_GOOD(ss))
            throw std::runtime_error("capture");
        if (ss != PA_STREAM_READY)
            return false;
        auto name = pa_stream_get_device_name(stream);
        if (!name || std::strcmp(name, source) || pa_stream_get_device_index(stream) != index ||
            pa_stream_is_suspended(stream) != 0)
            throw std::runtime_error("route");
        while (used < sizeof(frame)) {
            if (!remaining) {
                const void *data = nullptr;
                if (pa_stream_peek(stream, &data, &remaining) < 0)
                    throw std::runtime_error("peek");
                if (!remaining)
                    return false;
                if (!data || remaining > 6400 || remaining % 2)
                    throw std::runtime_error("discontinuous");
                chunk = static_cast<const uint8_t *>(data);
            }
            auto n = std::min(remaining, sizeof(frame) - used);
            std::memcpy(reinterpret_cast<uint8_t *>(partial.data()) + used, chunk, n);
            chunk += n;
            remaining -= n;
            used += n;
            if (!remaining && pa_stream_drop(stream) < 0)
                throw std::runtime_error("drop");
        }
        const auto now = Clock::now();
        if (!frames)
            window = now;
        if (++frames >= 1001) {
            auto elapsed =
                std::chrono::duration_cast<std::chrono::milliseconds>(now - window).count();
            if (overflows || elapsed > 10200 || elapsed < 9800 || !reported) {
                std::cerr << "Input 10000ms elapsed=" << elapsed << "ms overflows=" << overflows
                          << "\n";
                reported = true;
            }
            window = now;
            frames = 1;
            overflows = 0;
        }
        frame = partial;
        used = 0;
        explicit_bzero(partial.data(), sizeof(partial));
        deadline = Clock::now() + std::chrono::seconds(1);
        return true;
    }
};
} // namespace
std::unique_ptr<Capture> pulseCapture() {
    return std::make_unique<Pulse>();
}

// For the isolated protocol tests only. No device target links this file.
#include "wake.hpp"
struct Wake::Engine {};
Wake::Wake() = default;
Wake::~Wake() = default;
Hits Wake::push(const Frame &) { return {}; }

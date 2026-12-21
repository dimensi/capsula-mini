"""Generate a small protobuf-c projection from the pinned LVA schema."""

from pathlib import Path
import re

root = Path(".build/tr/buildroot/package/thirdreality/linux-voice-assistant-cpp")
source = (root / "proto/api.proto").read_text()
keep = {
    "HelloResponse": None,
    "ListEntitiesBinarySensorResponse":{"object_id","name","key"},
    "BinarySensorStateResponse":None,
    "ListEntitiesSwitchResponse":{"object_id","name","key"},
    "SwitchStateResponse":None,
    "SwitchCommandRequest":None,
    "MediaPlayerState": None,
    "MediaPlayerCommand": None,
    "ListEntitiesMediaPlayerResponse": {"object_id","name","key","feature_flags","supports_pause"},
    "MediaPlayerStateResponse": None,
    "MediaPlayerCommandRequest": None,
    "ListEntitiesTextSensorResponse": {"object_id","name","key"},
    "TextSensorStateResponse": None,
    "ServiceArgType": None,
    "ListEntitiesServicesArgument": {"name","type"},
    "ListEntitiesServicesResponse": {"name","key","args"},
    "ExecuteServiceArgument": {"int_"},
    "ExecuteServiceRequest": {"key","args"},
    "DeviceInfoResponse": {
        "name",
        "friendly_name",
        "mac_address",
        "model",
        "manufacturer",
        "esphome_version",
        "project_name",
        "project_version",
        "voice_assistant_feature_flags",
        "api_encryption_supported",
    },
    "VoiceAssistantCapabilities": None,
    "DeviceCapabilitiesResponse": {"voice_assistant"},
    "SubscribeVoiceAssistantRequest": None,
    "VoiceAssistantRequest": {"start", "flags", "conversation_id", "wake_word_phrase"},
    "VoiceAssistantResponse": None,
    "VoiceAssistantEvent": None,
    "VoiceAssistantEventData": None,
    "VoiceAssistantEventResponse": None,
    "VoiceAssistantAudio": {"data", "end"},
}
out = ['syntax = "proto3";']
for name, wanted in keep.items():
    kind, body = re.search(
        r"^(message|enum) " + name + r" \{(.*?)^\}", source, re.M | re.S
    ).groups()
    body = re.sub(r"//[^\n]*|\[.*?\]|option .*?;", "", body, flags=re.S)
    out.append(f"{kind} {name} {{")
    for field in body.split(";"):
        field = field.strip()
        if field and (not wanted or field.split("=")[0].split()[-1] in wanted):
            out.append(field + ";")
    out.append("}")
wire = Path(".build/wire.proto")
schema = "\n".join(out) + "\n"
if not wire.exists() or wire.read_text() != schema:
    wire.write_text(schema)

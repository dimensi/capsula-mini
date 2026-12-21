"""Write only validated build-time identifiers. The Noise key stays on the device."""

from ipaddress import IPv4Address
from pathlib import Path
import os
import re
import sys

if sys.argv[1:] == ["test"]:
    bind = peer = "127.0.0.1"
    mac = "02:00:00:00:00:01"
elif sys.argv[1:] == ["fleet"]:
    for name in ("astra", "astra_weights", "hvatit", "hvatit_weights"):
        if not Path(".build/models", name + ".h").is_file():
            raise FileNotFoundError(name)
    Path(".build/device.hpp").write_text("#define ASTRA_FLEET 1\n")
    sys.exit()
elif sys.argv[1:] == ["device"]:
    bind = IPv4Address(os.environ["ASTRA_BIND"])
    peer = IPv4Address(os.environ["ASTRA_PEER"])
    mac = os.environ["ASTRA_MAC"].upper()
    if (
        any(
            a.is_unspecified or a.is_multicast or a.is_loopback or int(a) == 0xFFFFFFFF
            for a in (bind, peer)
        )
        or bind == peer
    ):
        raise ValueError("Expected distinct unicast addresses")
    if (
        not re.fullmatch(r"(?:[0-9A-F]{2}:){5}[0-9A-F]{2}", mac)
        or int(mac[:2], 16) & 1
        or int(mac.replace(":", ""), 16) == 0
    ):
        raise ValueError("Expected a unicast MAC")
    for header in ("astra.h", "astra_weights.h", "hvatit.h", "hvatit_weights.h"):
        if not Path(".build/models", header).is_file():
            raise FileNotFoundError(header)
else:
    raise SystemExit("Expected test, fleet or device")

Path(".build/device.hpp").write_text(
    f'#define ASTRA_MAC "{mac}"\n#define ASTRA_BIND "{bind}"\n#define ASTRA_PEER "{peer}"\n'
)

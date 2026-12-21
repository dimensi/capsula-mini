"""Run inside the isolated test image only, never against a host PulseAudio server."""

import os
import select
import struct
import subprocess
import time
from pathlib import Path

assert Path("/.dockerenv").exists() and not Path("/dev/snd").exists()
assert not any(x.startswith("eth") for x in os.listdir("/sys/class/net"))
socket = Path("/var/run/pulse/native")
assert not socket.exists()
socket.parent.mkdir(exist_ok=True, parents=True)
source = "micboost_echo_cancel"
config = Path("/tmp/synthetic.pa")
config.write_text(f"""load-module module-native-protocol-unix socket={socket} auth-anonymous=yes
load-module module-null-sink sink_name=silent
load-module module-pipe-source source_name=decoy file=/tmp/decoy format=s16le rate=16000 channels=1
set-default-source decoy
""")
os.environ["PULSE_SERVER"] = "unix:" + str(socket)
pa = subprocess.Popen(
    ["pulseaudio", "-n", "-F", str(config), "--exit-idle-time=-1", "--disable-shm=yes"],
    stderr=open("/tmp/pulse.log", "w"),
)


def pactl(*args):
    return subprocess.check_output(["pactl", *args], text=True).strip()


def wait_for(check):
    for _ in range(150):
        if check():
            return
        time.sleep(0.01)
    raise AssertionError("timeout")


def launch():
    return subprocess.Popen(
        [".build/out/check-pulse"],
        stdin=-1,
        stdout=-1,
        text=True,
    )


def line(c):
    assert select.select([c.stdout], [], [], 5)[0]
    return c.stdout.readline().strip()


def reject():
    with launch() as c:
        msg = line(c)
        assert msg.startswith("refused") and c.wait(2) == 3, msg
    assert not pactl("list", "short", "source-outputs")


try:
    wait_for(socket.exists)
    reject()
    print("PASS missing named source despite default and monitor")
    index = pactl(
        "load-module",
        "module-pipe-source",
        "source_name=" + source,
        "file=/tmp/synth",
        "format=s16le",
        "rate=16000",
        "channels=1",
    )
    pactl("set-source-mute", source, "1")
    reject()
    print("PASS muted PA source refused")
    pactl("set-source-mute", source, "0")
    for action in ("close", "mute", "loss"):
        with launch() as c:
            wait_for(lambda: bool(pactl("list", "short", "source-outputs")))
            with open("/tmp/synth", "wb", buffering=0) as fifo:
                fifo.write(struct.pack("<160h", *([1111] * 160)) * 10)
                msg = line(c)
                assert msg == "received", msg
                if action == "mute":
                    pactl("set-source-mute", source, "1")
                if action == "loss":
                    pactl("unload-module", index)
                c.stdin.write(("close" if action == "close" else "loss") + "\n")
                c.stdin.flush()
                msg = line(c)
                if action == "close":
                    assert msg == "closed", msg
                else:
                    assert msg.startswith("refused"), msg
                wait_for(lambda: not pactl("list", "short", "source-outputs"))
                if action == "close":
                    c.stdin.write("exit\n")
                    c.stdin.flush()
                assert c.wait(2) == (0 if action == "close" else 3)
                if action == "mute":
                    pactl("set-source-mute", source, "0")
        print("PASS synthetic PA S16LE and", action)
except Exception:
    print(Path("/tmp/pulse.log").read_text()[-1000:])
    raise
finally:
    pa.terminate()
    pa.wait(3)

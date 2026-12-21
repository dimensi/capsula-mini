"""Linux station. Persistent secrets and stock dumps stay outside the source tree."""
import base64
import fcntl
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess as sp
import sys
import tempfile
import time

if __package__:
    from .guard import audit, compatible, image, require, sha
else:
    from guard import audit, compatible, image, require, sha

SRC = Path(__file__).resolve().parents[1]
BASE = Path.home() / "capsula/station"

NODES = BASE / "nodes"
VERSION = (SRC / "station/VERSION").read_text().strip()
KIT = BASE / "kits" / VERSION
KEY = KIT / "station_ed25519"
RUN = sp.run
USB = "capsula-local:usb"


def validate(slug, room):
    require(re.fullmatch("[a-z][a-z0-9-]{0,21}[a-z0-9]", slug)
            and "--" not in slug and slug not in ("mini", "test", "original"), "invalid or protected node")
    require(re.fullmatch("[а-яА-ЯёЁA-Za-z0-9][а-яА-ЯёЁA-Za-z0-9 -]{0,19}", room)
            and room.strip() == room, "invalid room")


def write(path, data):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(data, ensure_ascii=False, sort_keys=True))
    tmp.replace(path)


def read(path):
    return json.loads(path.read_text())


def preflight():
    require(KIT.stat().st_mode & 0o077 == 0, "kit must be private")
    RUN(["sha256sum", "--status", "-c", "SHA256SUMS"], cwd=KIT, check=True)
    RUN(["sha256sum", "--status", "-c", SRC / "station/vendor.sha256"], cwd=KIT, check=True)
    files = {p.name for p in KIT.iterdir() if p.name != "SHA256SUMS"}
    entries = {line[68:] for line in (KIT / "SHA256SUMS").read_text().splitlines()
               if line[64:68] == "  ./"}
    require(files == entries, "unexpected file in kit")
    require(len(list(KIT.glob("*.psk"))) == 1, "one iwd profile required")
    require(KEY.is_file(), "missing station SSH key")
    public = sp.check_output(["ssh-keygen", "-y", "-f", KEY, "-P", ""]).split()
    require((KIT / "authorized_keys").read_bytes().split()[:2] == public[:2], "station SSH key")
    for tag, archive in [(USB, "usb"), ("capsula-local:rootfs", "builders")]:
        if RUN(["docker", "image", "inspect", tag], capture_output=True).returncode:
            RUN(["docker", "load", "-i", KIT / (archive + ".tar.zst")], check=True)
        actual = sp.check_output(["docker", "image", "inspect", "--format={{.Id}}", tag])
        require(actual.decode().strip() == (KIT / (tag.split(":")[1] + ".id")).read_text().strip(),
                "wrong builder " + tag)
    require(shutil.disk_usage(BASE).free > 4 * 1024**3, "need 4 GiB free")
    require(Path("/proc/sys/fs/binfmt_misc/qemu-aarch64").is_file(), "enable qemu-aarch64 binfmt")
    require(shutil.which("avahi-resolve-host-name"), "missing avahi-utils")


def build(dst, slug, room):
    validate(slug, room)
    print("Building offline image for", slug, flush=True)
    with tempfile.TemporaryDirectory(dir=BASE) as tmp:
        root = Path(tmp)
        for part in ["ap2", "config", "locks", "panel", "scripts", "station", "voice"]:
            shutil.copytree(SRC / part, root / part, ignore=shutil.ignore_patterns(".build", "dist"))
        shutil.copyfile(SRC / "Makefile", root / "Makefile")
        RUN(["tar", "xf", KIT / "files.tar.zst"], cwd=root, check=True)
        RUN(["tar", "xf", KIT / "apps.tar", "ap2/out"], cwd=root, check=True)
        shutil.copyfile(KIT / "panel-arm64", root / "panel/integration/panel-arm64")
        board = root / "private"
        s = board / "station"
        s.mkdir(parents=True)
        for f in [KIT / "authorized_keys", *KIT.glob("*.psk")]:
            shutil.copyfile(f, board / f.name)
        peer = ipaddress.IPv4Address((KIT / "peer").read_text().strip())
        require(peer.is_private and not peer.is_loopback and not peer.is_unspecified, "HA address")
        (s / "hostname").write_text("astra-" + slug + "\n")
        (s / "profile").write_text(f"{peer}\nКапсула {room}\n")
        (s / "marker").write_text(secrets.token_hex(24) + "\n")
        (s / "noise").write_bytes(secrets.token_bytes(32))
        shutil.copyfile(KIT / "astra-mini", s / "astra-mini")
        key = s / "ssh_host_ed25519_key"
        RUN(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", slug, "-f", key], check=True)
        (dst / "hosts").write_text("astra-" + slug + " " + key.with_suffix(".pub").read_text())
        for name in ("marker", "noise"):
            shutil.copyfile(s / name, dst / name)
        with (dst / "build.log").open("w") as log:
            RUN(["make", "offline", "PANEL=ap2"], cwd=root, stdout=log, stderr=sp.STDOUT,
                check=True)
        out = root / "out"
        RUN(["docker", "run", "--network", "none", "--rm", "-v", f"{out}:/out",
             USB, "chown", "-R", f"{os.getuid()}:{os.getgid()}", "/out"], check=True)
        image(out)
        out.rename(dst / "out")
        write(dst / "profile.json", dict(slug=slug, room=room, version=VERSION, peer=str(peer),
              sums=sha(dst / "out/SHA256SUMS"), voice=sha(s / "astra-mini")))
        print("Verified UBI,", (dst / "out/rootfs.ubi").stat().st_size, "bytes", flush=True)


def usb(mode, root, original=None):
    require(mode in {"backup", "simulate", "flash", "restore"}, "unexpected USB request")
    job = Path(tempfile.mkdtemp(prefix=mode + "-", dir=root))
    cmd = ["docker", "run", "--network", "none", "--rm", "-e", f"OWNER={os.getuid()}:{os.getgid()}",
           "-v", f"{job}:/job", "-v", f"{SRC}/station:/station:ro"]
    for name in ("update", "flasher.sh", "reference.json"):
        cmd.extend(["-v", f"{KIT}/{name}:/vendor/{name}:ro"])
    if mode != "simulate":
        cmd.extend(["--device-cgroup-rule=c 189:* rmw", "-v", "/dev/bus/usb:/dev/bus/usb"])
        print("Подключи по USB только целевую Капсулу Мини. Ожидание до 120 секунд.", flush=True)
    if mode in ("flash", "simulate"):
        cmd.extend(["-v", f"{root}/out:/image:ro"])
    if original:
        cmd.extend(["-v", f"{original}:/original:ro"])
    RUN(cmd + [USB, "bash", "/station/usb.sh", mode], check=True)
    require((job / "complete").is_file(), "incomplete USB job")
    return job / "target"


def rehearsal(original):
    expected = read(KIT / "reference.json")
    actual = audit(original)
    require(expected == actual, "reference dump mismatch")
    compatible(actual, expected, rehearsal=True)
    with tempfile.TemporaryDirectory(dir=BASE) as tmp:
        dst = Path(tmp)
        build(dst, "sandbox", "Проверка")
        usb("simulate", dst, original)
    print("Offline rehearsal passed. No devices accessed.")


def attempted(root):
    return any(root.glob("flash-*/started"))


def prepared(root, slug, room):
    if not root.exists():
        with tempfile.TemporaryDirectory(dir=NODES) as tmp:
            stage = Path(tmp) / "ready"
            stage.mkdir()
            build(stage, slug, room)
            stage.rename(root)
    profile = read(root / "profile.json")
    require((profile["slug"], profile["room"], profile["version"]) == (slug, room, VERSION),
            "profile already reserved; use the same release and room")
    require(not attempted(root), "write already attempted; use resume or rollback")
    original = root / "stock"
    if not original.exists():
        captured = usb("backup", root)
        manifest = audit(captured)
        write(captured / "manifest.json", manifest)
        compatible(manifest, read(KIT / "reference.json"))
        for p in NODES.glob("*/stock/manifest.json"):
            require(read(p)["device"] != manifest["device"], "board already registered")
        captured.rename(original)
    verified(root)
    archive = root / "stock.tar"
    if not archive.exists():
        RUN(["tar", "cf", root / "copy.tmp", "-C", root, "stock"], check=True)
        (root / "copy.tmp").rename(archive)
    RUN(["tar", "df", archive, "-C", root], check=True)
    print("Заводская копия проверена. Передаю вторую копию на компьютер.", flush=True)


def verified(root):
    original = root / "stock"
    current = audit(original)
    require(current == read(original / "manifest.json"), "damaged stock dump")
    compatible(current, read(KIT / "reference.json"))
    return current


def apply(root, mode, receipt):
    manifest = verified(root)
    require(receipt == sha(root / "stock.tar"), "second copy mismatch")
    if mode == "flash":
        require(not attempted(root), "never retry automatically")
        image(root / "out")
        require(sha(root / "out/SHA256SUMS") == read(root / "profile.json")["sums"],
                "image changed")
    else:
        require(attempted(root) and not (root / "restored").exists(), "no install to roll back")
    code = f"{mode} {root.name} {manifest['device'][:8]}"
    print("Будут заменены загрузочные разделы ОС, система и данные целевой колонки.")
    require(sys.stdin.isatty() and input(f"Для подтверждения введи «{code}» → ") == code,
            "cancelled before write")
    usb(mode, root, root / "stock")
    (root / ("restored" if mode == "restore" else "installed")).touch()


HEALTH = """set -e
test -d /sys/class/bluetooth/hci0
test -e /sys/class/net/wlan0
for svc in sshd iwd bluetooth pulseaudio nqptp shairport-sync marusia-d astra-mini; do
    rc-service "$svc" status >/dev/null 2>&1
done
ss -ltn | grep -q ':6053 '
ss -ltn | grep -q '127.0.0.1:6055 '
ss -tn | grep -q '127.0.0.1:6055 '
PULSE_SERVER=unix:/var/run/pulse/native pactl list short sources | grep -q micboost_echo_cancel
cat /etc/station-id
hostname
cat /sys/class/net/wlan0/address
sha256sum /usr/local/bin/astra-mini | cut -d' ' -f1
"""


def discover(root, connected=False):
    require((root / "installed").is_file() and not (root / "restored").exists(),
            "no completed installation")
    profile = read(root / "profile.json")
    host = "astra-" + root.name
    deadline = time.monotonic() + (90 if connected else 240)
    while time.monotonic() < deadline:
        try:
            resolved = sp.check_output(["avahi-resolve-host-name", "-4", host + ".local"],
                                       timeout=6, stderr=sp.DEVNULL).split()
            addr = ipaddress.IPv4Address(resolved[1].decode())
            require(addr.is_private and not addr.is_loopback, "invalid mDNS reply")
            check = HEALTH
            if connected:
                check += f"ss -tn | grep ':6053 ' | grep -Fq '{profile['peer']}:'\n"
            response = sp.check_output(["ssh", "-i", KEY, "-oBatchMode=yes", "-oIdentitiesOnly=yes",
                "-oConnectTimeout=4", "-oStrictHostKeyChecking=yes", "-oHostKeyAlgorithms=ssh-ed25519",
                "-oGlobalKnownHostsFile=/dev/null", f"-oUserKnownHostsFile={root}/hosts",
                f"-oHostKeyAlias={host}", f"root@{addr}", check], timeout=12, stderr=sp.DEVNULL)
            marker, name, mac, voice = response.decode().splitlines()
            require(marker == (root / "marker").read_text().strip() and name == host and
                    voice == profile["voice"], "unexpected speaker or client")
            require(re.fullmatch("([a-f0-9]{2}:){5}[a-f0-9]{2}", mac), "radio MAC")
            if connected:
                print("Wi-Fi, hci0, PulseAudio, AirPlay services, panel, Astra and HA connection OK")
            else:
                print(json.dumps(dict(slug=root.name, host=str(addr), mac=mac, port=6053,
                      noise_psk=base64.b64encode((root / "noise").read_bytes()).decode())))
            return
        except (sp.SubprocessError, IndexError):
            time.sleep(4)
    raise SystemExit("Health check timed out. Check Wi-Fi and HA. Use resume without reflashing.")


def main():
    os.umask(0o077)
    op, *args = sys.argv[1:]
    lock = (BASE / "station.lock").open("a")
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    if op == "rehearse":
        preflight()
        rehearsal((BASE / "reference").resolve(strict=True))
        return
    slug, *args = args
    validate(slug, "Room")
    NODES.mkdir(exist_ok=True)
    root = NODES / slug
    if op == "prepare":
        preflight()
        prepared(root, slug, *args)
        return
    require(read(root / "profile.json")["version"] == VERSION, "use original release")
    if op == "copy":
        with (root / "stock.tar").open("rb") as src:
            shutil.copyfileobj(src, sys.stdout.buffer)
    elif op in ("flash", "restore"):
        preflight()
        apply(root, op, *args)
    elif op in ("discover", "verify"):
        discover(root, op == "verify")
    else:
        raise SystemExit(2)


if __name__ == "__main__":
    main()

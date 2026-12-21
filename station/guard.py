"""Checks shared by the offline builder, recovery and isolated USB worker."""
import hashlib
import json
import re
import sys
from pathlib import Path

M = 1024 * 1024
PEB = 131072
SIZES = dict(bootloader=2*M, tpl=8*M, misc=2*M, boot_a=16*M, boot_b=16*M,
             system_a=64*M, system_b=64*M)
SIZES.update({"rsv-bbt": M//2, "rsv-env": M, "rsv-keys": M, "rsv-ddr": M//4,
              "rsv-dtbrsv": M//2, "nand-full.raw": 264*M})
STOCK = "run storeboot"
LINUX = "run ka kb kc kd"


def require(ok, msg):
    if not ok:
        raise ValueError(msg)


def sha(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(M), b""):
            h.update(chunk)
    return h.hexdigest()


def identity(path, commands):
    rows = path.read_bytes().decode("latin1").splitlines()

    def field(key):
        found = [line.split("=", 1)[1] for line in rows if line.startswith(key + "=")]
        require(len(found) == 1, "missing or ambiguous " + key)
        return found[0].lower()

    require(field("bootcmd") in commands, "unexpected boot command")
    uid, mac = field("deviceid"), field("ethaddr")
    require(re.fullmatch("[0-9a-f]{16}", uid) and len(set(uid)) > 1, "invalid deviceid")
    require(re.fullmatch("([a-f0-9]{2}:){5}[a-f0-9]{2}", mac)
            and int(mac[:2], 16) % 2 == 0 and int(mac.replace(":", ""), 16), "invalid mac")
    return hashlib.sha256((uid + "/" + mac).encode()).hexdigest()


def audit(root):
    stock = root / "dump/stock"
    device = identity(root / "env.txt", [STOCK])
    files = {}
    for part, size in SIZES.items():
        p = stock / (part + ".bin")
        require(p.is_file() and not p.is_symlink() and p.stat().st_size == size,
                "unexpected geometry or short read: " + part)
        files[part] = sha(p)
    data = stock / "data.bin"
    size = data.stat().st_size
    require(76*M <= size <= 78*M and size % PEB == 0, "unexpected data size")
    files["data"] = sha(data)
    files["environment"] = sha(root / "env.txt")
    return dict(device=device, hashes=files, missing_data_pebs=(78*M-size)//PEB)


def compatible(current, reference, rehearsal=False):
    c, r = current["hashes"], reference["hashes"]
    if not rehearsal:
        require(current["device"] != reference["device"] and c["rsv-keys"] != r["rsv-keys"],
                "protected original speaker")
    require(any(all(c[part+s] == r[part+s] for part in ("boot_", "system_"))
                for s in ("a", "b")), "unknown stock build or board revision")


def validate_target(manifest, env, keys, restore=False):
    require(identity(env, [LINUX, STOCK] if restore else [STOCK]) == manifest["device"]
            and sha(keys) == manifest["hashes"]["rsv-keys"], "board changed")


def image(out):
    require(not (out / "TEST-ONLY").exists(), "test image")
    checks = (out / "SHA256SUMS").read_text().splitlines()
    for name, limit in (("Image", 25*M), ("vk-mini-a113x.dtb", M), ("rootfs.ubi", 134*M)):
        p = out / name
        require(0 < p.stat().st_size <= limit and not p.is_symlink(), "size: " + name)
        require(sha(p) + "  " + name in checks, "image checksum: " + name)
    require((out / "rootfs.ubi").stat().st_size % PEB == 0, "unaligned UBI")


if __name__ == "__main__":
    action, *args = sys.argv[1:]
    if action == "reference":
        print(json.dumps(audit(Path(args[0]))))
    elif action == "initial":
        require(identity(Path(args[0]), [STOCK]) != json.loads(Path(args[1]).read_text())["device"],
                "protected original speaker")
    elif action in ("flash", "restore"):
        validate_target(json.loads(Path(args[0]).read_text()), Path(args[1]), Path(args[2]),
                        action == "restore")
    else:
        raise SystemExit(2)

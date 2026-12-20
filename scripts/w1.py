"""Recover just the W1 controller firmware from our known stock hciattach."""
import hashlib
from pathlib import Path
import struct
import sys

src = Path(sys.argv[1]).read_bytes()
if hashlib.sha256(src).hexdigest() != 'a47845c5b37493b8546029b0698cb673ad85ce2fe76143a02373017a7900ec98':
    sys.exit("Unexpected hciattach. Offsets valid only on the original device build.")
dccm = src[146305:211841]
iccm = src[211841:211841 + 327680]
fw = struct.pack('<II', len(iccm), len(dccm)) + iccm + dccm
if hashlib.sha256(fw).hexdigest() != Path('locks/w1.sha256').read_text().split()[0]:
    sys.exit("Unexpected W1 controller code")
Path('inputs').mkdir(exist_ok=True)
Path('inputs/w1_bt_fw_uart.bin').write_bytes(fw)

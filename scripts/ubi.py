"""Check 128 KiB UBI physical erase blocks and relocate any marked for skipping.
Indices are relative to the beginning of rootfs, never absolute NAND offsets.
"""
from pathlib import Path
import struct
import sys
import zlib

PEB = 131072

def validate(data):
    if not data or len(data) % PEB or len(data) > 1600 * PEB:
        raise ValueError('Invalid UBI size')
    for offset in range(0, len(data), PEB):
        hdr = data[offset:offset+64]
        if hdr[:5]!=b'UBI#\x01' or struct.unpack_from('>II',hdr,16)!=(2048,4096):
            raise ValueError('Unexpected NAND geometry')
        if zlib.crc32(hdr[:60]) ^ 0xffffffff != int.from_bytes(hdr[60:64],'big'):
            raise ValueError('Invalid EC header checksum')
        if data[offset+2048:offset+2052] not in (b'UBI!',b'\xff'*4):
            raise ValueError('Invalid VID header')

def relocate(data, bad):
    validate(data)
    if any(i<0 or i>=1600 for i in bad):
        raise ValueError('Use only relative indices in the target rootfs volume')
    empty=data[:64]+b'\xff'*(PEB-64)
    for index in sorted(set(bad)):
        start = index*PEB
        if start >= len(data):
            break
        data.extend(data[start:start+PEB])
        data[start:start+PEB] = empty
    validate(data)
    return data

if __name__=='__main__':
    path, skip = map(Path,sys.argv[1:])
    indices=[int(i) for row in skip.read_text().splitlines()
             if (i:=row.split('#')[0].strip())] if skip.exists() else []
    result=relocate(bytearray(path.read_bytes()),indices)
    path.write_bytes(result)
    print('UBI size',len(result),'bytes. Verify capacity and bad-block map before use.')

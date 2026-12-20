#!/usr/bin/env python3
"""Read-only MODVERSIONS audit for two published Capsula Mini arm64 Images.
Usage: python3 check-marusia.py firmware/Image [--build /path/to/objtree] [file.ko[.zst] ...]
Pass all provider modules too. Exit 1 means CRC mismatch or unresolved imports,
2 means unsupported inputs. No installation or modification of modules.
"""
import argparse
import hashlib
from pathlib import Path
import re
import struct
import subprocess
import sys

# PREL32 export table, then GPL exports, then corresponding 32-bit CRC arrays.
# Offsets are specific to these exact raw Images. Refuse any other binary.
IMAGES = {
    'c5ea1a83333843737e1e329bbb46243efdc18c00812779fe76d03170af23a933': (0xd46b68, 0xd638f0),
    '7a155fcd0fbab5af149094f408e3bbb2209d478e4adac924659cd2b049014226': (0xd38850, 0xd555d8),
}

def string(data, offset):
    return data[offset:data.index(b'\0', offset)].decode('ascii')

def kernel(path):
    data = path.read_bytes()
    sha = hashlib.sha256(data).hexdigest()
    if sha not in IMAGES:
        raise ValueError('Unknown Image SHA-256 ' + sha)
    start, end = IMAGES[sha]
    symbols = {}
    for index, pos in enumerate(range(start + 4, end, 12)):
        name = string(data, pos + struct.unpack_from('<i', data, pos)[0])
        symbols[name] = struct.unpack_from('<I', data, end + 4*index)[0]
    if len(symbols) != 9846 or symbols.get('module_layout') != 0xeb0faea7:
        raise ValueError('Invalid export table')
    print(f'Image {sha} | {len(symbols)} kernel exports')
    return symbols

def module(path):
    data = (subprocess.check_output(['zstd', '-dc', '--', str(path)])
            if path.suffix == '.zst' else path.read_bytes())
    if data[:6] != b'\x7fELF\x02\x01' or struct.unpack_from('<HH',data,16) != (1,183):
        raise ValueError(f'{path}: expected little-endian arm64 ELF relocatable')
    base = struct.unpack_from('<Q',data,40)[0]
    ent, count, strings = struct.unpack_from('<HHH',data,58)
    headers = [struct.unpack_from('<IIQQQQIIQQ', data, base+i*ent) for i in range(count)]
    names = [string(data,headers[strings][4]+h[0]) for h in headers]
    sec = {n:data[h[4]:h[4]+h[5]] for n,h in zip(names,headers) if h[1]!=8}
    magic = re.search(rb'(?:^|\0)vermagic=([^\0]+)',sec['.modinfo'])
    if not magic or magic[1].strip() != b'6.18.56-vk-mini-a113x SMP preempt mod_unload modversions aarch64':
        raise ValueError(f'{path}: unexpected vermagic')
    required = {name.rstrip(b'\0').decode('ascii'):crc for crc,name in
                struct.iter_unpack('<Q56s',sec['__versions'])}
    if 'module_layout' not in required:
        raise ValueError(f'{path}: missing module_layout')
    exports = {}
    for off, _, _, shndx, value, _ in struct.iter_unpack('<IBBHQQ',sec['.symtab']):
        if shndx >= len(names) or names[shndx] not in ('__ksymtab', '__ksymtab_gpl'):
            continue
        key = string(sec['.strtab'],off)
        if key.startswith('__ksymtab_'):
            crcs = sec[names[shndx].replace('ksymtab','kcrctab')]
            exports[key[10:]] = struct.unpack_from('<I',crcs,4*(value//12))[0]
    return required, exports

def compare(label, actual, expected, verbose):
    missing = sorted(actual.keys()-expected.keys())
    bad = sorted(s for s in actual if s in expected and actual[s]!=expected[s])
    print(f'{label}: checked={len(actual)-len(missing)} mismatched={len(bad)} unresolved={len(missing)}')
    for s in (bad if verbose else bad[:3]):
        print(f'  {s} actual=0x{actual[s]:08x} expected=0x{expected[s]:08x}')
    if missing:
        print('  No provider:', ', '.join(missing if verbose else missing[:5]))
    return bool(missing or bad)

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('image',type=Path)
    parser.add_argument('modules',type=Path,nargs='*')
    parser.add_argument('--build',type=Path,help='Kbuild output directory for .cmd probes or full Module.symvers')
    parser.add_argument('-v','--verbose',action='store_true')
    args = parser.parse_intermixed_args()
    expected = kernel(args.image)
    failed = False
    if args.build:
        symvers = args.build/'Module.symvers'
        if symvers.exists():
            symbols = {}
            for line in symvers.read_text().splitlines():
                crc, name, owner, *_ = line.split()
                if owner == 'vmlinux':
                    symbols[name] = int(crc,16)
            if not symbols:
                raise ValueError('No vmlinux exports in Module.symvers')
            failed |= compare('vmlinux',symbols,expected,args.verbose)
            absent = expected.keys()-symbols.keys()
            if absent:
                print('Missing kernel exports in build:',len(absent))
                failed = True
        else:
            for cmd, probes in [('drivers/base/.core.o.cmd', ['_dev_warn','dev_err_probe']),
                                ('net/core/.skbuff.o.cmd', ['skb_put'])]:
                pairs = re.findall(r'^#SYMVER\s+(\S+)\s+(0x[0-9a-fA-F]+)',(args.build/cmd).read_text(),re.M)
                values = {s:int(c,16) for s,c in pairs}
                if not set(probes) <= values.keys():
                    raise ValueError('Missing #SYMVER probes in '+cmd)
                failed |= compare(cmd,values,expected,args.verbose)
            print('Partial test only. Full build and module checks still required.')
    imports = {}
    for path in args.modules:
        required, exports = module(path)
        if expected.keys() & exports.keys() or path in imports:
            raise ValueError(f'{path}: duplicate provider or input')
        expected.update(exports)
        imports[path] = required
    for path, required in imports.items():
        failed |= compare(path.name,required,expected,args.verbose)
    if not args.build and not imports:
        parser.error('Supply module paths or --build DIR')
    print('CRC checks only. No hardware, loading or signature test.')
    return int(failed)

if __name__ == '__main__':
    try:
        sys.exit(main())
    except (OSError,ValueError,KeyError,struct.error,IndexError,subprocess.CalledProcessError) as exc:
        print('Input error:',exc,file=sys.stderr)
        sys.exit(2)

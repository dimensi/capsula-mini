from pathlib import Path
import sys
import unittest
import struct
import zlib

sys.path.insert(0, 'scripts')
import abi
import ubi

def block(number):
    data = bytearray(b'\xff' * ubi.PEB)
    data[:5] = b'UBI#\x01'
    struct.pack_into('>II', data, 16, 2048, 4096)
    struct.pack_into('>I', data, 60, zlib.crc32(data[:60]) ^ 0xffffffff)
    data[2048:2052] = b'UBI!'
    data[4100] = number
    return data

class BuildTest(unittest.TestCase):
    def test_bad_tail_and_duplicates(self):
        data = block(0)+block(1)+block(2)
        result = ubi.relocate(data, [3, 1, 1, 77])
        self.assertEqual(len(result), 5*ubi.PEB)
        self.assertEqual(result[-ubi.PEB:], block(1))
        self.assertEqual(result[2*ubi.PEB:3*ubi.PEB], block(2))
        for i in (1,3):
            self.assertEqual(result[ubi.PEB*i+2048],255)

    def test_reject_bad_input(self):
        for indices in ([-1],[1600]):
            with self.assertRaises(ValueError):
                ubi.relocate(block(0),indices)
        damaged = block(0)
        damaged[7] ^= 1
        with self.assertRaises(ValueError):
            ubi.validate(damaged)
        with self.assertRaises(ValueError):
            abi.kernel(Path('README.md'))

    def test_locks(self):
        rows=[row.split('\t') for row in Path('locks/packages.tsv').read_text().splitlines()]
        self.assertEqual(len(set(row[0] for row in rows)),304)
        download=[row.split('\t') for row in Path('locks/alpine.tsv').read_text().splitlines()]
        self.assertEqual(len(download),292)
        self.assertEqual({(path,digest) for _,path,digest in download},
                         {(row[3],row[4]) for row in rows if row[3].startswith('inputs/')})
        self.assertEqual(len(Path('locks/radio.sha256').read_text().splitlines()),4)

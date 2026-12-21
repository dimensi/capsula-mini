import base64
import io
import json
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import patch

from station import guard, node


class Safety(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.d = Path(temp.name)
        self.env = self.d / "env"
        self.keys = self.d / "keys"
        self.keys.write_bytes(b"test")
        self.stock = "deviceid=0123456789abcdef\nethaddr=02:00:00:00:00:01\nbootcmd=run storeboot\n"
        self.env.write_text(self.stock)
        self.manifest = dict(device=guard.identity(self.env, [guard.STOCK]),
                             hashes={"rsv-keys": guard.sha(self.keys)})

    def test_live_identity_must_still_match(self):
        guard.validate_target(self.manifest, self.env, self.keys)
        for text in (self.stock * 2, self.stock.replace(":01", ":02"), "",
                     self.stock.replace("run storeboot", guard.LINUX)):
            self.env.write_text(text)
            with self.assertRaises(ValueError):
                guard.validate_target(self.manifest, self.env, self.keys)
        guard.validate_target(self.manifest, self.env, self.keys, True)
        self.keys.write_bytes(b"other")
        with self.assertRaises(ValueError):
            guard.validate_target(self.manifest, self.env, self.keys, True)

    def test_protect_original_and_check_matching_slot(self):
        ref = dict(device="1", hashes={"boot_a": "A", "system_a": "B", "boot_b": "C",
                                      "system_b": "D", "rsv-keys": "original"})
        with self.assertRaises(ValueError):
            guard.compatible(ref, ref)
        second = dict(device="2", hashes={**ref["hashes"], "rsv-keys": "second"})
        guard.compatible(second, ref)
        second["hashes"].update(boot_a="X", system_b="Y")
        with self.assertRaises(ValueError):
            guard.compatible(second, ref)

    def test_short_nand_read(self):
        self.env.rename(self.d / "env.txt")
        stock = self.d / "dump/stock"
        stock.mkdir(parents=True)
        (stock / "bootloader.bin").write_bytes(b"short")
        with self.assertRaisesRegex(ValueError, "short read"):
            guard.audit(self.d)

    def test_image_checksum_and_size(self):
        files = [self.d / name for name in ("Image", "vk-mini-a113x.dtb", "rootfs.ubi")]
        for p in files:
            p.write_bytes(bytes(guard.PEB))
        (self.d / "SHA256SUMS").write_text("".join(guard.sha(p)+"  "+p.name+"\n" for p in files))
        guard.image(self.d)
        files[2].write_bytes(b"x"*guard.PEB)
        with self.assertRaisesRegex(ValueError, "checksum"):
            guard.image(self.d)
        with files[2].open("wb") as stream:
            stream.truncate(135*guard.M)
        with self.assertRaisesRegex(ValueError, "size"):
            guard.image(self.d)

    def test_no_command_injection_or_reserved_nodes(self):
        node.validate("bedroom", "Спальня")
        for slug, room in [("mini", "Room"), ("ab--cd", "Room"), ("../test", "Room"),
                           ("bedroom", 'a";'), ("bedroom", "bad\nname")]:
            with self.assertRaises(ValueError):
                node.validate(slug, room)

    def test_no_write_before_backup_confirmation(self):
        (self.d / "stock.tar").write_bytes(b"copy")
        with patch.object(node, "verified", return_value=self.manifest), \
             patch.object(node, "usb") as usb:
            with self.assertRaisesRegex(ValueError, "copy mismatch"):
                node.apply(self.d, "flash", "wrong")
            with self.assertRaisesRegex(ValueError, "no install"):
                node.apply(self.d, "restore", guard.sha(self.d / "stock.tar"))
            usb.assert_not_called()

    def test_no_automatic_retry(self):
        (self.d / "stock.tar").touch()
        with patch.object(node, "verified", return_value=self.manifest), \
             patch.object(node, "usb") as usb:
            (self.d / "flash-1").mkdir()
            (self.d / "flash-1/started").touch()
            with self.assertRaisesRegex(ValueError, "never retry"):
                node.apply(self.d, "flash", guard.sha(self.d / "stock.tar"))
            usb.assert_not_called()

    def test_simulation_has_no_usb_mapping(self):
        with patch.object(node, "RUN") as docker:
            with self.assertRaisesRegex(ValueError, "incomplete"):
                node.usb("simulate", self.d, self.d)
            cmd = " ".join(docker.call_args.args[0])
            self.assertNotIn("/dev/bus/usb", cmd)
            self.assertNotIn("privileged", cmd)
            self.assertIn("--network none", cmd)

    def test_one_command_and_resume(self):
        cli = runpy.run_path("capsula")["main"]
        (self.d / "station.json").write_text("{}")
        order = []
        key = base64.b64encode(bytes(32)).decode()

        def remote(args, stream=None, tty=False):
            order.append(args[0])
            if args[0] == "copy":
                stream.write(b"stock")
            if args[0] == "discover":
                return json.dumps(dict(slug="room", noise_psk=key))

        def ha(obj, *opts):
            order.append(opts[0] if opts else "pair")
            if not opts:
                self.assertEqual(obj["noise_psk"], key)
            return dict(satellite_id="test", area_id="room", music="example")

        with patch.dict(cli.__globals__, LOCAL=self.d, remote=remote, ha=ha), \
             patch.object(node.os, "umask"), patch("sys.stdout", new_callable=io.StringIO) as out:
            with patch.object(sys, "argv", ["capsula", "install", "room", "Room"]):
                cli()
            self.assertEqual(order, ["--check", "prepare", "copy", "flash", "discover", "pair", "verify"])
            order.clear()
            with patch.object(sys, "argv", ["capsula", "resume", "room"]):
                cli()
            self.assertEqual(order, ["discover", "pair", "verify"])
            self.assertNotIn(key, out.getvalue())

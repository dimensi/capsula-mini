import hashlib
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class PanelTest(unittest.TestCase):
    def test_locked_profile(self):
        directory = Path('panel/integration')
        expected = dict(line.split()[::-1] for line in (directory / 'panel.sha256').read_text().splitlines())
        self.assertEqual(set(expected), {'airplay.alsa', 'lva.pa', 'panel-arm64', 'shairport-sync.conf', 'stage.sh'})
        for name, digest in expected.items():
            if name != 'panel-arm64':
                self.assertEqual(hashlib.sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        subprocess.run(['sh', '-n', directory / 'stage.sh'], check=True)

    def test_missing_panel_fails_before_packaging(self):
        with tempfile.TemporaryDirectory() as tmp:
            shutil.copy('Makefile', tmp)
            profile = Path(tmp) / 'panel/integration'
            profile.mkdir(parents=True)
            shutil.copy('panel/integration/panel.sha256', profile)
            for choice in ['v1', 'ap2', 'typo']:
                result = subprocess.run(['make', 'verify', 'PANEL=' + choice, 'rootfs=false'],
                                        cwd=tmp, capture_output=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((Path(tmp) / 'out').exists())

    def test_ap2_requires_matching_receiver_before_packaging(self):
        with tempfile.TemporaryDirectory() as tmp:
            shutil.copy('Makefile', tmp)
            profile = Path(tmp) / 'panel/integration'
            profile.mkdir(parents=True)
            (profile / 'panel-arm64').write_bytes(b'panel')
            (profile / 'panel.sha256').write_text(hashlib.sha256(b'panel').hexdigest() + '  panel-arm64\n')
            output = Path(tmp) / 'ap2/out'
            output.mkdir(parents=True)
            shutil.copy('ap2/expected.sha256', output.parent)
            for line in (output.parent / 'expected.sha256').read_text().splitlines():
                digest, name = line.split()
                self.assertRegex(digest, '^[0-9a-f]{64}$')
                self.assertEqual(Path(name).name, name)
                (output / name).write_bytes(b'wrong build')
            result = subprocess.run(['make', 'verify-offline', 'PANEL=ap2', 'rootfs=false'],
                                    cwd=tmp, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(b'shairport-sync', result.stdout)
            self.assertFalse((Path(tmp) / 'out').exists())

    def test_receiver_service_scripts(self):
        for name in ('compile.sh', 'stage.sh', 'shairport.init', 'nqptp.init'):
            subprocess.run(['sh', '-n', Path('ap2') / name], check=True)
        self.assertIn('service_type = "airplay2"', Path('ap2/shairport-sync.conf').read_text())
        self.assertIn('volume_range_db = 60;', Path('ap2/shairport-sync.conf').read_text())
        self.assertNotIn('volume_control_profile =', Path('ap2/shairport-sync.conf').read_text())
        self.assertIn('ignore_volume_control = "no"', Path('ap2/shairport-sync.conf').read_text())

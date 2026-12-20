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
            for choice in ['v1', 'typo']:
                result = subprocess.run(['make', 'verify', 'PANEL=' + choice, 'rootfs=false'],
                                        cwd=tmp, capture_output=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((Path(tmp) / 'out').exists())

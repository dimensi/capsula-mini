from pathlib import Path
import re
import unittest


class CaptureGain(unittest.TestCase):
    def test_mixer_state(self):
        text = Path("config/asound.state").read_text()
        self.assertEqual(text.count("name 'Mic Boost Capture Volume'"), 1)
        gain = text.split("name 'Mic Boost Capture Volume'")[1].split("\n\t}")[0]
        self.assertEqual(re.findall(r"\bvalue\.[01] (\d+)", gain), ["104", "104"])
        self.assertEqual(re.findall(r"dbvalue\.[01] (\d+)", gain), ["3348", "3348"])
        self.assertIn("range '0 - 120'", gain)

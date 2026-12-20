"""Install only exact locked packages. Never solve against a moving network repo."""
from pathlib import Path
import hashlib
import subprocess
import sys

def fail(message):
    raise SystemExit(message)

files, expected = [], {}
for line in Path('locks/packages.tsv').read_text().splitlines():
    name, version, identity, path, digest = line.split('\t')
    if name in expected or hashlib.sha256(Path(path).read_bytes()).hexdigest() != digest:
        fail('Package mismatch: ' + name)
    files.append(path)
    expected[name] = version, identity
if len(files) != 304:
    fail('Incomplete package lock')
root = Path(sys.argv[1]).resolve()
if len(sys.argv) == 2:
    subprocess.run(['build/sbin/apk.static', '--root', str(root), '--initdb',
                    '--arch', 'aarch64', '--allow-untrusted', '--no-network',
                    '--no-progress', '--repositories-file', '/dev/null', 'add', *files], check=True)
installed = {}
for entry in (root / 'lib/apk/db/installed').read_text().strip().split('\n\n'):
    row = dict(line.split(':',1) for line in entry.splitlines() if line.startswith(('P:', 'V:', 'C:')))
    installed[row['P']] = row['V'], row['C']
if installed != expected:
    fail('Unexpected packages: ' + str(installed.items() ^ expected.items()))
print('304 package versions and APK identities verified')

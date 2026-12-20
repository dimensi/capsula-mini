"""Populate the cache from Alpine, never substitute a different build."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from hashlib import sha256
import subprocess
import sys
import tempfile

def fetch(line):
    repo, name, digest = line.split('\t')
    path = Path(name)
    if path.is_file():
        if sha256(path.read_bytes()).hexdigest() != digest:
            raise ValueError('Wrong cached file: '+name)
        return
    url = f'https://dl-cdn.alpinelinux.org/alpine/v3.24/{repo}/aarch64/{path.name}'
    with tempfile.NamedTemporaryFile(dir='inputs') as tmp:
        subprocess.run(['curl','-fsS','--retry','2','--max-time','90',url,'-o',tmp.name],check=True)
        if sha256(Path(tmp.name).read_bytes()).hexdigest()!=digest:
            raise ValueError('Changed upstream APK: '+name)
        path.write_bytes(Path(tmp.name).read_bytes())

Path('inputs').mkdir(exist_ok=True)
with ThreadPoolExecutor(max_workers=4) as pool:
    tasks=[pool.submit(fetch,row) for row in Path('locks/alpine.tsv').read_text().splitlines()]
    errors=[str(task.exception()) for task in tasks if task.exception()]
if errors:
    sys.exit('\n'.join(errors))
print(len(tasks), 'verified Alpine APKs')

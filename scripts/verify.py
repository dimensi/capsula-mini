"""Fail before packing on missing services, stale modules, or wrong audio profile."""
from pathlib import Path
import subprocess as sp
import sys
import abi

root = Path(sys.argv[1])
def require(ok, msg):
    if not ok:
        raise SystemExit(str(msg))

require(root.stat().st_uid == 0 and root.stat().st_mode & 0o777 == 0o755, 'Root must be 0:0755')
for name in ('etc', 'usr', 'lib', 'var', 'usr/local', 'etc/init.d'):
    st = (root / name).stat()
    require(st.st_uid == 0 and st.st_mode & 0o777 == 0o755, name)
for name in ('root', 'root/.ssh'):
    require((root / name).stat().st_mode & 0o777 == 0o700, name)
services = list((root/'etc/runlevels').glob('*/*'))
for link in services:
    name = '/etc/init.d/' + link.name
    sp.run(['chroot', root, '/bin/sh', '-ec', 'test -x "$1"; /bin/sh -n "$1"', 'check', name],check=True)
    require(link.is_symlink() and str(link.readlink()) == name, link)
for name in 'sshd marusia-d mpd pulseaudio shairport-sync avahi-daemon iwd bluetooth alsa usbgadget'.split():
    require(any(x.name == name for x in services), name)
for name in 'root pulse mpd upmpdcli avahi sendspin-cli klogd'.split():
    require(any(s.startswith(name+':') for s in (root/'etc/passwd').read_text().splitlines()), name)
for name in ('root', 'root/.ssh', 'etc', 'etc/shadow', 'etc/init.d/sshd', 'lib', 'lib/modules'):
    require((root/name).stat().st_uid == 0, name)
for path in ('usr/lib/alsa-lib/libasound_module_pcm_pulse.so','var/lib/alsa/asound.state',
             'usr/local/bin/marusia-d', 'usr/bin/shairport-sync'):
    require((root/path).stat().st_size > 0, path)
require(list((root/'usr/lib').rglob('module-echo-cancel.so')), 'Missing echo cancellation')
pa=(root/'etc/pulse/lva.pa').read_text()
require('auth-anonymous=1' not in pa and 'listen=127.0.0.1' in pa, 'Exposed PulseAudio')
require('set-default-source micboost_echo_cancel' in pa and 'device=single_plugin' not in pa, 'Wrong capture')
require('type delay' not in (root/'etc/asound.conf').read_text(), 'Missing delay plugin')
require(not list((root/'etc/ssh').glob('ssh_host_*')), 'Host keys must be generated on device')
print(len(services), 'enabled service links verified')
modules = sorted((root/'lib/modules').rglob('*.ko.zst'))
require(len(modules)==1282, f'Unexpected module count {len(modules)}')
expected=abi.kernel(Path('firmware/Image'))
imports={}
for path in modules:
    require(path.stat().st_uid == 0 and not path.stat().st_mode & 0o022, path)
    needed, exports=abi.module(path)
    require(not expected.keys() & exports.keys(), f'Duplicate export {path}')
    expected.update(exports)
    imports[path]=needed
for path, needed in imports.items():
    bad=[name for name,value in needed.items() if expected.get(name)!=value]
    require(not bad, f'{path}: {bad[:5]}')
print(len(imports), 'modules,',sum(map(len,imports.values())), 'imports verified')

#!/bin/bash
# Stage only committed source. No devices, upload of personal data, or HA changes.
set -euo pipefail
cd "$(dirname "$0")/.."
server=${1:?SSH alias required}
[[ $server =~ ^[a-zA-Z0-9][a-zA-Z0-9@_.-]+$ ]]
version=$(git show HEAD:station/VERSION)
[[ $version =~ ^v[0-9][0-9a-z.-]+$ ]]
hash=$(git rev-parse HEAD)
git archive HEAD | ssh -T -o BatchMode=yes "$server" "
  set -eu
  umask 077
  cd capsula/station
  mkdir -p releases nodes
  test -d kits/$version
  test ! -e releases/$version
  stage=\$(mktemp -d releases/preparing.XXXXXXXX)
  cd \"\$stage\"
  tar xf -
  echo '$hash' > REVISION
  find . -type f ! -name RELEASE.sha256 -print0 | sort -z | xargs -0 sha256sum > RELEASE.sha256
  sha256sum --status -c RELEASE.sha256
  python3 -B -c 'from station.node import preflight; preflight()'
  cd ../..
  mv -T \"\$stage\" releases/$version
"

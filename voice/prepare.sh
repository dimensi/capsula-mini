#!/bin/sh
set -eu
umask 077
cd "$(dirname "$0")"
mkdir -p .build/models dist
tr=buildroot/package/thirdreality/linux-voice-assistant-cpp
ref=7649f1b9edda8e6cf7dc85bd14e0d8d2645a382c
if [ ! -d .build/tr/.git ]; then
  git init -q .build/tr
  git -C .build/tr remote add origin https://github.com/thirdreality/voice-music-assistant.git
  git -C .build/tr config remote.origin.promisor true
  git -C .build/tr config remote.origin.partialclonefilter blob:none
  git -C .build/tr fetch --depth 1 --filter=blob:none origin "$ref"
  git -C .build/tr update-ref HEAD "$ref"
fi
test "$(git -C .build/tr rev-parse HEAD)" = "$ref"
git -C .build/tr checkout HEAD -- "$tr/third_party/microfrontend" "$tr/src/audio/MicroFeatures.cpp" "$tr/src/audio/MicroFeatures.h" "$tr/src/util/Log.h" "$tr/src/util/Log.cpp" "$tr/proto/api.proto" "$tr/src/protocol/proto_ids.h"
fetch_dependency() {
  directory=$1
  if [ ! -d "$directory/.git" ]; then
    git init -q "$directory"
    git -C "$directory" remote add origin "$2"
    git -C "$directory" fetch --depth 1 origin "$3"
    git -C "$directory" checkout -q --detach "$3"
  fi
  test "$(git -C "$directory" rev-parse HEAD)" = "$3"
  git -C "$directory" diff --exit-code HEAD -- .
}
fetch_dependency .build/noise https://github.com/esphome/noise-c.git 62c2fdca7a874ea898761147bb062ca1cde9f36d
fetch_dependency .build/vad https://github.com/wiseman/py-webrtcvad.git e283ca41df3a84b0e87fb1f5cb9b21580a286b09

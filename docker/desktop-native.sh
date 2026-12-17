#!/usr/bin/env bash
set -euo pipefail

prefix="$(mkdir -p "$1" && cd "$1" && pwd)"
mkdir -p "$prefix/bin" "$prefix/lib"
export INFERENCE_VARIANT=cpu
sh apps/inference/native/onnx.sh "$prefix"
case "$(uname -s)" in
  Linux*)
    sh apps/inference/native/extra.sh "$prefix"
    ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$prefix/share"
case "$(uname -s)" in
  Linux*)
    cp "$(command -v espeak-ng)" "$prefix/bin/"
    cp -R /usr/lib/*/libespeak-ng.so* "$prefix/lib/"
    cp -R /usr/lib/*/libsonic.so* "$prefix/lib/"
    cp -R /usr/lib/*/libpcaudio.so* "$prefix/lib/"
    data=$(dpkg -L espeak-ng-data | grep '/espeak-ng-data$' | head -n 1)
    cp -R "$data" "$prefix/share/"
    ;;
  Darwin*)
    espeak_prefix=$(brew --prefix espeak-ng)
    cp "$espeak_prefix/bin/espeak-ng" "$prefix/bin/"
    cp -R "$espeak_prefix/share/espeak-ng-data" "$prefix/share/"
    dylibbundler -b -x "$prefix/bin/espeak-ng" -d "$prefix/lib/" -p '@loader_path/../lib/' -cd -of
    ;;
  MINGW*|MSYS*)
    curl -fsSL https://github.com/espeak-ng/espeak-ng/releases/download/1.52.0/espeak-ng.msi -o "$tmp/espeak-ng.msi"
    echo "7f673c709ea5dd579d3b5ebb98688cc575328a6ab7438d2bc405b88cedaeafb9  $tmp/espeak-ng.msi" | sha256sum -c -
    mkdir "$tmp/espeak"
    MSYS2_ARG_CONV_EXCL='*' msiexec.exe /a "$(cygpath -w "$tmp/espeak-ng.msi")" /qn TARGETDIR="$(cygpath -w "$tmp/espeak")"
    espeak=$(find "$tmp/espeak" -iname espeak-ng.exe -print -quit)
    data=$(find "$tmp/espeak" -type d -name espeak-ng-data -print -quit)
    test -n "$espeak" && test -n "$data"
    cp "$espeak" "$prefix/bin/"
    find "$(dirname "$espeak")" -maxdepth 1 -iname '*.dll' -exec cp {} "$prefix/lib/" \;
    cp -R "$data" "$prefix/share/"
    ;;
esac
case "$(uname -s)" in
  Linux*)
    asset=crispasr-linux-x86_64.tar.gz
    hash=f1b5c0d8908a40c2ac7671c1bd8cdae185edd303148fecbd167bd8cefdc874ef
    ffasset=ffmpeg-linux-x64
    ffhash=e7e7fb30477f717e6f55f9180a70386c62677ef8a4d4d1a5d948f4098aa3eb99
    ffname=ffmpeg
    ;;
  Darwin*)
    asset=crispasr-macos-arm64.tar.gz
    hash=025cdb693e4ddfde8e2fb8a43bf07320572039992a4e4071a5481a42afbffd19
    ffasset=ffmpeg-darwin-arm64
    ffhash=a90e3db6a3fd35f6074b013f948b1aa45b31c6375489d39e572bea3f18336584
    ffname=ffmpeg
    ;;
  MINGW*|MSYS*)
    asset=crispasr-windows-x86_64-cpu.zip
    hash=fb8627056e18729c10128e542eb64792ccf77083c2a4f66a14999b37f1d19cbb
    ffasset=ffmpeg-win32-x64
    ffhash=04e1307997530f9cf2fe35cba2ca7e8875ca91da02f89d6c7243df819c94ad00
    ffname=ffmpeg.exe
    ;;
  *) echo 'Unsupported desktop platform' >&2; exit 1 ;;
esac
curl -fsSL "https://github.com/CrispStrobe/CrispASR/releases/download/v0.8.60/$asset" -o "$tmp/$asset"
if command -v sha256sum >/dev/null; then
  echo "$hash  $tmp/$asset" | sha256sum -c -
else
  echo "$hash  $tmp/$asset" | shasum -a 256 -c -
fi
curl -fsSL "https://github.com/eugeneware/ffmpeg-static/releases/download/b6.1.1/$ffasset" -o "$tmp/ffmpeg"
if command -v sha256sum >/dev/null; then
  echo "$ffhash  $tmp/ffmpeg" | sha256sum -c -
else
  echo "$ffhash  $tmp/ffmpeg" | shasum -a 256 -c -
fi
cp "$tmp/ffmpeg" "$prefix/bin/$ffname"
chmod +x "$prefix/bin/$ffname"
mkdir "$tmp/crisp"
case "$asset" in
  *.zip) unzip -q "$tmp/$asset" -d "$tmp/crisp" ;;
  *) tar -xzf "$tmp/$asset" -C "$tmp/crisp" ;;
esac
crisp=$(find "$tmp/crisp" -type f \( -name crispasr -o -name crispasr.exe \) -print -quit)
test -n "$crisp"
cp "$crisp" "$prefix/bin/"
mkdir -p "$prefix/share/crispasr"
find "$tmp/crisp" -type f \( -name LICENSE -o -name THIRD_PARTY_NOTICES.txt \) -exec cp {} "$prefix/share/crispasr/" \;
find "$(dirname "$crisp")" -maxdepth 1 -type f \( -name '*.so*' -o -name '*.dylib' -o -name '*.dll' \) -exec cp {} "$prefix/lib/" \;

git clone --quiet https://github.com/ServeurpersoCom/qwentts.cpp.git "$tmp/qwen"
git -C "$tmp/qwen" checkout --quiet f7e9ad57e01b2fb6a3f55785d683e09a19cc0153
git -C "$tmp/qwen" submodule update --init --recursive
if [[ $(uname -s) == Darwin ]]; then
  export MACOSX_DEPLOYMENT_TARGET=12.0
fi
cmake -S "$tmp/qwen" -B "$tmp/qwen/build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=OFF -DGGML_METAL=OFF
cmake --build "$tmp/qwen/build" --config Release --target tts-server --parallel
if [ -f "$tmp/qwen/build/tts-server.exe" ]; then
  cp "$tmp/qwen/build/tts-server.exe" "$prefix/bin/"
else
  cp "$tmp/qwen/build/tts-server" "$prefix/bin/"
fi

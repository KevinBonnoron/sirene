#!/bin/sh
set -eu

prefix=${1:?usage: onnx.sh PREFIX}
version=1.23.2
case "$(uname -s)" in
 Linux) os=linux; extension=tgz ;;
 Darwin) os=osx; extension=tgz ;;
 MINGW*|MSYS*|CYGWIN*) os=win; extension=zip ;;
 *) echo "unsupported operating system: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
 x86_64|amd64) if [ "$os" = osx ]; then arch=x86_64; else arch=x64; fi ;;
 aarch64|arm64) if [ "$os" = linux ]; then arch=aarch64; else arch=arm64; fi ;;
 *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
suffix=
if [ "${ONNX_CUDA:-0}" = 1 ]; then
 if [ "$arch" != x64 ] || [ "$os" = osx ]; then echo "CUDA ONNX Runtime is only available for Linux and Windows x64" >&2; exit 1; fi
 suffix=-gpu
fi
name=onnxruntime-$os-$arch$suffix-$version
case "$name" in
 onnxruntime-linux-aarch64-1.23.2) hash=7c63c73560ed76b1fac6cff8204ffe34fe180e70d6582b5332ec094810241e5c ;;
 onnxruntime-linux-x64-1.23.2) hash=1fa4dcaef22f6f7d5cd81b28c2800414350c10116f5fdd46a2160082551c5f9b ;;
 onnxruntime-linux-x64-gpu-1.23.2) hash=2083e361072a79ce16a90dcd5f5cb3ab92574a82a3ce0ac01e5cfa3158176f53 ;;
 onnxruntime-osx-arm64-1.23.2) hash=b4d513ab2b26f088c66891dbbc1408166708773d7cc4163de7bdca0e9bbb7856 ;;
 onnxruntime-osx-x86_64-1.23.2) hash=d10359e16347b57d9959f7e80a225a5b4a66ed7d7e007274a15cae86836485a6 ;;
 onnxruntime-win-arm64-1.23.2) hash=1cfe88b6435df3b5fb0e9f6bd7d6f5df1e887b6174de7f6e2a47bab956f3f168 ;;
 onnxruntime-win-x64-1.23.2) hash=0b38df9af21834e41e73d602d90db5cb06dbd1ca618948b8f1d66d607ac9f3cd ;;
 onnxruntime-win-x64-gpu-1.23.2) hash=e77afdbbc2b8cb6da4e5a50d89841b48c44f3e47dce4fb87b15a2743786d0bb9 ;;
 *) echo "no ONNX Runtime $version release for $os $arch${suffix:+ with CUDA}" >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
archive="$tmp/archive.$extension"
curl --proto '=https' --tlsv1.2 -fsSL "https://github.com/microsoft/onnxruntime/releases/download/v$version/$name.$extension" -o "$archive"
if command -v sha256sum >/dev/null 2>&1; then
 echo "$hash  $archive" | sha256sum -c -
else
 echo "$hash  $archive" | shasum -a 256 -c -
fi
if [ "$extension" = zip ]; then unzip -q "$archive" -d "$tmp"; else tar -xzf "$archive" -C "$tmp"; fi
mkdir -p "$prefix/lib" "$prefix/bin"
if [ "$os" = win ]; then
 cp "$tmp/$name/lib/"*.dll "$prefix/bin/"
else
 cp -P "$tmp/$name/lib/"*.so* "$prefix/lib/" 2>/dev/null || [ "$os" = osx ]
 if [ "$os" = osx ]; then cp -P "$tmp/$name/lib/"*.dylib "$prefix/lib/"; fi
fi

#!/bin/sh
set -eu

prefix=${1:?usage: extra.sh PREFIX}
case ${INFERENCE_VARIANT:-cpu} in
  cpu) cuda=OFF ;;
  cuda) cuda=ON ;;
  *) echo "Unsupported INFERENCE_VARIANT: $INFERENCE_VARIANT" >&2; exit 1 ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
export CARGO_BUILD_JOBS=2

checkout() {
  git init -q "$2"
  git -C "$2" remote add origin "$1"
  git -C "$2" fetch -q --depth 1 origin "$3"
  git -C "$2" checkout -q --detach FETCH_HEAD
}

checkout https://github.com/ServeurpersoCom/omnivoice.cpp.git "$work/omni" c86095415d1b5d7983f8892799e0992a9dbce5e9
git -C "$work/omni" submodule update --init --depth 1 ggml
cmake -S "$work/omni" -B "$work/omni-build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=OFF -DGGML_BACKEND_DL=OFF -DGGML_CUDA="$cuda" -DCMAKE_CUDA_ARCHITECTURES='75;80;86;89'
cmake --build "$work/omni-build" --target omnivoice-tts -j 2

checkout https://github.com/Zyphra/ZONOS3-Mini.git "$work/zonos" 77a3bafdeb2eb2b99d1c15d2bf3339b6062bfc74
git -C "$work/zonos" submodule update --init --depth 1 servers/ggml/ggml third_party/zyphra-textnorm
cmake -S "$work/zonos/servers/ggml" -B "$work/zonos-build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=OFF -DGGML_BACKEND_DL=OFF -DGGML_CUDA="$cuda" -DCMAKE_CUDA_ARCHITECTURES='75;80;86;89'
cmake --build "$work/zonos-build" --target zonos3-cli -j 2

mkdir -p "$prefix/bin"
install -m 755 "$work/omni-build/omnivoice-tts" "$prefix/bin/omnivoice-tts"
install -m 755 "$work/zonos-build/zonos3-cli" "$prefix/bin/zonos3-cli"

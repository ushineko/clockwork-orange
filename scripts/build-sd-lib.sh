#!/usr/bin/env bash
# Build the stable-diffusion.cpp shared libraries the stable_diffusion plugin
# embeds (spec 031 R9, spec 034 R1).
#
# Usage: scripts/build-sd-lib.sh <release-tag> <out-dir> [vulkan|cpu|metal]
#
#   <release-tag>  the stable-diffusion.cpp release malina pins, e.g.
#                  master-1088-32d516c (the Makefile's SD_VERSION)
#   <out-dir>      receives the libraries, VERSION and SHA256SUMS
#   backend        vulkan (default) or cpu on Linux and Windows; metal (the
#                  default there) or cpu on macOS
#
# Environment:
#   SD_GLIBC_CEILING  Linux: highest glibc the libraries may need; default 2.39,
#                     the floor of the Ubuntu 24.04 runner and of the GUI today
#   SD_MACOS_MIN      macOS: deployment target and the highest minos any
#                     library may carry; default 13.0, the app's floor
#   SD_SRC            an existing checkout of that tag to build instead of
#                     cloning (local use)
#   JOBS              parallel build jobs; default: all CPUs
#
# Runs on Linux, on macOS (Apple Silicon), and on Windows in Git Bash with
# the MSVC environment loaded (cl, link, dumpbin on PATH, VCToolsRedistDir set:
# the Developer Command Prompt or ilammy/msvc-dev-cmd) and ninja on PATH.
#
# Linux uses upstream's own Linux release flags plus a Release build type: a
# split ggml, every CPU variant loaded at run time, and an $ORIGIN rpath so the
# files find each other wherever they are extracted. Windows uses upstream's
# Windows release flags (the same split, Ninja and cl) and stages the MSVC
# runtime beside the DLLs. macOS links Metal and the CPU backend into ggml
# (ggml cannot build every CPU variant on Apple), embeds the Metal shader
# source, and uses an @loader_path rpath.
#
# Needs: git, cmake, a C++ toolchain; for vulkan the loader headers and glslc
# (Debian/Ubuntu: libvulkan-dev glslc spirv-headers; Windows: the Vulkan SDK).

set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    sed -n '2,13p' "$0" >&2
    exit 2
fi

case "$(uname -s)" in
    Linux) plat=linux ;;
    Darwin) plat=darwin ;;
    MINGW* | MSYS* | CYGWIN*) plat=windows ;;
    *) echo "unsupported build host $(uname -s)" >&2; exit 2 ;;
esac

tag=$1
out=$2
if [ "$plat" = darwin ]; then backend=${3:-metal}; else backend=${3:-vulkan}; fi
ceiling=${SD_GLIBC_CEILING:-2.39}
macos_min=${SD_MACOS_MIN:-13.0}
jobs=${JOBS:-$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 2)}

case "$plat/$backend" in
    linux/vulkan | windows/vulkan) backend_flags=(-DSD_VULKAN=ON) ;;
    darwin/metal) backend_flags=(-DSD_METAL=ON -DGGML_METAL_EMBED_LIBRARY=ON) ;;
    */cpu) backend_flags=() ;;
    *) echo "backend '$backend' is not built on $plat" >&2; exit 2 ;;
esac

# Flags shared by every platform, then each platform's own.
common=(-DCMAKE_BUILD_TYPE=Release -DSD_BUILD_SHARED_LIBS=ON -DSD_BUILD_SHARED_GGML_LIB=ON -DGGML_NATIVE=OFF)
# shellcheck disable=SC2016 # $ORIGIN is for the dynamic loader, not the shell
case "$plat" in
    linux)
        plat_flags=(-DGGML_BACKEND_DL=ON -DGGML_CPU_ALL_VARIANTS=ON
            -DCMAKE_BUILD_WITH_INSTALL_RPATH=ON -DCMAKE_INSTALL_RPATH='$ORIGIN')
        ;;
    darwin)
        plat_flags=(-DCMAKE_OSX_ARCHITECTURES=arm64 -DCMAKE_OSX_DEPLOYMENT_TARGET="$macos_min"
            -DCMAKE_BUILD_WITH_INSTALL_RPATH=ON -DCMAKE_INSTALL_RPATH=@loader_path
            -DCMAKE_INSTALL_NAME_DIR=@rpath)
        ;;
    windows)
        for tool in cl dumpbin ninja; do
            command -v "$tool" >/dev/null || { echo "$tool not on PATH: load the MSVC environment and install ninja" >&2; exit 2; }
        done
        [ -n "${VCToolsRedistDir:-}" ] || { echo "VCToolsRedistDir is not set: load the MSVC environment" >&2; exit 2; }
        plat_flags=(-G Ninja -DCMAKE_C_COMPILER=cl -DCMAKE_CXX_COMPILER=cl -DCMAKE_CXX_FLAGS=/bigobj
            -DGGML_BACKEND_DL=ON -DGGML_CPU_ALL_VARIANTS=ON)
        ;;
esac

work=$(mktemp -d)
# On Windows, use the C:/... form throughout: Git Bash and the native tools
# (git, cmake) both read it, and no path conversion is involved.
if [ "$plat" = windows ]; then work=$(cygpath -m "$work"); fi
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

src=${SD_SRC:-}
if [ -z "$src" ]; then
    src="$work/src"
    echo "cloning stable-diffusion.cpp $tag ..."
    git -c core.longpaths=true clone --quiet --depth 1 --branch "$tag" --recurse-submodules --shallow-submodules \
        https://github.com/leejet/stable-diffusion.cpp.git "$src"
fi

built=$(git -C "$src" rev-parse --short=7 HEAD)
case "$tag" in
    *"-$built") ;;
    *) echo "checkout is $built but the tag is $tag: refusing to build a different version" >&2; exit 1 ;;
esac

# Git Bash rewrites arguments that look like POSIX paths (/bigobj included)
# before a native program sees them; cmake gets every argument as written.
# The variable is ignored outside Git Bash.
native() { if [ "$plat" = windows ]; then cygpath -m "$1"; else printf '%s' "$1"; fi; }

echo "configuring ($plat, $backend) ..."
MSYS2_ARG_CONV_EXCL='*' cmake -S "$(native "$src")" -B "$(native "$work/build")" \
    "${common[@]}" "${plat_flags[@]}" "${backend_flags[@]}"
echo "building ..."
MSYS2_ARG_CONV_EXCL='*' cmake --build "$(native "$work/build")" --config Release --parallel "$jobs"

bin="$work/build/bin"
rm -rf "$out"
mkdir -p "$out"
case "$plat" in
    linux) main=libstable-diffusion.so; pattern='lib*.so*' ;;
    darwin) main=libstable-diffusion.dylib; pattern='lib*.dylib' ;;
    windows) main=stable-diffusion.dll; pattern='*.dll' ;;
esac
[ -f "$bin/$main" ] || { echo "no $main in $bin" >&2; ls "$bin" >&2; exit 1; }
# cp -L: the build leaves versioned names as symlinks, and an embedded copy
# cannot carry a symlink.
for f in "$bin"/$pattern; do
    cp -L "$f" "$out/"
done
printf '%s\n' "$tag" > "$out/VERSION"

case "$plat" in
linux)
    # Highest glibc, and for information the highest libstdc++, any library needs.
    worst=""
    worstxx=""
    for f in "$out"/lib*.so*; do
        g=$(objdump -T "$f" 2>/dev/null | grep -o 'GLIBC_[0-9][0-9.]*' | sed 's/GLIBC_//' | sort -V | tail -1 || true)
        x=$(objdump -T "$f" 2>/dev/null | grep -o 'GLIBCXX_[0-9][0-9.]*' | sed 's/GLIBCXX_//' | sort -V | tail -1 || true)
        if [ -n "$g" ] && [ "$(printf '%s\n%s\n' "${worst:-0}" "$g" | sort -V | tail -1)" = "$g" ]; then worst=$g; fi
        if [ -n "$x" ] && [ "$(printf '%s\n%s\n' "${worstxx:-0}" "$x" | sort -V | tail -1)" = "$x" ]; then worstxx=$x; fi
    done
    echo "highest glibc needed: ${worst:-none}   highest libstdc++ needed: GLIBCXX_${worstxx:-none}"
    if [ -n "$worst" ] && [ "$(printf '%s\n%s\n' "$ceiling" "$worst" | sort -V | tail -1)" != "$ceiling" ]; then
        echo "FAIL: the libraries need glibc $worst, above the ceiling $ceiling" >&2
        exit 1
    fi
    ;;
darwin)
    # Every library must load on the app's oldest macOS and find its
    # dependencies beside itself or in the OS, never in a build or Homebrew path.
    fail=0
    for f in "$out"/*.dylib; do
        minos=$(otool -l "$f" | awk '/LC_BUILD_VERSION/{b=1} b&&/minos/{print $2; exit}')
        if [ -z "$minos" ] || [ "$(printf '%s\n%s\n' "$macos_min" "$minos" | sort -V | tail -1)" != "$macos_min" ]; then
            echo "FAIL: $(basename "$f") needs macOS ${minos:-unknown}, above $macos_min" >&2
            fail=1
        fi
        # otool -L lists the library's own install name first, then its
        # dependencies; all must be relative or the OS's.
        while read -r dep _; do
            case "$dep" in
                @rpath/* | @loader_path/* | /usr/lib/* | /System/Library/*) ;;
                *) echo "FAIL: $(basename "$f") depends on $dep" >&2; fail=1 ;;
            esac
        done < <(otool -L "$f" | tail -n +2)
    done
    [ "$fail" = 0 ] || exit 1
    echo "every library targets macOS $macos_min or older and links only @rpath, @loader_path and the OS"
    ;;
windows)
    # MSVC's runtime is not part of Windows. Stage the redistributable DLLs
    # the libraries import (Microsoft permits app-local deployment), then
    # require every import to be staged or a DLL Windows itself provides.
    redist="$(cygpath -u "$VCToolsRedistDir")/x64"
    imports() { dumpbin -nologo -dependents "$(cygpath -m "$1")" | tr -d '\r' | awk '/^ +[^ ].*\.dll$/{print $1}'; }
    # Two passes: a runtime DLL staged in the first can import another.
    for _pass in 1 2; do
        for f in "$out"/*.dll; do
            for dep in $(imports "$f"); do
                low=$(printf '%s' "$dep" | tr '[:upper:]' '[:lower:]')
                case "$low" in
                    vcruntime* | msvcp* | vcomp* | concrt*)
                        [ -f "$out/$dep" ] && continue
                        found=$(find "$redist" -iname "$dep" -path '*Microsoft.VC*' ! -path '*debug*' | head -1)
                        [ -n "$found" ] || { echo "FAIL: $dep (imported by $(basename "$f")) not in $redist" >&2; exit 1; }
                        cp "$found" "$out/"
                        ;;
                esac
            done
        done
    done
    sys=$(cygpath -u "${SYSTEMROOT:-C:\\Windows}")/System32
    fail=0
    for f in "$out"/*.dll; do
        for dep in $(imports "$f"); do
            low=$(printf '%s' "$dep" | tr '[:upper:]' '[:lower:]')
            if [ -n "$(find "$out" -maxdepth 1 -iname "$dep")" ]; then continue; fi
            case "$low" in
                # API sets resolve inside the loader; vulkan-1 is the GPU
                # driver's loader, present wherever Vulkan can run and absent
                # elsewhere (ggml then skips the Vulkan backend).
                api-ms-win-* | ext-ms-* | vulkan-1.dll) continue ;;
                vcruntime* | msvcp* | vcomp* | concrt*) ;;
                *) [ -f "$sys/$dep" ] && continue ;;
            esac
            echo "FAIL: $(basename "$f") imports $dep, which is neither staged nor part of Windows" >&2
            fail=1
        done
    done
    [ "$fail" = 0 ] || exit 1
    echo "every import is staged or part of Windows"
    ;;
esac

if command -v sha256sum >/dev/null; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
# shellcheck disable=SC2086 # $pattern is a glob to expand
(cd "$out" && sum $pattern VERSION > SHA256SUMS)
echo "built $(find "$out" -name "$pattern" | wc -l | tr -d ' ') libraries ($(du -sh "$out" | cut -f1)) in $out"

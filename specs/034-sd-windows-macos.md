# Spec 034: Stable Diffusion on Windows and macOS

**Issue**: #69

## Status: COMPLETE

- **Priority**: Medium
- **Estimated Complexity**: Medium
- **Branch**: `feat/sd-windows-macos`
- **Builds on**: spec 031 (plugin, `sdlib` embed and extract, `build-sd-lib.sh`,
  the `build-sd-lib` CI job)

## Executive Summary

The Windows installer and zip and the macOS app now carry a stable-diffusion.cpp
library built in CI: Vulkan plus the CPU variants on Windows, and Metal on Apple
Silicon (macOS 13 and newer). `build-sd-lib.sh` builds on all three platforms
and fails on what would break loading: glibc on Linux, minimum OS and
non-relative dependencies on macOS, and imports outside Windows or the staged
MSVC runtime on Windows. `backend` gains `metal`. Review first: the Windows and
macOS branches of `scripts/build-sd-lib.sh` and the `build-sd-lib` matrix in
`build.yml`. Proven by real generations on both Windows machines and the Mac.

## Context

Spec 031 shipped the `stable_diffusion` plugin with a stable-diffusion.cpp
library built in CI and embedded only in the Linux artifacts. The Windows zip
and installer and the macOS app embed nothing, so on those platforms the plugin
fails with `ErrNoLibrary`. Spec 031 R9 left Windows and macOS libraries "to
follow the same shape in a later spec"; this is that spec.

The Go side already does most of the work. malina's loader picks `<name>.dll`
on Windows and `lib<name>.dylib` on macOS. On Windows it loads with
`LoadLibraryEx(..., LOAD_WITH_ALTERED_SEARCH_PATH)`, so dependent DLLs resolve
from the library's own directory. `sdlib.Extract` does not depend on the
platform. Most of the work is building the libraries, embedding them in the
Windows and macOS jobs, and proving the result on real machines.

Decided at review (2026-12-14):

- **Build in CI**, the same as Linux, rather than use upstream's prebuilt zips.
  This keeps the macOS deployment target at the app's floor and keeps the
  version string the libraries report.
- **Backends**: Windows ships Vulkan plus the CPU variants. macOS ships Metal
  on Apple Silicon (arm64) only. No CUDA and no Intel-Mac library.

## Requirements

- **R1 — Build script.** `scripts/build-sd-lib.sh` builds on Linux (unchanged),
  macOS and Windows (Git Bash on the runner, MSVC through cmake's Visual Studio
  generator), at the same pinned tag with the same tag check.
  - macOS: `-DSD_METAL=ON`, `-DCMAKE_OSX_ARCHITECTURES=arm64`,
    `-DCMAKE_OSX_DEPLOYMENT_TARGET=13.0`, rpath `@loader_path`. The
    script fails if a dylib's `minos` (from `otool -l` / `vtool`) exceeds 13.0,
    and it refuses an `install_name` or dependency outside `@rpath`,
    `@loader_path` or `/usr/lib` and `/System`.
  - Windows: `-DSD_VULKAN=ON` (Vulkan SDK on the runner), the same
    `GGML_BACKEND_DL` and `GGML_CPU_ALL_VARIANTS` flags. The script stages
    every `*.dll` and fails if any of them imports a DLL that is neither in the
    staged set nor a system DLL (`dumpbin /dependents` or `objdump -p`). This
    catches a missing MSVC runtime.
  - Every platform writes `VERSION` and `SHA256SUMS` (`shasum -a 256` where
    `sha256sum` is missing). The glibc ceiling stays Linux-only.
- **R2 — MSVC runtime.** On Windows the libraries carry no dependency on an
  installed Visual C++ Redistributable. They are built with the static runtime
  (`CMAKE_MSVC_RUNTIME_LIBRARY=MultiThreaded`) or the runtime DLLs are staged
  alongside them. R1's import check decides which one works.
- **R3 — CI jobs.** `build-sd-lib` becomes a matrix over `linux-amd64-vulkan`,
  `windows-amd64-vulkan` and `darwin-arm64-metal`, each cached on the pinned
  version and the script hash and uploaded as `sd-lib-<os>-<arch>-<backend>`.
  `build-windows` and `build-macos` depend on it, stage it with
  `make sd-lib SD_LIB_SRC=...` (or the equivalent copy into
  `internal/sdlib/embedded`), and build the CLI and GUI with the `sdembed` tag.
  The Windows installer and zip and the macOS bundle carry the embedding
  binaries.
- **R4 — Self-test gate.** The Windows and macOS self-test steps assert the
  `[OK]   stable diffusion: <PinnedVersion>` line, as the Debian job does, so a
  packaged binary that cannot extract and load its library fails the build.
- **R5 — Backend option.** `backend` gains `metal`. On macOS, `auto` and
  `metal` use the Metal device. `vulkan` there, and `metal` elsewhere, fail
  with a message naming the backends this platform has. The schema key order is
  unchanged. Only the enum grows, so a v2.9.5 or 4.x block still loads.
  `device` keeps selecting a Vulkan index on Windows and Linux. It does nothing
  on macOS, and the schema description says so.
- **R6 — macOS code signing.** The extracted dylibs keep the ad-hoc signature
  the linker gave them, and they load from `~/Library/Caches/clockwork-orange/sd/`
  inside the ad-hoc-signed bundle (no hardened runtime). If they do not, the
  libraries are signed in the build script and the finding is recorded here.
  The bundle's own seal and the `codesign --verify --strict` gate from #24 stay
  green.
- **R7 — Platforms without a library.** An Intel Mac (`darwin/amd64`) build
  embeds nothing and keeps today's `ErrNoLibrary` behaviour. The error text
  says Stable Diffusion needs Apple Silicon on macOS. The macOS release is
  arm64 today; this requirement only fixes the message.
- **R8 — Docs.** README platform table and the plugin's section: Windows
  (Vulkan), macOS (Apple Silicon, Metal), the extra download size, and the
  model directory per OS (already in `internal/models`). Changelog line under
  `### Unreleased`.

## Acceptance Criteria

- [x] `build-sd-lib.sh` produces a library set on each of the three runners at
      the pinned tag, with `VERSION` and `SHA256SUMS`. The macOS set needs no
      newer OS than 13.0, the Windows set imports only staged or system DLLs,
      and each check fails the job when violated (CI run linked) (R1, R2).
      Run 49394496096.
- [x] `build-windows` and `build-macos` consume the matrix artifacts and their
      `--self-test` step asserts `[OK]   stable diffusion: master-1088-32d516c`
      (CI run linked) (R3, R4). Run 49394496096.
- [x] `backend` accepts `metal`. `auto` resolves to Metal on darwin. An
      unsupported backend for the platform fails with the per-platform message.
      A v2.9.5 block still loads and saves unchanged (unit tests) (R5).
      `TestResolveBackend`, `TestSchemaBackendOffersMetal`,
      `TestRunRejectsAnotherPlatformsBackend`; the v2.9.5 fixture test is
      unchanged and passes.
- [x] `go vet` and the build pass for `GOOS=windows` and `GOOS=darwin` with
      and without `sdembed` (CI and local cross-build) (R3)
- [x] On both Windows machines, the packaged build runs
      `clockwork-orange plugin run stable_diffusion --force` after
      `models pull sd-1.5` and writes an `sd_*.png`. The log names the Vulkan
      device, and on the machine without a usable GPU the CPU backend (R1–R3).
      Run with the CI zip's `clockwork-orange.exe`, the same file the installer
      packs, from a temp folder, so the installed release was not replaced.
      Both machines have a Vulkan device; the CPU backend was run by setting
      `backend=cpu` on the iGPU machine.
- [x] On the Mac, the app bundle from the release zip, after
      `xattr -dr com.apple.quarantine`, runs the same through the bundled CLI
      and from the GUI's Plugins section, on Metal. `codesign --verify --strict`
      still passes on the bundle (R5, R6)
      The CLI path and `codesign` were run on 2026-12-14. The GUI was started
      from the zip's bundle, and a Run from Plugins > stable_diffusion with the
      user's own configuration wrote a PNG (confirmed by the user the same
      day).
- [x] README and changelog updated (R8)
- [x] `make test`, `make lint` pass, `govulncheck ./...` clean or findings
      listed here

The live generations on real Windows and macOS machines are the
integration-boundary coverage. A CI self-test proves load, not generation.

## Risks & Assumptions

- **Windows build toolchain.** stable-diffusion.cpp's Windows Vulkan build needs
  the Vulkan SDK (glslc) on `windows-latest`. Upstream's own release workflow
  installs it, so the step can be copied from there. The first build may take
  as long as Linux's 13.5 min. It is cached on the pin.
- **Embedded size.** Windows Vulkan plus the CPU variants is about 30 MB
  compressed in upstream's zip, and the macOS Metal set about 38 MB. Each
  binary that embeds it (CLI and GUI) grows by that amount. The installer and
  zip carry both binaries.
- **macOS loading.** Assumes dlopen of an ad-hoc-signed dylib written by the
  app itself (no quarantine xattr, since the app does not set
  `LSFileQuarantineEnabled`) works under an ad-hoc bundle with no hardened
  runtime. R6 covers the fallback.
- **Metal shader source.** ggml's Metal backend either embeds its shader
  library (`GGML_METAL_EMBED_LIBRARY`, the default upstream) or loads
  `default.metallib` beside the dylib. The build must use the embedded form,
  or the metallib has to ship in the embed set.
- **Windows Defender / SmartScreen.** Unsigned DLLs extracted into
  `%LOCALAPPDATA%` may be scanned or slow to load the first time. This is
  recorded, not worked around.
- **Version lockstep.** Unchanged from spec 031: all three artifacts are built
  from the one `SD_VERSION`, and `Extract` refuses a mismatch.
- **Rollback.** Additive. Dropping the `sdembed` tag from the Windows and macOS
  jobs restores today's artifacts, and the plugin falls back to `ErrNoLibrary`.

## E2E Test Plan

Environments: both Windows machines (one with a discrete GPU, the KVM guest
likely without a usable Vulkan device) and the Mac (Apple Silicon, macOS 27),
using the CI artifacts from the branch's workflow run.

1. Windows, each machine: install with the CLI installer
   (`-cli -scope user -yes`), run `clockwork-orange --self-test` (stable
   diffusion line OK), `models pull sd-1.5`, then
   `plugin run stable_diffusion --force`. Record the backend and device lines,
   the time and the output PNG. On the KVM guest, also `backend=cpu`.
2. Mac: swap in the app bundle from the branch's zip, clear quarantine, run the
   bundled CLI's `--self-test`, `models pull sd-1.5` and
   `plugin run stable_diffusion --force`, then Run from the GUI's Plugins
   section. Record the Metal line, the time and the PNG.
3. Re-run `codesign --verify --strict` on the installed bundle.

**Results (2026-12-14, CI run 49394496096 artifacts)**

| Machine | Backend | Steps (768x512) | Sampling | Note |
|---|---|---|---|---|
| Windows, RTX 3060 Ti | auto → Vulkan0 | 20 | 38.0 s | first run, 59 s end to end |
| Windows KVM guest, Intel UHD 770 (passed through) | auto → Vulkan0 | 20 | 239.4 s | first run |
| same | cpu (ggml-cpu-alderlake) | 5 | 53.6 s | 10.7 s/step; the iGPU is no faster than the CPU |
| Mac, M1 Max, app bundle from the zip | auto → Metal (MTL0) | 20 | 125.8 s | first run after a fresh extraction |

Every run wrote a 2560x1440 `sd_*.png` of the prompt. Each self-test printed
`[OK]   stable diffusion: master-1088-32d516c`. The library extracted to
`%LOCALAPPDATA%\clockwork-orange\sd\<hash>\` on Windows, with Vulkan
and the best CPU variant (`haswell`, `alderlake`) loaded from there.
`codesign --verify --strict` passed on the bundle before and after the run.
The runs used a temp `USERPROFILE` / `HOME` and config, so the installed
release, its configuration and its history were not touched. Models went to
the real default model folder, where they stay for later use.

### Prod visibility

Not applicable: desktop software with no server side.

## Alternatives Considered

- Considered upstream's prebuilt Windows and macOS zips, verified against
  malina's embedded manifest. Rejected because the macOS zip is built on macOS
  26, so its minimum OS is likely above the app's 13, and upstream builds report
  no version.
- Considered a Windows CUDA library. Rejected because of its size (about
  370 MB, plus 560 MB of cudart) and because Vulkan already covers NVIDIA.

## Findings

**macOS, built and run on the Mac (M1 Max, macOS 27.2) on 2026-12-14**

- `build-sd-lib.sh … metal` on the Mac produced 26 dylibs (61 MB, version
  symlinks dereferenced as on Linux): ggml with the Metal, BLAS (Accelerate)
  and CPU backends linked in, and the Metal shaders embedded
  (`ggml_metal_library_init: using embedded metal library`). Every library
  passed the minos ≤ 13.0 and `@rpath` / `@loader_path` / OS-only dependency
  checks. The libraries are already signed ad hoc by the linker.
- ggml cannot build every CPU variant on Apple (`GGML_CPU_ALL_VARIANTS` needs
  `GGML_BACKEND_DL`, which ggml rejects on Apple), so macOS links its backends
  into ggml. `sd.Init`'s `ggml_backend_load_all_from_path` finds nothing extra
  to load there and does no harm.
- A `darwin/arm64` CLI cross-built here with `CGO_ENABLED=0 -tags sdembed`
  (67 MB) and copied to the Mac's `/tmp` extracted the library into
  `~/Library/Caches/clockwork-orange/sd/<hash>/`, loaded it, and
  `--self-test` printed `[OK]   stable diffusion: master-1088-32d516c`. No
  extra signing was needed (R6, for a binary outside a bundle; the bundle is
  checked in the E2E plan).
- `plugin run stable_diffusion --force` with `sd-1.5` wrote a 2560x1440 PNG of
  the prompt, on Metal (`auto-fit: --backend "metal"`, `Initializing backend:
  MTL0`, Apple M1 Max). Sampling at 768x512: 142.6 s for 20 steps on the first
  run (a cold start, as spec 030 saw on Vulkan); 9.6 s for 5 steps warm
  (1.9 s per step) against 71.7 s on `backend=cpu` (14 s per step).

**Supply chain**

- The Windows job runs the Vulkan SDK installer only when its SHA-256 matches
  the one LunarG publishes for 1.4.328.1 (checked locally against
  `sdk.lunarg.com/sdk/sha/…`), because its `glslc` compiles the shaders that
  ship in `ggml-vulkan.dll`. Ninja comes from Visual Studio, not a package
  manager.

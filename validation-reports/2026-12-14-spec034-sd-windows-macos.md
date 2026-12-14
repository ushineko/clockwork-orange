## Validation Report: Spec 034, Stable Diffusion on Windows and macOS

**Date**: 2026-12-14
**Spec**: `specs/034-sd-windows-macos.md` (#69)
**Status**: PASSED for this commit; spec INCOMPLETE (CI and Windows runs pending)

### Summary

`build-sd-lib.sh` builds the stable-diffusion.cpp libraries on Linux
(unchanged flags), macOS (Metal, arm64, minimum macOS 13) and Windows (MSVC,
Vulkan, with the MSVC runtime staged). `build-sd-lib` becomes a three-way
matrix, and the Windows and macOS jobs embed their set and assert the stable
diffusion self-test line. `backend` gains `metal`, resolved per platform before
a model loads. The Intel-Mac error names Apple Silicon.

### Phase 3: Tests

- `make test` (`go test -race -tags parity ./...`): all packages pass.
- New tests: `TestResolveBackend`, `TestResolveBackendNamesThePlatformGPU`,
  `TestSchemaBackendOffersMetal`, `TestRunRejectsAnotherPlatformsBackend`,
  `TestNoLibraryMessage`. They encode behaviour (which backends each platform
  accepts, failing before a model loads, the user-facing message), not
  internals.
- `go vet` for `windows/amd64` and `darwin/arm64`, with and without `sdembed`
  (all packages but the CGO GUI): clean.
- Integration boundary, macOS: the script built the libraries on the Mac, and a
  cross-built `sdembed` CLI extracted, loaded and generated on Metal there
  (spec Findings). Windows is proven by CI and the E2E plan, not yet run.

### Phase 4: Code Quality

- `make lint`: 0 issues. `shellcheck scripts/build-sd-lib.sh`: clean.
- The Windows job stages the libraries inline because that runner has no
  `make`. This is a three-line copy of `make sd-lib`, kept rather than
  installing make.

### Phase 5: Security Review

- `govulncheck ./...`: 0 vulnerabilities reached. Two in required modules are
  not called (unchanged from main).
- `go mod verify`: all modules verified. No new Go dependencies.
- No secrets in the diff.
- CI supply chain: the Vulkan SDK installer is checked against LunarG's
  published SHA-256 before it runs. The stable-diffusion.cpp source is cloned
  at the pinned tag, and the script refuses a different commit.
- Windows DLL loading: dependencies resolve from the extraction directory
  first (`LOAD_WITH_ALTERED_SEARCH_PATH`), which is inside the user's own
  `%LOCALAPPDATA%`. Something that can write there already runs as the user.
  The existing extraction trusts a directory already named by its content hash
  (spec 031 behaviour, unchanged).

### Phase 5.5: Release Safety

- Additive. Reverting the commit, or dropping `sdembed` from the Windows and
  macOS jobs, restores the previous artifacts. No on-disk format change; the
  `backend` enum only grows.

### Overall

**PASSED** for this commit. Pending before the spec is complete: the CI
matrix run (Windows library and the R1/R2 import check), the two Windows
machines, and the packaged macOS bundle.

### Follow-up: Windows path handling (CI run 49389826388)

The first CI run built the Linux and macOS libraries and failed on Windows
before configuring. `MSYS2_ARG_CONV_EXCL` was exported for the whole script,
so Git's native `git.exe` received an unconverted `/tmp/...` path and cloned
outside the directory cmake then read. The work directory is now in `C:/...`
form from the start, and the variable applies only to the cmake calls.
`shellcheck` clean; no Go change.

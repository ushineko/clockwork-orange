# Spec 033: The window builds on the Fyne fork at a newer base

**Issue**: #65

## Status: COMPLETE

- **Priority**: Medium
- **Estimated Complexity**: Low
- **Branch**: `chore/fyne-fork-2-9`

## Executive Summary

The window builds against `github.com/ushineko/fyne` at
`v2.9.0-ushineko.7`, on Fyne `develop` at a01a7aa, and against fynedesygn
0.1.129. The window's own memory at 120 s falls from about 166 MB to about
115 MB on the Linux desk. Reviewers should look at the `replace` and its
comment in `go.mod` first.

## Context

The window was built on upstream Fyne `develop` at b655332 with no fork.
hayami's spec 119 measured where Fyne's memory goes and moved to the fork,
whose fixes are not in upstream `develop` as of this spec: fonts kept after a
theme change, a removed widget and its renderer held for a minute, five fonts
parsed for each text style, canvas caches that never give back map space, and
a picture resampled to its own size. hayami's panel fell from about 180 MB to
about 104 MB.

`.6` and `.7` add two fixes over the `.5` hayami took: an RGBA image with
fewer pixels than its size is not uploaded, and on Wayland a window told to
redraw does not wait for a frame from before the refresh.

`go mod tidy` also corrects `go.mod` on `main`, which listed
`github.com/ardanlabs/malina` as indirect though `internal/sd` imports it,
and carried requirements the module graph no longer needs.

## Requirements

- R1. `fyne.io/fyne/v2` is required at a01a7aa and replaced by the fork at
  `v2.9.0-ushineko.7`; fynedesygn is at 0.1.129.
- R2. `go.mod` says what the fork carries and when the `replace` goes.
- R3. The daemon still builds with `CGO_ENABLED=0`, for Linux, Windows and
  macOS.
- R4. The window uses less memory than `main`'s at rest.

## Acceptance Criteria

- [x] R1: `go mod verify` passes; `go version -m bin/clockwork-orange-gui`
  names the fork at `v2.9.0-ushineko.7` and fynedesygn at v0.1.129.
- [x] R2: the comment above the `replace` in `go.mod`.
- [x] R3: `CGO_ENABLED=0 go build ./cmd/clockwork-orange` with `GOOS` linux,
  windows and darwin.
- [x] R4: E2E step 1 on the Linux desk.
- [x] `make test`, `make lint` and `govulncheck ./...` pass.
- [x] The released build runs on both Plasma desks, the Mac and both
  Windows machines (E2E step 2).

## Risks & Assumptions

- The base is an untagged `develop` commit, 143 commits past b655332, with
  changes to the painter and canvas caches not reviewed here. hayami has run
  `.5` on the same base since 2026-12-01.
- A removed widget's renderer is destroyed at the next canvas sweep, at most
  10 s after it left the window. A widget put back gets a new renderer.
- Fallback fonts load the first time a rune needs one, during a paint.
- govulncheck reads the fork by its replaced path; the two `golang.org/x/net`
  advisories it reports are in required modules and not reached.
- Rollback: revert the commit; the window returns to upstream b655332 and
  fynedesygn 0.1.114.

## E2E Test Plan

1. Build `cmd/clockwork-orange-gui` at this branch and at `main`, run each
   from a throwaway `HOME` and lock directory on the Plasma Wayland desk for
   two minutes, and read `Pss_Anon` at 60 s and 120 s, twice. (R4)
2. After the release, install it with the installer on both Plasma desks,
   the Mac and both Windows machines; open the window and check
   `--version` and that the Wallpaper card and sections draw. (release)

### Results

1. 2026-12-12, the Plasma 6 Wayland desk:

   | Build | 60 s | 120 s |
   |-------|------|-------|
   | main  | 158.6 / 158.5 MB | 167.0 / 164.9 MB |
   | this  | 113.9 / 112.8 MB | 116.0 / 114.1 MB |

   About 50 MB (30%) lower at 120 s, and growth from 60 s to 120 s falls from
   6–8 MB to 1–2 MB.
2. 2026-12-12, v4.8.2 (9c47a9a) on every machine; `--version` reads
   v4.8.2 on each, and each service or window is running after the
   upgrade:
   - the Plasma desk: the release's CLI installer. The first try stopped on
     the `~/.local/bin` links (#67); ran the installed 4.8.0's
     `uninstall -cli -upgrade`, then the installer. Service active.
   - the second Plasma desk: the release's `clockwork-orange-git` package
     with `pacman -U`. Service active.
   - the Mac: the release zip's app bundle in place of 4.7.2's, quarantine
     cleared, window relaunched.
   - both Windows machines: the release's CLI installer upgraded 4.7.0 and
     4.7.1 through their own uninstallers; the window relaunched where it
     had been running.

### Prod visibility

Desktop application: no production service.

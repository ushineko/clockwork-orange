# Spec 035: Stable Diffusion in a worker process

**Issue**: #71

## Status: COMPLETE

- **Priority**: High
- **Estimated Complexity**: Medium
- **Branch**: `fix/sd-worker-process`
- **Builds on**: spec 031 (plugin, `sdgen`), spec 034 (Windows and macOS libraries)

## Executive Summary

Stable Diffusion generation moves out of the daemon and the GUI into a child
process: the running binary started again with `--sd-worker`, speaking
newline-delimited JSON over its stdin and stdout. The child loads the library
and model, generates, and exits when the run ends, so the driver and model
memory that stayed in the parent after every run (issue #71) goes with it.
Review first: `internal/sdworker/sdworker.go` (protocol, `Close` and the
dead-worker paths) and the one-line `MaybeRun` hook in both mains.

## Context

The `stable_diffusion` plugin calls `sdgen.Open` in the process that runs the
plugin: the daemon under systemd, or the GUI when it runs a plugin or acts as
the tray service. `session.Close` frees the model context, but `sdgen` loads
the native library once per process and never unloads it. The Vulkan backend's
driver state stays mapped with it: device memory mappings, driver heap and
VRAM.

Measured with v4.9.0 and SDXL on two Plasma desks (issue #71):

- Daily runs: about 1.1 GB held after the one run (400 MB resident, 722 MB
  swapped), 171 MB of it mapped from `/dev/nvidiactl`. Peak 7.9 GB.
- Hourly runs: 3.4 GB after ten runs, about 100 MB more after each run (one
  run sampled). 1.05 GB mapped from `/dev/nvidiactl`, 507 MiB of VRAM held
  between runs. Peak 16.8 GB resident during the run.

The leak is in the native library or the driver, not in Go code. The fix is to
keep them out of the long-running process: a run starts a worker process,
generates there, and the worker exits when the run ends.

Decided at review (2026-12-16):

- The worker is the running binary itself, started with a hidden first
  argument. No separate executable to ship, find or keep in step.
- No in-process fallback. A worker that cannot start fails the run with the
  reason.
- Release as a patch (v4.9.1).

## Requirements

- **R1 Worker process.** A new package `internal/sdworker` provides
  `Open(sdgen.Options) (sdgen.Session, error)`, an `sdgen.Opener`. It starts
  the current executable with `--sd-worker` as the only argument: on Linux
  through `/proc/self/exe`, so a binary replaced by an upgrade while the
  daemon runs still starts the same build; elsewhere through `os.Executable()`.
  The plugin's default opener becomes `sdworker.Open`; `Deps.SDOpen` still
  overrides it.
- **R2 Entry point.** Both `cmd/clockwork-orange` and `cmd/clockwork-orange-gui`
  call `sdworker.MaybeRun()` first in `main`. When `os.Args[1]` is
  `--sd-worker` it serves the protocol with `sdgen.Open` and exits; otherwise
  it returns and nothing else changes. The argument never reaches cobra or the
  GUI's flag parsing, so it adds no CLI surface and no parity entry.
- **R3 Protocol.** Newline-delimited JSON. Parent to worker on stdin: one
  `open` message (protocol version and the serialisable `sdgen.Options`
  fields), then `generate` messages (an `sdgen.Request`). Worker to parent on
  stdout: `opened` or `error` after `open`; `log` and `step` messages at any
  time; `image` (width, height, NRGBA pixels) or `error` after each
  `generate`. Each protocol line carries a fixed prefix; a stdout line without
  it (text the native library printed itself) is passed to `OnLog` as a debug
  line instead of breaking the stream. The worker's stderr lines reach
  `OnLog` as debug lines too (not the parent's stderr, which the Windows GUI
  does not have).
- **R4 Version check.** `open` carries a protocol version. A worker that
  receives a different one replies with an `error` naming both versions, so a
  mismatched build is reported instead of misread.
- **R5 Lifetime.** `Close` closes the worker's stdin; the worker frees the
  context and exits. `Close` waits for the exit, and kills the worker if it has
  not exited after 10 seconds. A worker that dies mid-run turns the pending
  `Open` or `Generate` into an error that includes its exit status; nothing
  waits forever on a dead worker.
- **R6 Unchanged behaviour.** Images, file names, history, retention, progress
  and log lines are the same as before. `OnLog` and `OnStep` are called in the
  parent as they were in process. `Device` now applies on every run, since each
  worker is a fresh process (the in-process "first Open decides" limit goes
  away). `--self-test`'s library probe stays in process: it is a one-shot
  command and loads no model.
- **R7 CGO.** `internal/sdworker` builds with `CGO_ENABLED=0`, as the daemon
  must (malina loads the library through purego).

## Acceptance Criteria

- [x] `sdworker.Open` starts the executable with `--sd-worker`, using
      `/proc/self/exe` on Linux and `os.Executable()` elsewhere (R1)
- [x] The plugin uses `sdworker.Open` when `Deps.SDOpen` is nil (R1)
- [x] Both mains call `sdworker.MaybeRun()` before any other work;
      `--sd-worker` is not a cobra command and `tests/parity` is unchanged (R2)
- [x] Unit test over in-memory pipes with a fake session: an image comes back
      pixel-exact; log and step callbacks fire in the parent; open and generate
      errors arrive as errors (R3)
- [x] Unit test: a stdout line without the protocol prefix reaches `OnLog` and
      the stream continues (R3)
- [x] Unit test: a version mismatch is reported with both versions (R4)
- [x] Process test: the test binary re-executed as a worker with a fake session
      generates an image; a worker that exits mid-run gives `Generate` an error
      rather than a hang; `Close` reaps the worker (R5)
- [x] `CLOCKWORK_LIVE_SD=1` test generates a real image through a worker
      process with the real library and a real checkpoint (R3, integration
      boundary)
- [x] `CGO_ENABLED=0 go build ./cmd/clockwork-orange` succeeds (R7)
- [x] `make test` and `make lint` pass
- [x] E2E: on the hourly desk, the daemon's anonymous plus swapped memory
      after a real Stable Diffusion run is within 50 MB of its value before
      the run, across two runs, and the daemon maps no `/dev/nvidiactl`
      (issue #71). Reworded at review on 2026-12-16 from "resident plus
      swapped": the first run's resident memory also rose by 114 MB of clean
      file pages of the binary, which the kernel can reclaim and which do not
      grow from run to run (Results, step 1)
- [x] README changelog line under `### Unreleased`

## Risks & Assumptions

- **Rollback**: reinstall v4.9.0. No config or on-disk format changes.
- **Startup cost**: the worker loads the library and model each run, as the
  in-process path already did for the model. The library load adds well under
  a second.
- **macOS and Windows GUI binaries as workers**: the GUI binary's package
  init must not open a window or need a display before `main`. Fyne and GLFW
  do their work in `gui.Run`; verified on the Mac and a Windows machine by the
  E2E run, not assumed.
- **Windows console**: the GUI binary is a GUI-subsystem executable, so its
  worker opens no console window. The CLI daemon's worker inherits the
  daemon's console.
- **Pipe size**: an image is sent as base64 NRGBA on one line (about 2 MB for
  768x512); the reader uses `bufio.Reader.ReadBytes`, which has no line limit.
- **Cancellation**: unchanged. The plugin checks the context between images;
  a cancel mid-image still waits for that image. Out of scope.

## E2E Test Plan

Hosts are named by role here, never by hostname.

1. **Hourly Plasma desk (Linux, AUR package)**: install v4.9.1, restart the
   service, and let the daemon's own hourly runs happen (`plugin run` would
   generate in the CLI process, not the daemon). Sample the daemon's `VmRSS`
   and `VmSwap` before and after two runs; check `/proc/<pid>/maps` for
   `nvidiactl`; check `ps` shows a `--sd-worker` child only during the run.
   Expected: within 50 MB, no `nvidiactl`. Covers the E2E criterion.
2. **Daily Plasma desk (Linux, installer)**: install, restart, run
   `clockwork-orange plugin run stable_diffusion --force` once to prove the CLI
   path generates through a worker; the daemon's next daily run is covered by
   step 1's measurements.
3. **The Mac**: install the app, run the plugin from the GUI, confirm images
   are saved and no window appears for the worker.
4. **Both Windows machines**: install, run the plugin once from the CLI (and
   the GUI where a user is signed in), confirm images are saved and no console
   window appears.

### Prod visibility

A desktop app: the service journal (`journalctl --user -u clockwork-orange`)
shows the same `[StableDiffusion]` lines as before, and `ps` shows a
`clockwork-orange --sd-worker` child only while a run is generating.

### Results (2026-12-16, v4.9.1)

1. **Hourly Plasma desk**: AUR package installed, service restarted at
   10:47. Daemon memory sampled once a minute through the daemon's own runs at
   11:47 and 12:50 (5 SDXL images each, all saved).

   | | Daemon resident | Swap | `nvidiactl` maps | Worker |
   |---|---|---|---|---|
   | v4.9.0 before the upgrade (after about 20 runs) | 3.77 GB | 112 MB | yes, 1.05 GB | none |
   | v4.9.1 after the restart | 22 MB | 0 | 0 | none |
   | During the 11:47 run | 207–270 MB | 0 | 0 | 4.3–5.0 GB |
   | After the 11:47 run | 136 MB | 0 | 0 | gone |
   | During the 12:50 run | 270 MB | 0 | 0 | 4.6–4.8 GB |
   | After the 12:50 run | 129 MB | 0 | 0 | gone |

   The second run changed the daemon's footprint by −7 MB. The first run's
   +114 MB is file-backed, not anonymous memory: 107 MB of it is pages of
   `/usr/bin/clockwork-orange`, the 111 MB binary with the library embedded,
   which `sdlib.Resolve` reads on each run. The daemon's anonymous memory is
   14 MB. Clean file pages are shared with the page cache and the kernel can
   reclaim them; they do not grow from run to run.
2. **Daily Plasma desk**: installer, service restarted, daemon at 23 MB. The
   CLI path generated through a worker before the release (validation report).
3. **The Mac**: app swapped and relaunched. `plugin run stable_diffusion`
   (sd-1.5, Metal) generated in a `--sd-worker` child and saved the image.
   `clockwork-orange-gui --sd-worker` with no input exits 1 with
   `read open: EOF` and no window.
4. **Both Windows machines**: CLI installer. `plugin run stable_diffusion`
   (sd-1.5) generated in a `--sd-worker` child on each and saved the image.
   GUI relaunched on the machine with a signed-in user.

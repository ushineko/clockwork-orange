## Validation Report: Spec 035, Stable Diffusion in a worker process
**Date**: 2026-12-16
**Commit**: pre-commit (branch `fix/sd-worker-process`)
**Status**: PASSED

### Phase 3: Tests
- Test suite: `make test` (`go test -race -tags parity ./...`)
- Results: 14 packages ok, 0 failing. `internal/sdworker` also run with
  `-race -count=3`.
- Live: `TestLiveGenerateInWorker` with `CLOCKWORK_LIVE_SD=1`, the embedded
  library and SDXL base 1.0 on an RTX 4090 (Vulkan): passed in 9.7 s, worker
  exited 0.
- CLI run of the built `make build-sd` binary
  (`plugin run stable_diffusion --force`, limit 2, 10 steps): two images
  saved; a `--sd-worker` child generated them (peak 1.09 GB resident); the
  parent peaked at 221 MB (upscale and PNG encode).
- GUI binary as a worker: `clockwork-orange-gui --sd-worker` answers the
  protocol and exits without opening a window.
- Builds: `CGO_ENABLED=0` CLI for linux, windows, darwin; `make build-gui-sd`.
- Coverage: not measured.
- Status: PASSED

### Phase 4: Code Quality
- Dead code: none. `sdgen.Open` stays (the worker calls it).
- Duplication: none.
- Encapsulation: `client` is constructed by `connect` over any reader and
  writer, so the in-memory and process tests share the production path.
- Refactorings: split `start` (exec) from `connect` (protocol) for testing;
  worker stderr routed through `logWriter` rather than `os.Stderr`.
- Lint: `make lint` 0 issues.
- Status: PASSED

### Phase 5: Security Review (via /ralph-security-review)
- Verdict: PASS
- Phase A: govulncheck v1.8.0, 0 vulnerabilities in called code (2 in
  required modules, not called).
- Phase B (AI-assisted, best-effort, not compliance evidence): clean. The
  worker is the program itself with a fixed argument and no shell; the JSON
  read comes only from that child and the image size is checked.
- Phase C: inline scan, 0 findings.
- Phase D: clean, no dependency or agent-config changes.
- Status: PASSED

### Phase 5.5: Release Safety
- Change type: code-only. No config keys, file formats or CLI surface change.
- Rollback plan: reinstall v4.9.0 on each desk.
- Status: PASSED

### Overall
- All gates passed: YES
- Notes: the E2E criterion (daemon memory flat across hourly runs on the
  hourly desk) is measured after the release is installed, per the spec's
  E2E Test Plan.

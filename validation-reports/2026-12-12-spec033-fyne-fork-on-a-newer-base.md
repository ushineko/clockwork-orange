## Validation Report: Spec 033, the window builds on the Fyne fork at a newer base

**Date**: 2026-12-12
**Spec**: `specs/033-fyne-fork-on-a-newer-base.md` (#65)
**Status**: PASSED

### Summary

Dependency change only: Fyne is replaced by the fork at `v2.9.0-ushineko.7`
on `develop` a01a7aa, and fynedesygn moves from 0.1.114 to 0.1.129.
`go mod tidy` corrects `go.mod`.

### Phase 3: Tests

- `make test` (`go test -race -tags parity ./...`): all packages pass.
- `make build` and `make build-gui` succeed; the daemon builds with
  `CGO_ENABLED=0` for linux, windows and darwin.
- No new tests: no code changed. The fork carries tests for each of its
  fixes.
- Memory, measured (spec E2E step 1): 165–167 MB on `main`, 114–116 MB on
  this branch at 120 s.

### Phase 4: Code Quality

- `make lint`: 0 issues. `go mod tidy -diff`: clean.

### Phase 5: Security Review

- `govulncheck ./...`: 0 vulnerabilities reached. Two `golang.org/x/net`
  advisories (GO-2026-7051, GO-2026-7052) are in required modules and not
  called.
- `go mod verify`: all modules verified. The fork is pinned by tag and held
  by `go.sum`.
- No secrets in the diff.

### Phase 5.5: Release Safety

- Revert restores upstream b655332 and fynedesygn 0.1.114. No on-disk format
  change.

### Overall

**PASSED.** The installs on the four desks are pending the release.

# Contributing to Modex

Thank you for your interest in contributing to Modex.

## License & Developer Certificate of Origin (DCO) — No CLA

- Modex is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)** — see [LICENSE](LICENSE).
- Modex does **not** require a Contributor License Agreement (CLA): all contributions stay licensed under the same AGPL-3.0 terms (Inbound = Outbound).
- Every commit in a Pull Request must include a `Signed-off-by` line certifying the [Developer Certificate of Origin (DCO 1.1)](DCO):

  `Signed-off-by: Your Name <you@example.com>`

  Pass `-s` / `--signoff` when committing (`git commit -s -m "..."`). The `.github/workflows/dco.yml` check verifies every non-merge PR commit automatically.

## Development Setup

- **Go toolchain:** Go `1.23+` (for `cmd/modex`, `cmd/modex-host`, `cmd/modex-cloud`, and `internal/*`)
- **Android toolchain:** JDK `17` or `21`, Android SDK `compileSdk 36` / `build-tools 36.0.0` (under `android/`)
- **Desktop / Web UI toolchain:** Node.js `22+`, `pnpm` `12+`, and Rust `stable` + Tauri v2 system dependencies (under `desktop/` and `desktop/src-tauri/`)
- **Python 3:** Required for repository verification helpers under `scripts/`

## Workflow & Pull Requests

1. Branch off `main` using descriptive branch names (e.g., `feat/...`, `fix/...`, `refactor/...`, `docs/...`).
2. Keep each commit focused, clean, and verified — avoid bundling unrelated changes.
3. Preserve merge-commit history (`--no-ff` / merge commit on PRs); do not alter unrelated user config or signing keys.
4. For Android UI changes, follow [DESIGN.md](DESIGN.md) (Catppuccin Mocha palette, compact app bars, flat tonal layering, shared components in `ModexButtons`/`ModexBottomSheet`/`ModexAlertDialog`, `>= 48dp` touch targets).
5. Review security and project conventions in [SECURITY.md](SECURITY.md), [AGENTS.md](AGENTS.md), and [docs/install.md](docs/install.md).

## Verification Before Opening a PR

Run the checks relevant to the components you changed:

```sh
# Go backend, relay, and host adapters
go vet ./...
go test -race -count=1 ./...
GOOS=windows go build ./...

# Python supervisor & helper tests (on Linux/macOS)
go build -o /tmp/modex-host ./cmd/modex-host
MODEX_HOST_BINARY=/tmp/modex-host python3 -m unittest discover -s scripts -p 'test_*.py'

# Android unit tests & lint
cd android
./gradlew :app:testDebugUnitTest :app:lintDebug :app:assembleDebug :app:assembleDebugAndroidTest --no-daemon

# Desktop & Web UI checks
pnpm --dir desktop typecheck
pnpm --dir desktop test
pnpm --dir desktop build
cargo test --manifest-path desktop/src-tauri/Cargo.toml
```

Release signing notes are documented in [docs/releasing.md](docs/releasing.md). Never commit keystores, `google-services.json`, `.env` secrets, or live access tokens.

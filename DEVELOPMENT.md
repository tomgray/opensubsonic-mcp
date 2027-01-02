# Development

`opensubsonic-mcp` is written in Go and packaged with Nix Flakes. It is a standalone `stdio` Model Context Protocol (MCP) server for OpenSubsonic-compatible music servers (`v=1.16.1`, `f=json`, ID3 tag model).

> Status: Complete v1 implementation (all 4 phases: CLI/config, OpenSubsonic HTTP client, domain/projection/query engine, and all 33 MCP tools with E2E and opt-in live conformance tests). See [docs/designs/opensubsonic-mcp.md](docs/designs/opensubsonic-mcp.md) for the full design.

## Build, Dev Shell & Tests

```bash
# Build static binary (CGO_ENABLED=0) inside the Nix sandbox
nix build
./result/bin/opensubsonic-mcp --version

# Enter development shell (go 1.27, gopls, golangci-lint, goreleaser, nixfmt)
nix develop

# Format Nix and Go files (or check formatting without modifying files)
nix fmt
nix fmt -- --ci

# Run the Go test suite with the race detector
nix run .#test

# Run formatting, goreleaser check, go vet, and race-detector tests in the Nix sandbox
# (stage new files with git add first)
nix flake check

# Run Go tests directly
go test -race ./...
```

## Live Conformance Tests

Opt-in live tests against a real OpenSubsonic server (`go test -tags=live ./...`, excluded from `nix flake check`) use:

- `OPENSUBSONIC_LIVE_TEST=1` — enables read-only conformance checks using `OPENSUBSONIC_*`.
- `OPENSUBSONIC_LIVE_TEST_WRITES=1` — additionally enables mutating playlist lifecycle checks (creates and deletes a uniquely named temporary playlist).

```bash
OPENSUBSONIC_LIVE_TEST=1 go test -tags=live ./...
```

See [CONFIG.md](CONFIG.md#environment-variables) for the connection and authentication environment variables.

## Releases & Packaging

Release artifacts are built with GoReleaser (`.goreleaser.yaml`) via `.github/workflows/release.yml` on `v*` tags:

- **Validate and test packaging locally** (without publishing):

  ```bash
  nix develop -c goreleaser check
  nix develop -c goreleaser release --snapshot --clean
  ```

### Cutting a New Release

1. **Ensure `main` is up to date and clean:**

   ```bash
   git checkout main && git pull --ff-only origin main
   ```

2. **Bump the version in `flake.nix` (if needed):**
   Update `version = "<version>";` (without a leading `v`), run checks, and merge the bump to `main` via a pull request:

   ```bash
   nix flake check
   ```

   `release.yml` fails if the pushed tag does not match `flake.nix` (e.g., tag `v0.1.0` requires `version = "0.1.0";`).

3. **Tag and push the release commit on `main`:**

   ```bash
   version="$(nix eval --raw .#packages.x86_64-linux.default.version)"
   git tag -a "v${version}" -m "Release v${version}"
   git push origin "v${version}"
   ```

   For a pre-release (e.g., `0.1.0-rc.1`), use the same matching version string in `flake.nix` and the tag.

4. **Monitor the `Release` workflow** (`.github/workflows/release.yml`), which runs automatically on `v*` tags:
   - Verifies the tag version matches `flake.nix`.
   - Runs `nix flake check` (which includes `goreleaser check`).
   - Publishes Linux `amd64`/`arm64` `.tar.gz`/`.deb`/`.rpm`, universal macOS `.zip`, Windows `amd64`/`arm64` `.zip`, and SHA-256 `checksums.txt` to GitHub Releases.
   - For stable releases (no `-` in the tag), opens a pull request against `main` updating `Casks/opensubsonic-mcp.rb` (pre-releases are auto-detected and skip the Cask PR).

5. **Review and merge the Homebrew Cask PR** (stable releases only) and verify the published artifacts on the Releases page.

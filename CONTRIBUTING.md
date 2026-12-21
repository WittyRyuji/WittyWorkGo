# Contributing to WittyWorkGo

Thank you for your interest in **WittyWorkGo**.

## Issues & Discussions

- **Bug reports**: Open an [issue](https://github.com/WittyRyuji/WittyWorkGo/issues) using the bug report form. Include OS/arch, Go version, reproduction steps, and sanitized logs (never include personal paths with real usernames, API keys, tokens, or account details).
- **Feature & architecture proposals**: Open an issue or [Discussion](https://github.com/WittyRyuji/WittyWorkGo/discussions) first before writing large PRs so architecture and DAG boundaries are aligned up front.
- **Security vulnerabilities**: Follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## Pull Requests

**Every external pull request is reviewed line by line by the maintainer before merge.** Because WittyWorkGo runs local tools and manages encrypted credentials, PRs that introduce unapproved dependencies, weaken security boundaries, violate the unidirectional DAG, or lack tests may be declined.

### Branch Workflow

- Target `dev` for active development PRs (`main` stays clean and releasable).
- Keep commit titles concise in imperative English (e.g., `feat(capsule): add receipt-preserving tool pruning`); use the body to explain *what* and *why*.

### Engineering Checklist

Please read [docs/guideline.md](docs/guideline.md), [docs/go_style_guide.md](docs/go_style_guide.md), and [docs/layout_spec.md](docs/layout_spec.md) before submitting:

1. **Pure-Go Dependency Discipline (`CGO_ENABLED=0`)**:
   - Do not add third-party Go dependencies without prior approval (`modernc.org/sqlite` is currently the sole approved external Go module).
   - Platform-specific code must cross-compile cleanly on `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/{amd64,arm64}` with `CGO_ENABLED=0`.
2. **Unidirectional DAG & Naming**:
   - No `internal/` folders; all Go package names are single lowercase singular words (`core`, `locale`, `provider`, `capsule`, `session`, etc.).
   - Keep one `<packageName>.go` contract header and one consolidated `<packageName>_test.go` per package.
   - Avoid `map[string]any` across core boundaries; decode external JSON into concrete structs.
3. **Mandatory Bilingual Doc Comments**:
   - Every `struct`, `interface`, `func`, method, package-level `var`, and `const` in `core/...` and `main.go` must carry English doc comments above and Chinese doc comments directly below.
4. **Localization (`core/locale`)**:
   - Never hardcode user-facing UI labels, status notices, CLI output, or user-facing error strings; route them through `core/locale` Markdown catalogs (`en-US.md` base + parity-checked translations).
5. **No Private Data in Code or Tests**:
   - Tests must isolate filesystem state inside `t.TempDir()` and never touch real user data directories or call live paid model APIs.
6. **Required Verification Commands**:

   ```powershell
   gofmt -w .
   go vet ./...
   go mod verify
   $env:CGO_ENABLED = "0"; $env:WITTYCODE_OFFLINE = "1"; go test -cover -count=1 ./...
   ```

By submitting a contribution, you agree that your contribution is licensed under the [Apache 2.0-NC License](LICENSE).

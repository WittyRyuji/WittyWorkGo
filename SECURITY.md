# Security Policy

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities. Report them privately through GitHub's [private vulnerability reporting](https://github.com/WittyRyuji/WittyWorkGo/security/advisories/new) for this repository.

Please include:
- A clear description of the vulnerability and potential impact
- Affected commit SHA or release tag
- Minimal steps to reproduce or a proof of concept

You will receive an acknowledgment as soon as the maintainer reviews the report. Please allow reasonable time for remediation before public disclosure.

## Supported Versions

WittyWorkGo is currently in active Alpha development. Security fixes apply to the latest commit on `dev` / `main` and the latest tagged release (once releases are published).

## Security & Privacy Architecture

- **Credential Storage (`SecretBox`)**:
  - Prefer environment variables for BYOK API keys whenever possible.
  - Saved API keys and OAuth tokens are encrypted locally via `core/provider`'s pure-Go `SecretBox` (`AES-256-GCM` + `HKDF-SHA256` with a random 256-bit master key wrapped to local machine/user identity and AAD purpose binding, stored with `0600` permissions). No legacy DPAPI fallback is used.
  - Note: Local machine-bound encryption protects secrets at rest from casual cross-machine copying, not against malicious code already executing as your OS user. Never enter keys for endpoints you do not trust.
- **Zero Telemetry & Local-First Storage**:
  - WittyWorkGo sends zero analytics or telemetry. Conversations, caches, and logs remain strictly local under `<DataRoot>` (`%APPDATA%\WittyCode` on Windows, `~/Library/Application Support/WittyCode` on macOS, `~/.config/WittyCode` on Linux); requests are sent only to the model providers you explicitly configure.
  - `auth/`, `cache/`, and `log/` are strictly local-only and are never synchronized to cloud storage.
- **Agent Execution & Sandboxing**:
  - OS-level sandboxing (`core/sandbox`) is scheduled for Phase 5. Until OS sandboxing is active, carefully review commands and never run untrusted repositories in unrestricted permission modes.
- **Supply-Chain & Dependencies**:
  - `go.mod` maintains a strict minimal dependency surface (`CGO_ENABLED=0`; currently only `modernc.org/sqlite` as a third-party Go dependency), verified via `go mod verify` and GitHub Actions CI on every push.

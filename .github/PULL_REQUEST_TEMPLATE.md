## Summary

<!-- Briefly describe what this PR changes and why. Link any related issues or design docs. -->

-

## Related Issues / Docs

- Closes #

## Verification

<!-- Paste the commands run and their outcomes (tests, race check, cross-build, etc.). -->

```powershell
gofmt -l .
go vet ./...
go mod verify
$env:CGO_ENABLED = "0"; $env:WITTYCODE_OFFLINE = "1"; go test -cover -count=1 ./...
```

## Engineering Checklist

- [ ] Targets `dev` branch (unless explicitly releasing to `main`).
- [ ] Obeys Layer 0→4 unidirectional DAG (`docs/layout_spec.md`) with zero `internal/` packages and single lowercase singular package names.
- [ ] No unapproved third-party Go dependencies (`CGO_ENABLED=0` cross-compiles cleanly on Windows/macOS/Linux).
- [ ] Every new/edited `struct`, `interface`, `func`, method, package-level `var`, and `const` carries English doc comments above and Chinese doc comments below (`docs/guideline.md`).
- [ ] All user-facing UI/CLI strings and errors route through `core/locale` (`en-US.md` + translations kept in exact key/placeholder parity).
- [ ] Unit tests isolate filesystem state inside `t.TempDir()` and never touch real user profiles or live paid APIs.
- [ ] No secrets, API keys, tokens, or personal machine paths included.

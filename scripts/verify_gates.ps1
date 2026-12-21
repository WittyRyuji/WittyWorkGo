<#
.SYNOPSIS
    Strict local and CI verification gates for WittyWorkGo.

.DESCRIPTION
    Enforces gofmt, go vet, AST bilingual EN-above-ZH comments, unidirectional Layer 0->4 DAG,
    single-file Wails v3 isolation, zero legacy compat shims/paths, categorized desktop/ui/asset/
    taxonomy, auto-cleaned desktop/ui/dist invariant, 100% locale parity, frozen temp/ boundary,
    TypeScript strict type-checking, full pure-Go test suite, and 6-platform cross-compilation.
#>
[CmdletBinding()]
param(
    [switch]$AllowDist,
    [switch]$SkipCrossCompile
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Push-Location $repoRoot

try {
    # Ensure local Go toolchain is discoverable dynamically without machine-specific hardcoded paths.
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        $goCandidates = @()
        if ($env:GOROOT) { $goCandidates += (Join-Path $env:GOROOT "bin") }
        if ($env:USERPROFILE) {
            $userGoRoot = Join-Path $env:USERPROFILE "go"
            if (Test-Path $userGoRoot) {
                $goCandidates += (Get-ChildItem -Directory -Path $userGoRoot -Filter "go*" -ErrorAction SilentlyContinue |
                    Sort-Object Name -Descending |
                    ForEach-Object { Join-Path $_.FullName "bin" })
            }
        }
        $goCandidates += @("C:\Program Files\Go\bin", "C:\Go\bin")
        foreach ($cand in $goCandidates) {
            if ($cand -and (Test-Path (Join-Path $cand "go.exe"))) {
                $env:PATH = "$cand;$env:PATH"
                break
            }
        }
    }

    $env:CGO_ENABLED = "0"
    $env:WITTYCODE_OFFLINE = "1"

    Write-Host "[Gate 1/7] gofmt check..." -ForegroundColor Cyan
    $unformatted = & gofmt -l .
    if ($unformatted) {
        Write-Host "FAIL: unformatted Go files detected:" -ForegroundColor Red
        $unformatted | ForEach-Object { Write-Host "  $_" -ForegroundColor Red }
        exit 1
    }
    Write-Host "  PASS (0 unformatted files)" -ForegroundColor Green

    Write-Host "[Gate 2/7] go vet ./..." -ForegroundColor Cyan
    & go vet ./...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    Write-Host "  PASS" -ForegroundColor Green

    Write-Host "[Gate 3/7] Static repository audit (AST comments, DAG, Wails isolation, zero legacy shims, asset taxonomy, locale parity)..." -ForegroundColor Cyan
    $auditArgs = @("run", "scripts/audit_repo.go")
    if ($AllowDist) { $auditArgs += "-allow-dist" }
    & go @auditArgs
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "[Gate 4/7] Frozen temp/ boundary check..." -ForegroundColor Cyan
    & git cat-file -e 4ca9013 2>$null
    if ($LASTEXITCODE -eq 0) {
        $tempDiff = & git diff 4ca9013 -- temp/
        if ($tempDiff) {
            Write-Host "FAIL: frozen temp/ directory has modifications against commit 4ca9013" -ForegroundColor Red
            exit 1
        }
    }
    $tempUntracked = & git ls-files --others --exclude-standard -- temp/
    if ($tempUntracked) {
        Write-Host "FAIL: untracked files detected inside frozen temp/:" -ForegroundColor Red
        $tempUntracked | ForEach-Object { Write-Host "  $_" -ForegroundColor Red }
        exit 1
    }
    Write-Host "  PASS (0 diff lines in temp/ + SHA-256 manifest verified in Gate 3)" -ForegroundColor Green

    Write-Host "[Gate 5/7] Frontend TypeScript strict check & bridge unit tests (desktop/ui)..." -ForegroundColor Cyan
    Push-Location (Join-Path $repoRoot "desktop\ui")
    try {
        & npx tsc --noEmit
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        & node --import ./bridge/test-loader.mjs --test bridge/bridge.test.mjs
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } finally {
        Pop-Location
    }
    Write-Host "  PASS (0 TypeScript errors + frontend bridge unit tests green)" -ForegroundColor Green

    Write-Host "[Gate 6/7] Pure-Go full unit test suite (CGO_ENABLED=0 WITTYCODE_OFFLINE=1)..." -ForegroundColor Cyan
    & go test -cover -count=1 ./...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    if (-not $SkipCrossCompile) {
        Write-Host "[Gate 7/7] 6-platform headless cross-compile (windows/darwin/linux x amd64/arm64)..." -ForegroundColor Cyan
        $targets = @(
            @("windows", "amd64", ".exe"),
            @("windows", "arm64", ".exe"),
            @("darwin",  "amd64", ""),
            @("darwin",  "arm64", ""),
            @("linux",   "amd64", ""),
            @("linux",   "arm64", "")
        )
        $tmpBinDir = Join-Path $env:TEMP ("wittyworkgo-xcompile-" + [Guid]::NewGuid().ToString("N").Substring(0, 8))
        New-Item -ItemType Directory -Force -Path $tmpBinDir | Out-Null
        try {
            foreach ($t in $targets) {
                $env:GOOS = $t[0]
                $env:GOARCH = $t[1]
                $outBin = Join-Path $tmpBinDir ("wittycode-" + $t[0] + "-" + $t[1] + $t[2])
                & go build -o $outBin .
                if ($LASTEXITCODE -ne 0) {
                    Write-Host "FAIL: cross-compile failed for $($t[0])/$($t[1])" -ForegroundColor Red
                    exit $LASTEXITCODE
                }
                Write-Host "  OK $($t[0])/$($t[1])" -ForegroundColor Green
            }
        } finally {
            Remove-Item Env:GOOS -ErrorAction SilentlyContinue
            Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
            if (Test-Path $tmpBinDir) {
                Remove-Item -Recurse -Force $tmpBinDir
            }
        }
    } else {
        Write-Host "[Gate 7/7] 6-platform cross-compile skipped (-SkipCrossCompile)" -ForegroundColor Yellow
    }

    Write-Host "`nALL STRICT GATES PASSED." -ForegroundColor Green
} finally {
    Pop-Location
}

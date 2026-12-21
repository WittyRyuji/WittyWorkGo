<#
.SYNOPSIS
    Builds the pure-Go CGO_ENABLED=0 Windows Wails v3 desktop executable and unconditionally auto-cleans desktop/ui/dist/.

.DESCRIPTION
    1. Runs strict repository gates (unless -SkipGates is specified).
    2. Builds temporary Vite bundle into desktop/ui/dist/.
    3. Runs `go vet -tags desktop ./desktop/...` against the embedded desktop build.
    4. Compiles Windows native Wails v3 executable (`CGO_ENABLED=0 go build -tags desktop -ldflags="-H=windowsgui"`).
    5. Unconditionally deletes desktop/ui/dist/ inside `finally` so zero temporary build artifacts remain in the workspace.
#>
[CmdletBinding()]
param(
    [string]$Out = (Join-Path $env:TEMP "wittyworkgo-desktop.exe"),
    [switch]$SkipGates
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$uiDir    = Join-Path $repoRoot "desktop\ui"
$distDir  = Join-Path $uiDir "dist"
$sysoFile = Join-Path $repoRoot "rsrc_windows_amd64.syso"
$icoFile  = Join-Path $uiDir "asset\icon\favicon.ico"

Push-Location $repoRoot
try {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        $fallbackGo = Get-ChildItem "$env:USERPROFILE\go\go*\bin" -Directory -ErrorAction SilentlyContinue |
            Sort-Object Name -Descending |
            Select-Object -First 1 -ExpandProperty FullName
        if ($fallbackGo -and (Test-Path (Join-Path $fallbackGo "go.exe"))) {
            $env:PATH = "$fallbackGo;$env:PATH"
        }
    }

    if (-not $SkipGates) {
        Write-Host "[Step 1/4] Running strict verification gates..." -ForegroundColor Cyan
        & (Join-Path $PSScriptRoot "verify_gates.ps1")
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } else {
        Write-Host "[Step 1/4] Skipping pre-build gates (-SkipGates)" -ForegroundColor Yellow
    }

    Write-Host "[Step 2/4] Building temporary Vite bundle into desktop/ui/dist/..." -ForegroundColor Cyan
    Push-Location $uiDir
    try {
        & npm run build
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } finally {
        Pop-Location
    }

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    Write-Host "[Step 3/4] Running go vet -tags desktop ./desktop/..." -ForegroundColor Cyan
    & go vet -tags desktop ./desktop/...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $outParent = Split-Path -Parent $Out
    if ($outParent -and -not (Test-Path $outParent)) {
        New-Item -ItemType Directory -Force -Path $outParent | Out-Null
    }

    Write-Host "[Step 4/4] Embedding Windows PE icon & compiling native Wails v3 executable -> $Out" -ForegroundColor Cyan
    if (Test-Path $icoFile) {
        & go run (Join-Path $PSScriptRoot "gen_winres.go") -ico $icoFile -out $sysoFile -arch amd64
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    }
    & go build -tags desktop -trimpath -ldflags="-s -w -H=windowsgui" -o $Out .
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $info = Get-Item $Out
    $sizeMiB = [Math]::Round($info.Length / 1MB, 2)
    Write-Host "BUILD SUCCESS: $Out ($sizeMiB MiB)" -ForegroundColor Green
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    if (Test-Path $distDir) {
        Remove-Item -Recurse -Force $distDir
        Write-Host "[Auto-Clean] Removed temporary build directory: desktop/ui/dist/" -ForegroundColor DarkGray
    }
    $tsBuildInfo = Join-Path $uiDir "tsconfig.tsbuildinfo"
    if (Test-Path $tsBuildInfo) {
        Remove-Item -Force $tsBuildInfo
        Write-Host "[Auto-Clean] Removed temporary build cache: desktop/ui/tsconfig.tsbuildinfo" -ForegroundColor DarkGray
    }
    if (Test-Path $sysoFile) {
        Remove-Item -Force $sysoFile
        Write-Host "[Auto-Clean] Removed temporary PE resource object: rsrc_windows_amd64.syso" -ForegroundColor DarkGray
    }
    Pop-Location
}

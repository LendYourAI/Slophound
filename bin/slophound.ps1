$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$rootDir = Split-Path -Parent $scriptDir
$env:SLOPHOUND_ROOT = $rootDir

$exePath = Join-Path $scriptDir "slophound.exe"
if (Test-Path -LiteralPath $exePath) {
    & $exePath @args
    exit $LASTEXITCODE
}

$binPath = Join-Path $scriptDir "slophound-bin"
if (Test-Path -LiteralPath $binPath) {
    & $binPath @args
    exit $LASTEXITCODE
}

$goCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $goCmd) {
    Write-Error "slophound: compiled binary not found and go toolchain is not on PATH."
    exit 2
}

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("slophound-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir | Out-Null
$tmpBin = Join-Path $tmpDir "slophound.exe"

try {
    Push-Location $rootDir
    try {
        & $goCmd.Source build -o $tmpBin ./cmd/slophound
        if ($LASTEXITCODE -ne 0) {
            exit 2
        }
    } finally {
        Pop-Location
    }

    & $tmpBin @args
    exit $LASTEXITCODE
} finally {
    Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}

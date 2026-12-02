$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$cliPath = Join-Path $scriptDir "slophound"

$shCandidates = @(
    "C:\Program Files\Git\bin\sh.exe",
    "C:\Program Files (x86)\Git\bin\sh.exe"
)

$shExe = $null
foreach ($candidate in $shCandidates) {
    if (Test-Path -LiteralPath $candidate) {
        $shExe = $candidate
        break
    }
}

if (-not $shExe) {
    $cmd = Get-Command sh.exe -ErrorAction SilentlyContinue
    if (-not $cmd) {
        $cmd = Get-Command sh -ErrorAction SilentlyContinue
    }
    if ($cmd) {
        $shExe = $cmd.Source
    }
}

if (-not $shExe) {
    Write-Error "slophound: POSIX sh.exe not found (install Git for Windows or add sh to PATH)."
    exit 2
}

$env:MSYS_NO_PATHCONV = "1"
& $shExe $cliPath @args
exit $LASTEXITCODE

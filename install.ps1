# Slophound v0.5.0-alpha Windows installer
[CmdletBinding()]
param(
    [string]$Version = $(if ($env:SLOPHOUND_VERSION) { $env:SLOPHOUND_VERSION } else { "latest" }),
    [string]$InstallDir = $(if ($env:SLOPHOUND_INSTALL_DIR) { $env:SLOPHOUND_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\Slophound\bin" }),
    [switch]$NoPath,
    [switch]$Uninstall
)

$ErrorActionPreference = "Stop"

if ([string]::IsNullOrWhiteSpace($Version) -or $Version -notmatch '^[A-Za-z0-9._+-]+$' -or $Version.Contains('..')) {
    throw "Invalid version specifier: '$Version'."
}
if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    throw "InstallDir must not be empty."
}

$repo = "LendYourAI/slophound"

function Ensure-Tls12 {
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch {
        # Modern .NET handles TLS 1.2+ natively.
    }
}

function Add-ToUserPath([string]$dir) {
    $resolved = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir).TrimEnd('\')
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $parts = @()
    if ($userPath) {
        $parts = $userPath -split ';' | Where-Object { $_ -ne '' }
    }
    $alreadySet = $parts | Where-Object { $_.TrimEnd('\').Equals($resolved, [System.StringComparison]::OrdinalIgnoreCase) }
    if (-not $alreadySet) {
        $newPath = if ($parts.Count -gt 0) { ($parts + $resolved) -join ';' } else { $resolved }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Write-Host "Added $resolved to your User PATH."
    }
    $sessionParts = ($env:PATH -split ';') | Where-Object { $_ -ne '' }
    $inSession = $sessionParts | Where-Object { $_.TrimEnd('\').Equals($resolved, [System.StringComparison]::OrdinalIgnoreCase) }
    if (-not $inSession) {
        $env:PATH = "$resolved;$env:PATH"
    }
}

function Remove-FromUserPath([string]$dir) {
    $resolved = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir).TrimEnd('\')
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($userPath) {
        $parts = $userPath -split ';' | Where-Object { $_ -ne '' }
        $kept = @($parts | Where-Object { -not $_.TrimEnd('\').Equals($resolved, [System.StringComparison]::OrdinalIgnoreCase) })
        if ($kept.Count -ne $parts.Count) {
            [Environment]::SetEnvironmentVariable("Path", ($kept -join ';'), "User")
            Write-Host "Removed $resolved from your User PATH."
        }
    }
    if ($env:PATH) {
        $sessionParts = $env:PATH -split ';' | Where-Object { $_ -ne '' }
        $keptSession = @($sessionParts | Where-Object { -not $_.TrimEnd('\').Equals($resolved, [System.StringComparison]::OrdinalIgnoreCase) })
        $env:PATH = $keptSession -join ';'
    }
}

function Invoke-GoInstallFallback([string]$ver, [string]$destDir) {
    $goCmd = Get-Command go -ErrorAction SilentlyContinue
    if (-not $goCmd) {
        throw "No published release binary is available for '$ver' and `go` is not on PATH. Install Go 1.21+ from https://go.dev/dl/ and re-run, or run: go install github.com/LendYourAI/slophound/cmd/slophound@latest"
    }

    $goRef = if ($ver -eq "latest") { "latest" } else { "v" + $ver.TrimStart('v') }
    New-Item -ItemType Directory -Path $destDir -Force | Out-Null
    $absDestDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($destDir)
    $prevGobin = $env:GOBIN
    try {
        $env:GOBIN = $absDestDir
        Write-Host "Falling back to: go install github.com/LendYourAI/slophound/cmd/slophound@$goRef"
        & $goCmd.Source install "github.com/LendYourAI/slophound/cmd/slophound@$goRef"
        if ($LASTEXITCODE -ne 0) {
            throw "go install failed with exit code $LASTEXITCODE"
        }
    } finally {
        $env:GOBIN = $prevGobin
    }
}

function Get-WindowsArch {
    try {
        $osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
        if ($osArch -eq "arm64") { return "arm64" }
        if ($osArch -eq "x64") { return "amd64" }
    } catch {
        # Fallback for older Windows PowerShell environments.
    }
    if ($env:PROCESSOR_ARCHITECTURE -match 'ARM64') {
        return "arm64"
    }
    return "amd64"
}

if ($Uninstall) {
    $exeTarget = Join-Path $InstallDir "slophound.exe"
    $oldTarget = "$exeTarget.old"
    if (Test-Path -LiteralPath $exeTarget) {
        Remove-Item -LiteralPath $exeTarget -Force
        Write-Host "Removed $exeTarget"
    } else {
        Write-Host "No slophound binary found at $exeTarget"
    }
    if (Test-Path -LiteralPath $oldTarget) {
        Remove-Item -LiteralPath $oldTarget -Force -ErrorAction SilentlyContinue
    }
    if (-not $NoPath) {
        Remove-FromUserPath -dir $InstallDir
    }
    return
}

Ensure-Tls12
$arch = Get-WindowsArch

if ($Version -eq "latest") {
    $baseUrl = "https://github.com/$repo/releases/latest/download"
    $assetRegex = "^slophound_[A-Za-z0-9._+-]+_windows_${arch}\.zip$"
} else {
    $cleanVer = $Version.TrimStart('v')
    $tag = "v$cleanVer"
    $baseUrl = "https://github.com/$repo/releases/download/$tag"
    $escapedVer = [regex]::Escape($cleanVer)
    $assetRegex = "^slophound_${escapedVer}_windows_${arch}\.zip$"
}

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("slophound-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

$installed = $false
try {
    $checksumsPath = Join-Path $tmpDir "checksums.txt"
    $checksumsUrl = "$baseUrl/checksums.txt"
    $hasChecksums = $true
    try {
        Invoke-WebRequest -Uri $checksumsUrl -OutFile $checksumsPath -UseBasicParsing
    } catch {
        $hasChecksums = $false
        Write-Host "Release checksums not available at $checksumsUrl; using go install fallback."
        Invoke-GoInstallFallback -ver $Version -destDir $InstallDir
        $installed = $true
    }

    if ($hasChecksums) {
        $expectedSha = $null
        $assetName = $null
        foreach ($line in (Get-Content -LiteralPath $checksumsPath)) {
            $trimmed = $line.Trim()
            if ([string]::IsNullOrWhiteSpace($trimmed)) { continue }
            if ($trimmed -match '^([0-9a-fA-F]{64})\s+\*?([^\s/\\]+)$') {
                $shaCandidate = $matches[1].ToLowerInvariant()
                $fileCandidate = $matches[2]
                if ($fileCandidate -match $assetRegex) {
                    $expectedSha = $shaCandidate
                    $assetName = $fileCandidate
                    break
                }
            }
        }

        if (-not $assetName -or -not $expectedSha) {
            if ($arch -eq "arm64") {
                Write-Host "No prebuilt windows/$arch archive in checksums.txt; using go install fallback."
                Invoke-GoInstallFallback -ver $Version -destDir $InstallDir
                $installed = $true
            } else {
                throw "Checksum entry missing in checksums.txt matching pattern '$assetRegex'."
            }
        } else {
            $archivePath = Join-Path $tmpDir $assetName
            $archiveUrl = "$baseUrl/$assetName"
            $downloaded = $true
            try {
                Invoke-WebRequest -Uri $archiveUrl -OutFile $archivePath -UseBasicParsing
            } catch {
                $downloaded = $false
                Write-Host "Release archive unavailable at $archiveUrl; using go install fallback."
                Invoke-GoInstallFallback -ver $Version -destDir $InstallDir
                $installed = $true
            }

            if ($downloaded) {
                $actualSha = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
                if ($actualSha -ne $expectedSha) {
                    throw "SHA256 checksum mismatch for ${assetName}: expected $expectedSha, got $actualSha"
                }

                $extractDir = Join-Path $tmpDir "extract"
                Expand-Archive -LiteralPath $archivePath -DestinationPath $extractDir -Force

                $exeSource = Join-Path $extractDir "slophound.exe"
                if (-not (Test-Path -LiteralPath $exeSource)) {
                    throw "Extracted archive '$assetName' does not contain slophound.exe."
                }

                New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
                Copy-Item -LiteralPath $exeSource -Destination (Join-Path $InstallDir "slophound.exe") -Force
                $installed = $true
            }
        }
    }
} finally {
    Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}

if ($installed) {
    if (-not $NoPath) {
        Add-ToUserPath -dir $InstallDir
    }
    $exeDest = Join-Path $InstallDir "slophound.exe"
    Write-Host "Installed slophound to $exeDest"
    & $exeDest --version
}

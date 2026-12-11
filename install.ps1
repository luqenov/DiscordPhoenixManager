param(
    [switch]$Uninstall
)

$ErrorActionPreference = 'Stop'

$Repo = 'luqenov/DiscordPhoenixManager'
$InstallDir = if ($env:DPM_INSTALL_DIR) { $env:DPM_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'DiscordPhoenixManager\bin' }
$Version = $env:DPM_VERSION

if ($Uninstall -or $env:DPM_UNINSTALL -eq '1') {
    $Target = Join-Path $InstallDir 'dpm.exe'
    $AppDir = Join-Path $env:LOCALAPPDATA 'DiscordPhoenixManager'
    $ConfigFile = Join-Path $AppDir 'config.json'

    if (Test-Path -LiteralPath $Target) {
        Remove-Item -LiteralPath $Target -Force
        Write-Host "Removed $Target"
    } else {
        Write-Host "dpm binary not found at $Target"
    }

    if (Test-Path -LiteralPath $ConfigFile) {
        Remove-Item -LiteralPath $ConfigFile -Force
        Write-Host "Removed $ConfigFile"
    }

    $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if ($UserPath) {
        $NormalizedInstall = $InstallDir.TrimEnd('\')
        $Entries = $UserPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' }
        $Filtered = $Entries | Where-Object { -not $_.TrimEnd('\').Equals($NormalizedInstall, [StringComparison]::OrdinalIgnoreCase) }
        if ($Filtered.Count -ne $Entries.Count) {
            [Environment]::SetEnvironmentVariable('Path', ($Filtered -join ';'), 'User')
            Write-Host "Removed $InstallDir from your user PATH."
        }
    }

    if ((Test-Path -LiteralPath $InstallDir) -and ((Get-ChildItem -LiteralPath $InstallDir -Force | Measure-Object).Count -eq 0)) {
        Remove-Item -LiteralPath $InstallDir -Force
    }
    if ((Test-Path -LiteralPath $AppDir) -and ((Get-ChildItem -LiteralPath $AppDir -Force | Measure-Object).Count -eq 0)) {
        Remove-Item -LiteralPath $AppDir -Force
    }

    Write-Host 'dpm has been uninstalled.'
    Write-Host 'Note: to also remove Discord Phoenix and its Start menu shortcut, run "dpm uninstall" before removing the binary.'
    exit 0
}

[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$RawArch = $null
try {
    $RawArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
} catch {
    $RawArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
}

switch ($RawArch.ToUpperInvariant()) {
    'X64'   { $Arch = 'x64' }
    'AMD64' { $Arch = 'x64' }
    'ARM64' { $Arch = 'arm64' }
    default { throw "Unsupported architecture: $RawArch" }
}

$Asset = "dpm-windows-$Arch.exe"

if ($Version) {
    $Tag = if ($Version.StartsWith('v')) { $Version } else { "v$Version" }
    $BaseUrl = "https://github.com/$Repo/releases/download/$Tag"
} else {
    $BaseUrl = "https://github.com/$Repo/releases/latest/download"
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("dpm-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
    $TmpBin = Join-Path $TmpDir $Asset
    $TmpSums = Join-Path $TmpDir 'SHA256SUMS'

    Write-Host "Downloading $Asset..."
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Asset" -OutFile $TmpBin

    $SumsDownloaded = $false
    try {
        Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/SHA256SUMS" -OutFile $TmpSums
        $SumsDownloaded = $true
    } catch {
        $SumsDownloaded = $false
    }

    if ($SumsDownloaded) {
        $Expected = $null
        foreach ($Line in Get-Content -Path $TmpSums) {
            if ($Line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
                if ($Matches[2] -eq $Asset) {
                    $Expected = $Matches[1].ToLowerInvariant()
                    break
                }
            }
        }

        if ($Expected) {
            $Actual = (Get-FileHash -Path $TmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($Actual -ne $Expected) {
                throw "Checksum mismatch for $Asset (expected $Expected, got $Actual)"
            }
            Write-Host 'Verified SHA-256 checksum.'
        }
    }

    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    $Target = Join-Path $InstallDir 'dpm.exe'
    Copy-Item -Path $TmpBin -Destination $Target -Force

    $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $Entries = @()
    if ($UserPath) {
        $Entries = $UserPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' }
    }

    $NormalizedInstall = $InstallDir.TrimEnd('\')
    $InPath = $false
    foreach ($Entry in $Entries) {
        if ($Entry.TrimEnd('\').Equals($NormalizedInstall, [StringComparison]::OrdinalIgnoreCase)) {
            $InPath = $true
            break
        }
    }

    if (-not $InPath) {
        $NewUserPath = if ($Entries.Count -gt 0) { ($Entries -join ';') + ';' + $InstallDir } else { $InstallDir }
        [Environment]::SetEnvironmentVariable('Path', $NewUserPath, 'User')
        if (-not ($env:Path -split ';' | Where-Object { $_.TrimEnd('\').Equals($NormalizedInstall, [StringComparison]::OrdinalIgnoreCase) })) {
            $env:Path = "$env:Path;$InstallDir"
        }
        Write-Host "Added $InstallDir to your user PATH. Open a new terminal if 'dpm' is not found."
    }

    Write-Host "Installed dpm to $Target"
    $VersionOut = & $Target --version 2>$null
    if ($LASTEXITCODE -eq 0 -and $VersionOut) {
        Write-Host $VersionOut
    }
} finally {
    Remove-Item -Path $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
}

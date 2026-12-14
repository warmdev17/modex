<#
.SYNOPSIS
    Builds and installs modex.exe and modex-host.exe natively on Windows.
.DESCRIPTION
    Builds both commands with CGO_ENABLED=0 into a temporary staging directory
    before swapping any installed executable via rename-aside replacement so a
    running modex-host.exe supervisor does not block or get killed mid-turn.
#>
[CmdletBinding()]
param(
    [string]$Prefix = '',
    [string]$HostBinary = '',
    [switch]$SkipPath
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Resolve-SafeLocalPath {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Value,
        [Parameter(Mandatory = $true)]
        [string]$Name
    )
    if ([string]::IsNullOrWhiteSpace($Value)) {
        throw "$Name must not be empty."
    }
    if ($Value -match "[\r\n\0]") {
        throw "$Name must be single-line."
    }
    if ($Value.StartsWith('\\')) {
        throw "$Name must be a local drive path, not a UNC path."
    }
    if ($Value -notmatch '^[A-Za-z]:\\') {
        throw "$Name must be a drive-rooted Windows path (e.g. C:\Users\you\.local)."
    }
    $segments = $Value -split '[\\/]+'
    if ($segments -contains '..') {
        throw "$Name must not contain '..' traversal segments."
    }
    return [System.IO.Path]::GetFullPath($Value)
}

function Normalize-PathEntry {
    param([string]$Entry)
    if ($null -eq $Entry) {
        return ''
    }
    return $Entry.Trim().TrimEnd('\', '/').ToLowerInvariant()
}

function Install-Executable {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Source,
        [Parameter(Mandatory = $true)]
        [string]$Destination
    )
    if (Test-Path -LiteralPath $Destination -PathType Container) {
        throw "Executable destination '$Destination' is a directory."
    }
    $destDir = Split-Path -Parent $Destination
    if (-not (Test-Path -LiteralPath $destDir)) {
        New-Item -ItemType Directory -Path $destDir -Force | Out-Null
    }
    $stamp = [DateTime]::UtcNow.ToString('yyyyMMddHHmmssfff') + '-' + ([System.Guid]::NewGuid().ToString('N').Substring(0, 6))
    $staged = "$Destination.stage.$stamp"
    $backup = "$Destination.old.$stamp"
    Copy-Item -LiteralPath $Source -Destination $staged -Force

    $movedOld = $false
    try {
        if (Test-Path -LiteralPath $Destination) {
            Move-Item -LiteralPath $Destination -Destination $backup -Force
            $movedOld = $true
        }
        Move-Item -LiteralPath $staged -Destination $Destination -Force
    } catch {
        if ($movedOld -and -not (Test-Path -LiteralPath $Destination) -and (Test-Path -LiteralPath $backup)) {
            Move-Item -LiteralPath $backup -Destination $Destination -Force -ErrorAction SilentlyContinue
        }
        if (Test-Path -LiteralPath $staged) {
            Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
        }
        throw
    }

    # Best-effort cleanup of replaced or previous backups; running supervisors stay intact until reload.
    $destName = Split-Path -Leaf $Destination
    Get-ChildItem -LiteralPath $destDir -Filter "$destName.old.*" -File -ErrorAction SilentlyContinue | ForEach-Object {
        Remove-Item -LiteralPath $_.FullName -Force -ErrorAction SilentlyContinue
    }
}

if ([string]::IsNullOrWhiteSpace($Prefix)) {
    if ([string]::IsNullOrWhiteSpace($env:USERPROFILE)) {
        throw 'USERPROFILE is not set; pass -Prefix explicitly.'
    }
    $Prefix = Join-Path $env:USERPROFILE '.local'
}
$resolvedPrefix = Resolve-SafeLocalPath -Value $Prefix -Name '-Prefix'
$binDir = Join-Path $resolvedPrefix 'bin'
$binHost = Join-Path $binDir 'modex-host.exe'
$binClient = Join-Path $binDir 'modex.exe'

if ([string]::IsNullOrWhiteSpace($HostBinary)) {
    $HostBinary = $binHost
}
$resolvedHost = Resolve-SafeLocalPath -Value $HostBinary -Name '-HostBinary'
$repoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))

$version = 'dev'
$commit = 'unknown'
$prevEAP = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
try {
    if (Get-Command git -ErrorAction SilentlyContinue) {
        $verOut = & git -C $repoRoot describe --tags --always --dirty 2>$null
        if ($LASTEXITCODE -eq 0 -and -not [string]::IsNullOrWhiteSpace("$verOut")) {
            $version = ("$verOut" -split "[\r\n]+")[0].Trim()
        }
        $commitOut = & git -C $repoRoot rev-parse --short HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and -not [string]::IsNullOrWhiteSpace("$commitOut")) {
            $commit = ("$commitOut" -split "[\r\n]+")[0].Trim()
        }
    }
} catch {
    # Fall back cleanly to dev/unknown when git is unavailable or metadata lookup fails.
} finally {
    $ErrorActionPreference = $prevEAP
}

$ldFlags = "-s -w -X github.com/warmdev/modex/internal/version.Version=$version -X github.com/warmdev/modex/internal/version.Commit=$commit"
$stageDir = Join-Path ([System.IO.Path]::GetTempPath()) ('modex-build-' + [System.Guid]::NewGuid().ToString('N'))
$prevCgo = $env:CGO_ENABLED
$pushed = $false

try {
    New-Item -ItemType Directory -Path $stageDir -Force | Out-Null
    $stagedHost = Join-Path $stageDir 'modex-host.exe'
    $stagedClient = Join-Path $stageDir 'modex.exe'

    Push-Location -LiteralPath $repoRoot
    $pushed = $true
    $env:CGO_ENABLED = '0'

    & go build -trimpath -ldflags $ldFlags -o $stagedHost ./cmd/modex-host
    if ($LASTEXITCODE -ne 0) {
        throw "go build ./cmd/modex-host failed with exit code $LASTEXITCODE"
    }

    & go build -trimpath -ldflags $ldFlags -o $stagedClient ./cmd/modex
    if ($LASTEXITCODE -ne 0) {
        throw "go build ./cmd/modex failed with exit code $LASTEXITCODE"
    }

    Install-Executable -Source $stagedHost -Destination $binHost
    Install-Executable -Source $stagedClient -Destination $binClient
    if ((Normalize-PathEntry $resolvedHost) -ne (Normalize-PathEntry $binHost)) {
        Install-Executable -Source $stagedHost -Destination $resolvedHost
    }
} finally {
    if ($null -eq $prevCgo) {
        Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    } else {
        $env:CGO_ENABLED = $prevCgo
    }
    if ($pushed) {
        Pop-Location
    }
    if (Test-Path -LiteralPath $stageDir) {
        Remove-Item -LiteralPath $stageDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

if (-not $SkipPath) {
    $normBin = Normalize-PathEntry $binDir
    $userPathRaw = [Environment]::GetEnvironmentVariable('Path', 'User')
    $userEntries = @()
    if (-not [string]::IsNullOrEmpty($userPathRaw)) {
        $userEntries = @($userPathRaw -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    }
    $hasUser = $false
    foreach ($entry in $userEntries) {
        if ((Normalize-PathEntry $entry) -eq $normBin) {
            $hasUser = $true
            break
        }
    }
    if (-not $hasUser) {
        $updatedUser = (@($userEntries) + $binDir) -join ';'
        [Environment]::SetEnvironmentVariable('Path', $updatedUser, 'User')
        Write-Host "Added '$binDir' to User PATH. Open a new terminal to pick it up everywhere."
    }

    $procEntries = @()
    if (-not [string]::IsNullOrEmpty($env:Path)) {
        $procEntries = @($env:Path -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    }
    $hasProc = $false
    foreach ($entry in $procEntries) {
        if ((Normalize-PathEntry $entry) -eq $normBin) {
            $hasProc = $true
            break
        }
    }
    if (-not $hasProc) {
        $env:Path = (@($binDir) + $procEntries) -join ';'
    }
}

Write-Host "Installed $binClient and $binHost"
Write-Host "Phone host binary: $resolvedHost"
Write-Host "Running supervisors were not restarted. If a service is running, run 'modex service reload' to hot-swap it."

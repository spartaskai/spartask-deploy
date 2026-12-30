<#
.SYNOPSIS
  Builds the offline native Windows installer (SparTask-Setup-<Version>.exe).

.DESCRIPTION
  Assembles:
    1. SparTask Windows binaries (api.exe, worker.exe, scheduler.exe, migrate.exe, spartask-admin.exe, proctest.exe)
    2. spartaskctl.exe (built from ../spartaskctl)
    3. Portable PostgreSQL 16 (Windows x64 binaries, verified via Authenticode signature and optional SHA256)
    4. Official NATS Server (Windows amd64, verified against official GitHub release SHA256SUMS)
    5. Official Caddy (Windows amd64, verified against official GitHub release SHA512 checksums.txt)
    6. Templates (.env.example, Caddyfile, README.md)
  Then invokes Inno Setup 6 (ISCC.exe) to produce SparTask-Setup-<Version>.exe and its .sha256 file.

.EXAMPLE
  .\windows\build-installer.ps1 -Version 1.4.0 -BinDir ..\release\win-bin -OutDir ..\dist
#>
[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [string]$Version,

  [Parameter(Mandatory = $true)]
  [string]$BinDir,

  [string]$OutDir = "",
  [string]$CacheDir = "",
  [string]$TinyAsrModelsDir = "",

  # Pinned runtime dependency versions (update intentionally when upgrading deps).
  [string]$PostgresVersion = "16.8-1",
  [string]$PostgresSha256  = "",
  [string]$NatsVersion     = "2.11.1",
  [string]$CaddyVersion    = "2.10.0"
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

# Default pinned SHA256 for the bundled EnterpriseDB PostgreSQL 16.8-1 Windows x64 binaries archive.
$DefaultPostgresSha256ByVersion = @{
  "16.8-1" = "46903bb56bb0a40a81768703fa7420f0690095685da040bed2c584b900a1124c"
}
if (-not $PostgresSha256 -and $DefaultPostgresSha256ByVersion.ContainsKey($PostgresVersion)) {
  $PostgresSha256 = $DefaultPostgresSha256ByVersion[$PostgresVersion]
}

$Version = $Version.TrimStart('v')
$DeployRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not $OutDir)   { $OutDir   = Join-Path $DeployRoot 'dist' }
if (-not $CacheDir) { $CacheDir = Join-Path $DeployRoot 'dist\deps-cache' }

$StageDir = Join-Path $OutDir 'windows-stage'
New-Item -ItemType Directory -Force -Path $OutDir, $CacheDir | Out-Null
if (Test-Path $StageDir) { Remove-Item -Recurse -Force $StageDir }
New-Item -ItemType Directory -Force -Path `
  (Join-Path $StageDir 'bin'), `
  (Join-Path $StageDir 'deps\postgres'), `
  (Join-Path $StageDir 'deps\nats'), `
  (Join-Path $StageDir 'deps\caddy'), `
  (Join-Path $StageDir 'templates') | Out-Null

function Get-CachedFile {
  param([string]$Url, [string]$Name)
  $target = Join-Path $CacheDir $Name
  if (-not (Test-Path $target)) {
    Write-Host "Downloading $Name from $Url ..."
    $part = "$target.part"
    Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $part
    Move-Item -Force $part $target
  } else {
    Write-Host "Using cached $Name"
  }
  return $target
}

function Assert-ChecksumFromManifest {
  param(
    [string]$FilePath,
    [string]$FileName,
    [string]$ManifestUrl,
    [ValidateSet('SHA256', 'SHA512')]
    [string]$Algorithm
  )
  Write-Host "Verifying $FileName ($Algorithm) against $ManifestUrl ..."
  # Download to file and read as UTF-8 text: GitHub serves checksum manifests as
  # application/octet-stream, which PowerShell 7 returns as byte[] on .Content.
  $tmpManifest = Join-Path ([IO.Path]::GetTempPath()) ("spartask-manifest-" + [IO.Path]::GetRandomFileName())
  try {
    Invoke-WebRequest -UseBasicParsing -Uri $ManifestUrl -OutFile $tmpManifest
    $manifest = Get-Content -LiteralPath $tmpManifest -Raw -Encoding UTF8
  } finally {
    if (Test-Path -LiteralPath $tmpManifest) {
      Remove-Item -LiteralPath $tmpManifest -Force -ErrorAction SilentlyContinue
    }
  }
  $expected = $null
  foreach ($line in ($manifest -split "`r?`n")) {
    $trimmed = $line.Trim()
    if (-not $trimmed) { continue }
    $parts = $trimmed -split '\s+'
    if ($parts.Length -ge 2) {
      $candidateName = $parts[1].TrimStart('*')
      if ($candidateName -eq $FileName) {
        $expected = $parts[0].ToLowerInvariant()
        break
      }
    }
  }
  if (-not $expected) {
    throw "Checksum manifest $ManifestUrl does not list $FileName"
  }
  $actual = (Get-FileHash -Algorithm $Algorithm -Path $FilePath).Hash.ToLowerInvariant()
  if ($actual -ne $expected) {
    Remove-Item -Force -ErrorAction SilentlyContinue $FilePath
    throw "Checksum mismatch for ${FileName}: expected $expected, got $actual"
  }
  Write-Host "  OK ($Algorithm verified)"
}

# 1. Copy SparTask application binaries
$requiredBins = @('api.exe', 'worker.exe', 'scheduler.exe', 'migrate.exe', 'spartask-admin.exe')
foreach ($b in $requiredBins) {
  $src = Join-Path $BinDir $b
  if (-not (Test-Path $src)) {
    throw "Missing required SparTask binary: $src"
  }
  Copy-Item $src (Join-Path $StageDir "bin\$b")
}
$optionalProctest = Join-Path $BinDir 'proctest.exe'
if (Test-Path $optionalProctest) {
  Copy-Item $optionalProctest (Join-Path $StageDir 'bin\proctest.exe')
}

# 1b. Stage self-hosted TinyASR on-device speech models ({app}\tinyasr\models)
if (-not $TinyAsrModelsDir) {
  $binModels = Join-Path $BinDir 'tinyasr\models'
  if (Test-Path $binModels) {
    $TinyAsrModelsDir = $binModels
  }
}
if ($TinyAsrModelsDir) {
  $requiredModels = @('tr-az.tzf.gz', 'en-ru-uk.tzf.gz', 'fr-de.tzf.gz')
  $dstModelsDir = Join-Path $StageDir 'tinyasr\models'
  New-Item -ItemType Directory -Force -Path $dstModelsDir | Out-Null
  foreach ($m in $requiredModels) {
    $srcModel = Join-Path $TinyAsrModelsDir $m
    if (-not (Test-Path $srcModel)) {
      throw "Missing required TinyASR model pack: $srcModel"
    }
    Copy-Item $srcModel (Join-Path $dstModelsDir $m)
  }
  Write-Host "Staged TinyASR speech models from $TinyAsrModelsDir"
}

# 2. Build spartaskctl.exe
Write-Host "Building spartaskctl.exe ($Version)..."
Push-Location (Join-Path $DeployRoot 'spartaskctl')
try {
  $env:CGO_ENABLED = '0'
  $env:GOOS = 'windows'
  $env:GOARCH = 'amd64'
  go build -trimpath `
    -ldflags "-s -w -X main.toolVersion=v$Version -X main.defaultVersion=$Version" `
    -o (Join-Path $StageDir 'spartaskctl.exe') .
  if ($LASTEXITCODE -ne 0) { throw "go build spartaskctl failed" }
} finally {
  Pop-Location
}

# 3. Copy templates & docs
Copy-Item (Join-Path $DeployRoot '.env.example') (Join-Path $StageDir 'templates\.env.example')
Copy-Item (Join-Path $DeployRoot 'caddy\Caddyfile') (Join-Path $StageDir 'templates\Caddyfile')
Copy-Item (Join-Path $DeployRoot 'README.md') (Join-Path $StageDir 'README.md')

# 4. Stage Portable PostgreSQL 16 (verify optional SHA256 + mandatory Authenticode signature on binaries)
$pgZipName = "postgresql-$PostgresVersion-windows-x64-binaries.zip"
$pgUrl = "https://get.enterprisedb.com/postgresql/$pgZipName"
$pgZip = Get-CachedFile -Url $pgUrl -Name $pgZipName
if ($PostgresSha256) {
  $actualPg = (Get-FileHash -Algorithm SHA256 -Path $pgZip).Hash.ToLowerInvariant()
  if ($actualPg -ne $PostgresSha256.ToLowerInvariant()) {
    Remove-Item -Force -ErrorAction SilentlyContinue $pgZip
    throw "SHA256 mismatch for ${pgZipName}: expected $PostgresSha256, got $actualPg"
  }
  Write-Host "  PostgreSQL archive SHA256 verified"
}
$pgTmp = Join-Path $OutDir 'tmp-pg'
if (Test-Path $pgTmp) { Remove-Item -Recurse -Force $pgTmp }
Write-Host "Extracting PostgreSQL $PostgresVersion ..."
Expand-Archive -Path $pgZip -DestinationPath $pgTmp -Force
$pgRoot = Join-Path $pgTmp 'pgsql'
foreach ($exe in @('postgres.exe', 'initdb.exe', 'pg_ctl.exe', 'pg_dump.exe', 'pg_restore.exe')) {
  $sig = Get-AuthenticodeSignature (Join-Path $pgRoot "bin\$exe")
  if ($sig.Status -eq 'Valid') {
    continue
  }
  if ($sig.Status -eq 'NotSigned' -and $PostgresSha256) {
    # Archive integrity was already verified against explicit -PostgresSha256.
    continue
  }
  if ($sig.Status -eq 'NotSigned') {
    $computedHash = (Get-FileHash -Algorithm SHA256 -Path $pgZip).Hash.ToLowerInvariant()
    throw "PostgreSQL binary $exe is unsigned; pass -PostgresSha256 $computedHash (or set repository variable POSTGRES_WIN_SHA256) to pin and verify $pgZipName."
  }
  throw "PostgreSQL binary $exe failed Authenticode verification (status: $($sig.Status))"
}
Write-Host "  PostgreSQL binaries integrity verified"
foreach ($sub in @('bin', 'lib', 'share')) {
  Copy-Item -Recurse -Force (Join-Path $pgRoot $sub) (Join-Path $StageDir "deps\postgres\$sub")
}
Get-ChildItem -Path (Join-Path $StageDir 'deps\postgres') -Include '*.pdb' -Recurse -ErrorAction SilentlyContinue | Remove-Item -Force
Remove-Item -Recurse -Force $pgTmp

# 5. Stage NATS Server (verified against official GitHub release SHA256SUMS)
$natsZipName = "nats-server-v$NatsVersion-windows-amd64.zip"
$natsBase = "https://github.com/nats-io/nats-server/releases/download/v$NatsVersion"
$natsZip = Get-CachedFile -Url "$natsBase/$natsZipName" -Name $natsZipName
Assert-ChecksumFromManifest -FilePath $natsZip -FileName $natsZipName -ManifestUrl "$natsBase/SHA256SUMS" -Algorithm SHA256
$natsTmp = Join-Path $OutDir 'tmp-nats'
if (Test-Path $natsTmp) { Remove-Item -Recurse -Force $natsTmp }
Expand-Archive -Path $natsZip -DestinationPath $natsTmp -Force
$natsExe = Get-ChildItem -Path $natsTmp -Filter 'nats-server.exe' -Recurse | Select-Object -First 1
if (-not $natsExe) { throw "nats-server.exe not found in $natsZipName" }
Copy-Item $natsExe.FullName (Join-Path $StageDir 'deps\nats\nats-server.exe')
Remove-Item -Recurse -Force $natsTmp

# 6. Stage Caddy (verified against official GitHub release SHA512 checksums.txt)
$caddyZipName = "caddy_${CaddyVersion}_windows_amd64.zip"
$caddyBase = "https://github.com/caddyserver/caddy/releases/download/v$CaddyVersion"
$caddyZip = Get-CachedFile -Url "$caddyBase/$caddyZipName" -Name $caddyZipName
Assert-ChecksumFromManifest -FilePath $caddyZip -FileName $caddyZipName -ManifestUrl "$caddyBase/caddy_${CaddyVersion}_checksums.txt" -Algorithm SHA512
$caddyTmp = Join-Path $OutDir 'tmp-caddy'
if (Test-Path $caddyTmp) { Remove-Item -Recurse -Force $caddyTmp }
Expand-Archive -Path $caddyZip -DestinationPath $caddyTmp -Force
$caddyExe = Get-ChildItem -Path $caddyTmp -Filter 'caddy.exe' -Recurse | Select-Object -First 1
if (-not $caddyExe) { throw "caddy.exe not found in $caddyZipName" }
Copy-Item $caddyExe.FullName (Join-Path $StageDir 'deps\caddy\caddy.exe')
Remove-Item -Recurse -Force $caddyTmp

# 7. Compile Inno Setup Installer
$iscc = Get-Command 'iscc' -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source
if (-not $iscc) {
  $candidates = @(
    "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
    "$env:ProgramFiles\Inno Setup 6\ISCC.exe"
  )
  $iscc = $candidates | Where-Object { Test-Path $_ } | Select-Object -First 1
}
if (-not $iscc) {
  throw "Inno Setup 6 (ISCC.exe) not found. Install Inno Setup 6 (winget install JRSoftware.InnoSetup) and re-run."
}

$issPath = Join-Path $PSScriptRoot 'SparTask.iss'
Write-Host "Compiling SparTask-Setup-$Version.exe with Inno Setup..."
& $iscc "/DAppVersion=$Version" "/DStageDir=$StageDir" "/DOutDir=$OutDir" $issPath
if ($LASTEXITCODE -ne 0) { throw "ISCC failed with exit code $LASTEXITCODE" }

$setupExe = Join-Path $OutDir "SparTask-Setup-$Version.exe"
$hash = (Get-FileHash -Algorithm SHA256 -Path $setupExe).Hash.ToLowerInvariant()
$sumLine = "$hash  SparTask-Setup-$Version.exe"
Set-Content -Path (Join-Path $OutDir "SparTask-Setup-$Version.exe.sha256") -Value $sumLine -Encoding ASCII
Write-Host "Built: $setupExe"
Write-Host "SHA256: $sumLine"

param(
    [string]$Fnpack = "",
    [string]$Go = "C:\Program Files\Go\bin\go.exe",
    [switch]$NoSign,
    [switch]$SkipTests
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$backend = Join-Path $root "src\backend"
$stage = Join-Path $root "dist\stage"
$dist = Join-Path $root "dist"
$appName = "qbittorrent-admin"
$expectedQbSha256 = "6a2acce31e35e574319603dc67f6fcbc55bad8aea8b6b68790147b8190dcaf38"

if (-not $Fnpack) {
    $candidates = @(
        (Join-Path (Split-Path (Split-Path $root -Parent) -Parent) "fnpack-tools\fnpack.exe"),
        "D:\coding\fnpack-tools\fnpack.exe",
        (Join-Path (Split-Path $root -Parent) "打包工具\fnpack.exe"),
        (Join-Path $root "打包工具\fnpack.exe"),
        "D:\coding\fn_fpk_packages\fnpack.exe"
    )
    $Fnpack = $candidates | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
}
if (-not $Fnpack -or -not (Test-Path -LiteralPath $Fnpack)) { throw "fnpack not found; pass -Fnpack <path>" }
if (-not (Test-Path -LiteralPath $Go)) { throw "go not found: $Go" }

# The official qbittorrent-nox binary must be byte-identical to the one
# extracted from qbittorrentofficial/qbittorrent-nox:latest-linux-amd64
# (image label version 5.3.1-1, image digest sha256:73e661c8...a2044).
$qbbin = Join-Path $root "app\bin\qbittorrent-nox"
$runtime = Join-Path $root "app\bin\runtime"
if (-not (Test-Path -LiteralPath $qbbin)) { throw "missing app\bin\qbittorrent-nox" }
$actualHash = (Get-FileHash -LiteralPath $qbbin -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actualHash -ne $expectedQbSha256) {
    throw "app\bin\qbittorrent-nox SHA-256 mismatch: got $actualHash, expected $expectedQbSha256"
}
$firstBytes = [IO.File]::ReadAllBytes($qbbin)[0..3]
if (-not ($firstBytes[0] -eq 0x7f -and $firstBytes[1] -eq 0x45 -and $firstBytes[2] -eq 0x4c -and $firstBytes[3] -eq 0x46)) {
    throw "app\bin\qbittorrent-nox is not a Linux ELF binary"
}
foreach ($required in @("lib\ld-musl-x86_64.so.1", "lib\libQt6Core.so.6", "qt6\plugins\sqldrivers\libqsqlite.so", "qt6\plugins\tls\libqopensslbackend.so", "share\icu\78.1\icudt78l.dat", "share\ca-certificates.crt")) {
    if (-not (Test-Path -LiteralPath (Join-Path $runtime $required))) { throw "incomplete QB runtime, missing $required" }
}
$manifestForBuild = Get-Content -LiteralPath (Join-Path $root "manifest") -Raw
foreach ($wizardFile in @("wizard\install", "wizard\config")) {
    if (-not (Test-Path -LiteralPath (Join-Path $root $wizardFile))) { throw "missing $wizardFile" }
}
foreach ($manifestNeedle in @('service_port          = ${wizard_qb_webui_port},${wizard_qb_peer_port}', 'checkport             = true')) {
    if (-not $manifestForBuild.Contains($manifestNeedle)) { throw "manifest is missing port configuration: $manifestNeedle" }
}

# Build the statically linked Go gateway server; the browser UI is embedded.
Push-Location $backend
try {
    if (-not $SkipTests) {
        & $Go test ./...
        if ($LASTEXITCODE -ne 0) { throw "go test failed" }
    }
    $oldGOOS = $env:GOOS; $oldGOARCH = $env:GOARCH; $oldCGO = $env:CGO_ENABLED
    $env:GOOS = "linux"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
    try {
        & $Go build -trimpath -ldflags "-s -w" -o (Join-Path $root "app\server\qbittorrent-admin-server") .
        if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    } finally {
        $env:GOOS = $oldGOOS; $env:GOARCH = $oldGOARCH; $env:CGO_ENABLED = $oldCGO
    }
} finally {
    Pop-Location
}

# fnpack packages everything below its working directory, so assemble only
# runtime files in a clean staging tree.
if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
New-Item -ItemType Directory -Force -Path $stage | Out-Null
foreach ($file in @("manifest", "ICON.PNG", "ICON_256.PNG")) {
    Copy-Item -LiteralPath (Join-Path $root $file) -Destination $stage
}
foreach ($dirName in @("cmd", "config", "wizard")) {
    Copy-Item -LiteralPath (Join-Path $root $dirName) -Destination $stage -Recurse
}
$stageApp = Join-Path $stage "app"
New-Item -ItemType Directory -Force -Path (Join-Path $stageApp "server"), (Join-Path $stageApp "ui\images") | Out-Null
Copy-Item -LiteralPath (Join-Path $root "app\bin") -Destination (Join-Path $stageApp "bin") -Recurse
Copy-Item -LiteralPath (Join-Path $root "app\server\qbittorrent-admin-server") -Destination (Join-Path $stageApp "server\qbittorrent-admin-server")
Copy-Item -LiteralPath (Join-Path $root "app\ui\config") -Destination (Join-Path $stageApp "ui\config")
Copy-Item -Path (Join-Path $root "app\ui\images\*") -Destination (Join-Path $stageApp "ui\images")
$legal = Join-Path $root "legal"
if (Test-Path -LiteralPath $legal) { Copy-Item -LiteralPath $legal -Destination (Join-Path $stage "legal") -Recurse }

Push-Location $stage
try {
    if ($NoSign) { & $Fnpack build --nosign } else { & $Fnpack build }
    if ($LASTEXITCODE -ne 0) { throw "fnpack build failed" }
} finally {
    Pop-Location
}

$fpk = Get-ChildItem -Path $stage, $dist -Filter "*.fpk" -File | Sort-Object LastWriteTime -Descending | Select-Object -First 1
if (-not $fpk) { throw "fnpack did not produce an .fpk file" }
$manifestText = Get-Content -LiteralPath (Join-Path $root "manifest") -Raw
$version = ([regex]::Match($manifestText, '(?m)^\s*version\s*=\s*(.+?)\s*$')).Groups[1].Value
if (-not $version) { throw "manifest version missing" }
New-Item -ItemType Directory -Force -Path $dist | Out-Null
$target = Join-Path $dist "$appName-$version-x86.fpk"
Copy-Item -LiteralPath $fpk.FullName -Destination $target -Force
$hash = (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant()
Set-Content -LiteralPath "$target.sha256" -Value "$hash  $(Split-Path $target -Leaf)" -Encoding ascii
if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
Write-Host "Built $target"
Write-Host "SHA256 $hash"
Get-Item -LiteralPath $target | Select-Object Length, LastWriteTime, FullName

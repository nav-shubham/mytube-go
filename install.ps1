$ErrorActionPreference = "Stop"

$Repo = "nav-shubham/mytube-go"
$Asset = "mytube-windows-amd64.exe"
$Checksums = "SHA256SUMS.txt"
$InstallDir = if ($env:MYTUBE_INSTALL_DIR) { $env:MYTUBE_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\mytube" }
$Dest = Join-Path $InstallDir "mytube.exe"

if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
    throw "GitHub CLI (gh) is required."
}

$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("mytube-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TempDir | Out-Null

try {
    Write-Host "Downloading latest release from $Repo..."
    gh release download --repo $Repo --dir $TempDir --pattern $Asset --pattern $Checksums
    if ($LASTEXITCODE -ne 0) {
        throw "gh release download failed."
    }

    $ChecksumLine = Get-Content (Join-Path $TempDir $Checksums) | Where-Object { $_ -match "\s$([regex]::Escape($Asset))$" } | Select-Object -First 1
    if (-not $ChecksumLine) {
        throw "Checksum entry for $Asset not found in $Checksums."
    }
    $ExpectedHash = ($ChecksumLine -split '\s+')[0].ToLower()
    $ActualHash = (Get-FileHash -Algorithm SHA256 (Join-Path $TempDir $Asset)).Hash.ToLower()

    if ($ActualHash -ne $ExpectedHash) {
        throw "SHA-256 mismatch for $Asset! Expected $ExpectedHash, got $ActualHash."
    }
    Write-Host "SHA-256 checksum verified."

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    Copy-Item -Path (Join-Path $TempDir $Asset) -Destination $Dest -Force

    Write-Host "Installed MyTube to $Dest"
    Write-Host "Note: Set MYTUBE_DATA_DIR if your data folder is not D:\ToolData\mytube."
} finally {
    Remove-Item -Path $TempDir -Recurse -Force -ErrorAction SilentlyContinue
}

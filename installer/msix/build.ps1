# MeshDisk for Windows as an MSIX package: MeshDisk.exe + syncthing.exe, signed.
#
#   installer\msix\build.ps1 -Version 0.4.1
#
# Expects dist\app\MeshDisk.exe and dist\app\syncthing.exe (see .github/workflows/container.yml).
# Writes dist\MeshDisk.msix and dist\MeshDisk.cer (the public certificate).
#
# Signing: with the certificate in the environment variables MSIX_PFX_BASE64 (PFX file, base64)
# and MSIX_PFX_PASSWORD – the repository secrets of the same name. Its subject becomes the
# package publisher. Without them a temporary self-signed certificate is created (trial builds
# only: every build then has a different certificate).
param(
  [Parameter(Mandatory = $true)][string]$Version
)
$ErrorActionPreference = "Stop"
$root = Resolve-Path (Join-Path $PSScriptRoot "..\..")
$dist = Join-Path $root "dist"
$layout = Join-Path $dist "msix"

# MSIX needs four numbers: 0.4.1 -> 0.4.1.0, 0.4.1-dev -> 0.4.1.0
$nums = @(($Version -replace '[^0-9.].*$', '').Split('.') | Where-Object { $_ -ne '' })
while ($nums.Count -lt 4) { $nums += '0' }
$msixVersion = ($nums[0..3] -join '.')

# Windows SDK tools (newest installed version)
$kit = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\10.*\x64\makeappx.exe" |
  Sort-Object FullName -Descending | Select-Object -First 1
if (-not $kit) { throw "Windows SDK (makeappx.exe) not found" }
$makeappx = $kit.FullName
$signtool = Join-Path $kit.DirectoryName "signtool.exe"

# certificate
$pfx = Join-Path $dist "msix-signing.pfx"
if ($env:MSIX_PFX_BASE64) {
  [IO.File]::WriteAllBytes($pfx, [Convert]::FromBase64String($env:MSIX_PFX_BASE64))
  $password = $env:MSIX_PFX_PASSWORD
  $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2($pfx, $password)
} else {
  Write-Warning "MSIX_PFX_BASE64 not set: signing with a temporary self-signed certificate"
  $password = [Guid]::NewGuid().ToString()
  $cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject "CN=MeshDisk" `
    -CertStoreLocation Cert:\CurrentUser\My -KeyUsage DigitalSignature `
    -TextExtension @("2.5.29.37={text}1.3.6.1.5.5.7.3.3", "2.5.29.19={text}") -NotAfter (Get-Date).AddYears(1)
  Export-PfxCertificate -Cert $cert -FilePath $pfx `
    -Password (ConvertTo-SecureString $password -AsPlainText -Force) | Out-Null
}
$publisher = $cert.Subject

# layout: program files, licenses, logos, manifest
Remove-Item -Recurse -Force $layout -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force (Join-Path $layout "assets") | Out-Null
Copy-Item (Join-Path $dist "app\MeshDisk.exe"), (Join-Path $dist "app\syncthing.exe") $layout
Copy-Item (Join-Path $root "LICENSE") (Join-Path $layout "LICENSE.txt")
Copy-Item (Join-Path $root "installer\THIRD_PARTY.txt"), (Join-Path $root "third_party\syncthing-LICENSE.txt") $layout
Copy-Item (Join-Path $PSScriptRoot "assets\*.png") (Join-Path $layout "assets")
$manifest = (Get-Content -Raw -Encoding UTF8 (Join-Path $PSScriptRoot "AppxManifest.xml")).
  Replace("__VERSION__", $msixVersion).Replace("__PUBLISHER__", [Security.SecurityElement]::Escape($publisher))
[IO.File]::WriteAllText((Join-Path $layout "AppxManifest.xml"), $manifest, (New-Object Text.UTF8Encoding($false)))

$msix = Join-Path $dist "MeshDisk.msix"
Remove-Item $msix -ErrorAction SilentlyContinue
& $makeappx pack /o /d $layout /p $msix
if ($LASTEXITCODE -ne 0) { throw "makeappx failed" }
& $signtool sign /fd SHA256 /f $pfx /p $password /tr http://timestamp.digicert.com /td SHA256 $msix
if ($LASTEXITCODE -ne 0) { throw "signtool failed" }
[IO.File]::WriteAllBytes((Join-Path $dist "MeshDisk.cer"), $cert.Export("Cert"))
Remove-Item $pfx
Write-Host "MeshDisk.msix $msixVersion, publisher $publisher"

# codesign.ps1 - Authenticode-signs the Windows client (delivery plan 2.9).
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File codesign.ps1 -File ServerPanel.exe [-Thumbprint <sha1>] [-Pfx cert.pfx]
#
# -Pfx (or SERVER_PANEL_SIGN_PFX) signs with a purchased certificate kept as a
# .pfx file; its password is read from SERVER_PANEL_SIGN_PFX_PASSWORD. The
# certificate is loaded for this run only and not added to any store.
#
# Uses the code-signing certificate named by -Thumbprint (or
# SERVER_PANEL_SIGN_THUMBPRINT), else the build machine's own certificate
# "CN=Server Panel Code Signing (self-signed)" in Cert:\CurrentUser\My, which
# is created on first use with a key that cannot be exported. A self-signed
# certificate proves which build machine signed the file but does not satisfy
# SmartScreen; replace it with a purchased certificate by passing its
# thumbprint. Nothing is added to any trusted store. The public certificate is
# written next to the signed file (ServerPanel-codesign.cer, or -CertOut) for test machines
# that choose to trust it.
param(
    [Parameter(Mandatory = $true)][string]$File,
    [string]$Thumbprint = $env:SERVER_PANEL_SIGN_THUMBPRINT,
    [string]$Pfx = $env:SERVER_PANEL_SIGN_PFX,
    [string]$CertOut = "",
    [string]$TimestampServer = $(if ($env:SERVER_PANEL_SIGN_TIMESTAMP) { $env:SERVER_PANEL_SIGN_TIMESTAMP } else { "http://timestamp.digicert.com" })
)
$ErrorActionPreference = "Stop"
$subject = "CN=Server Panel Code Signing (self-signed)"

if (-not (Test-Path -LiteralPath $File)) { throw "no such file: $File" }
$File = (Resolve-Path -LiteralPath $File).Path

if ($Pfx) {
    if (-not (Test-Path -LiteralPath $Pfx)) { throw "no such .pfx file: $Pfx" }
    $flags = [System.Security.Cryptography.X509Certificates.X509KeyStorageFlags]::UserKeySet
    $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2((Resolve-Path -LiteralPath $Pfx).Path, $env:SERVER_PANEL_SIGN_PFX_PASSWORD, $flags)
    if (-not $cert.HasPrivateKey) { throw "the .pfx file has no private key" }
} elseif ($Thumbprint) {
    $cert = Get-ChildItem Cert:\CurrentUser\My -CodeSigningCert | Where-Object { $_.Thumbprint -eq $Thumbprint } | Select-Object -First 1
    if (-not $cert) { throw "no code-signing certificate with thumbprint $Thumbprint in Cert:\CurrentUser\My" }
} else {
    $cert = Get-ChildItem Cert:\CurrentUser\My -CodeSigningCert | Where-Object { $_.Subject -eq $subject -and $_.NotAfter -gt (Get-Date).AddDays(30) -and $_.HasPrivateKey } | Sort-Object NotAfter -Descending | Select-Object -First 1
    if (-not $cert) {
        Write-Host "creating the self-signed code-signing certificate ($subject)"
        $cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject $subject -CertStoreLocation Cert:\CurrentUser\My `
            -KeyAlgorithm RSA -KeyLength 3072 -HashAlgorithm SHA256 -KeyExportPolicy NonExportable -NotAfter (Get-Date).AddYears(5)
    }
}

$result = $null
if ($TimestampServer -and $TimestampServer -ne "none") {
    try {
        $result = Set-AuthenticodeSignature -LiteralPath $File -Certificate $cert -HashAlgorithm SHA256 -TimestampServer $TimestampServer
    } catch {
        $result = $null
    }
    if (-not $result -or -not $result.SignerCertificate) {
        Write-Warning "timestamp server $TimestampServer did not answer; signing without a timestamp (the signature then ends with the certificate)"
        $result = $null
    }
}
if (-not $result) {
    $result = Set-AuthenticodeSignature -LiteralPath $File -Certificate $cert -HashAlgorithm SHA256
}

# An untrusted (self-signed) root reads as UnknownError; what matters is that
# the file carries an intact signature by this certificate.
$check = Get-AuthenticodeSignature -LiteralPath $File
if (-not $check.SignerCertificate -or $check.SignerCertificate.Thumbprint -ne $cert.Thumbprint -or $check.Status -eq "HashMismatch" -or $check.Status -eq "NotSigned") {
    throw "signing $File failed: $($check.Status) $($check.StatusMessage)"
}
$cer = if ($CertOut) { $CertOut } else { Join-Path (Split-Path -Parent $File) "ServerPanel-codesign.cer" }
[System.IO.File]::WriteAllBytes($cer, $cert.Export([System.Security.Cryptography.X509Certificates.X509ContentType]::Cert))
Write-Host "signed $(Split-Path -Leaf $File) with $($cert.Subject) ($($cert.Thumbprint)), status $($check.Status)"

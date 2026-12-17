param([string]$Bin, [string]$Target, [string]$SigningThumbprint)
$ErrorActionPreference = 'Stop'
$kits = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\bin'
$sdk = Get-ChildItem -Path "$kits\*\x64\makeappx.exe" |
    Where-Object {Test-Path -LiteralPath (Join-Path $_.DirectoryName 'mt.exe')} |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
if (!$sdk) {throw 'Windows SDK x64 tools mt.exe and makeappx.exe are required.'}
$manifest = [xml](Get-Content -LiteralPath "$PSScriptRoot\AppxManifest.xml" -Raw -Encoding UTF8)
$binding = ([xml](Get-Content -LiteralPath "$PSScriptRoot\identity.manifest" -Raw -Encoding UTF8)).assembly.msix
$app = $manifest.Package.Applications.Application
$version = $manifest.Package.Identity.Version
$name = "FoldArcMenu-$version"
$expected = (Get-Content -LiteralPath "$PSScriptRoot\..\..\..\rust\app\Cargo.toml" | Select-String '^version = "([^"]+)"$').Matches.Groups[1].Value.Replace('-rust.','.')
if ($expected -cne $version -or $manifest.SelectSingleNode("//*[local-name()='Class']").Path -cne "$name.dll" -or
    $app.Executable -cne "$name.exe" -or $app.Id -cne $binding.applicationId -or
    $manifest.Package.Identity.Name -cne $binding.packageName -or $manifest.Package.Identity.Publisher -cne $binding.publisher) {
    throw 'Explorer activation target, version and identity must agree.'
}
Copy-Item -LiteralPath "$Target\release\foldarc_winmenu.dll" -Destination "$Bin\$name.dll"
Copy-Item -LiteralPath "$Target\release\foldarc-identity.exe" -Destination "$Bin\$name.exe"
Copy-Item -LiteralPath "$Target\release\foldarc_zippreview.dll" -Destination "$Bin\FoldArcPreview-$version.dll"
$staging = (New-Item -ItemType Directory -Path (Join-Path $Target ("identity-" + [guid]::NewGuid()))).FullName
$identity = Join-Path $staging 'identity.manifest'
$payload = (New-Item -ItemType Directory -Path (Join-Path $staging 'payload')).FullName
try {
    $assembly = [xml](Get-Content -LiteralPath "$PSScriptRoot\identity.manifest" -Raw -Encoding UTF8)
    if ($SigningThumbprint) {
        if ($SigningThumbprint -notmatch '^[0-9a-fA-F]{40}$') { throw 'Specify one certificate thumbprint.' }
        $cert = Get-Item -LiteralPath "Cert:\CurrentUser\My\$SigningThumbprint"
        if (!$cert.HasPrivateKey -or !$cert.Subject) { throw 'A signing key is required.' }
        # The signed package and its external activation executable must share the same publisher.
        $manifest.Package.Identity.SetAttribute('Publisher', $cert.Subject)
        $assembly.assembly.msix.SetAttribute('publisher', $cert.Subject)
    }
    $assembly.Save($identity)
    $manifest.Save((Join-Path $payload 'AppxManifest.xml'))
    Copy-Item -LiteralPath "$PSScriptRoot\..\..\ui\assets\foldarc.png" -Destination $payload
    & (Join-Path $sdk.DirectoryName 'mt.exe') -nologo -manifest $identity "-outputresource:$Bin\$name.exe;#1"
    if ($LASTEXITCODE) { throw 'Explorer identity binding failed.' }
    & $sdk.FullName pack /o /nv /d $payload /p "$Bin\$name.msix"
    if ($LASTEXITCODE) { throw 'Explorer identity package build failed.' }
    if ($SigningThumbprint) {
        $sign = Join-Path $sdk.DirectoryName 'signtool.exe'
        # ExternalLocation payloads are not covered by the MSIX signature.
        foreach ($file in @("$name.dll", "$name.exe", "$name.msix")) {
            $path = Join-Path $Bin $file
            & $sign sign /sha1 $SigningThumbprint /fd SHA256 $path
            if ($LASTEXITCODE) { throw "Could not sign $file." }
            & $sign verify /pa $path
            if ($LASTEXITCODE) { throw "Signature verification failed for $file." }
        }
    }
} finally {
    Remove-Item -LiteralPath $identity,"$payload\AppxManifest.xml","$payload\foldarc.png" -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $payload -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $staging -ErrorAction SilentlyContinue
}

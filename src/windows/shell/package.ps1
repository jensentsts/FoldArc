param([string]$Bin, [string]$Target)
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
& (Join-Path $sdk.DirectoryName 'mt.exe') -nologo -manifest "$PSScriptRoot\identity.manifest" "-outputresource:$Bin\$name.exe;#1"
if ($LASTEXITCODE) { throw 'Explorer identity binding failed.' }
$staging = (New-Item -ItemType Directory -Path (Join-Path $Target ("identity-" + [guid]::NewGuid()))).FullName
try {
    Copy-Item -LiteralPath "$PSScriptRoot\AppxManifest.xml","$PSScriptRoot\..\..\ui\assets\foldarc.png" -Destination $staging
    # DLL and EXE are activated through ExternalLocation, outside the sparse MSIX.
    & $sdk.FullName pack /o /nv /d $staging /p "$Bin\$name.msix"
    if ($LASTEXITCODE) { throw 'Explorer identity package build failed.' }
} finally {
    Remove-Item -LiteralPath "$staging\AppxManifest.xml","$staging\foldarc.png" -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $staging -ErrorAction SilentlyContinue
}

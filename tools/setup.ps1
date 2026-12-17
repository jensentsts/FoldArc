[CmdletBinding()]
param(
    [string]$Payload = (Join-Path $PSScriptRoot '..\dist\FoldArc'),
    [string]$Output = (Join-Path $PSScriptRoot '..\dist'),
    [string]$Compiler
)
$ErrorActionPreference = 'Stop'
if (!$Compiler) {
    $Compiler = @(
        (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe')
        (Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Inno Setup 6\ISCC.exe')
        (Get-Command ISCC.exe -ErrorAction SilentlyContinue).Source
    ) | Where-Object { $_ -and (Test-Path -LiteralPath $_ -PathType Leaf) } | Select-Object -First 1
}
if (!$Compiler) { throw 'Provide the path to the Inno Setup 6 compiler with -Compiler.' }
$Payload = (Resolve-Path -LiteralPath $Payload).Path
$Output = (New-Item -ItemType Directory -Path $Output -Force).FullName
$version = (Get-Item -LiteralPath "$Payload\FoldArc.exe").VersionInfo.ProductVersion
if ($version -notmatch '^\d+\.\d+\.\d+$' -or
    $version -ne (Get-Content -LiteralPath "$PSScriptRoot\..\rust\app\Cargo.toml" | Select-String '^version = "([^"]+)"$').Matches.Groups[1].Value) {
    throw 'Build the current FoldArc Rust application before packaging.'
}
& $Compiler "/DVersion=$version" "/DPayload=$Payload" "/O$Output" "$PSScriptRoot\setup.iss"
if ($LASTEXITCODE) { throw 'Failed to compile the installer.' }
$setup = Get-Item -LiteralPath "$Output\FoldArc-Rust-$version-windows-x64-setup.exe"
if ($setup.VersionInfo.ProductVersion.Trim() -ne "$version.0") { throw 'Incorrect installer version.' }
Write-Output $setup.FullName

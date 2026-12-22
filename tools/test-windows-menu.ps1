# This test exercises the real per-user package catalog on a disposable runner.
$ErrorActionPreference = 'Stop'
if ($env:FOLDARC_RUNNER -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') {
    throw 'A disposable GitHub Windows runner is required.'
}
$identity = 'FoldArc.Rust.Explorer'
if (Get-AppxPackage -Name $identity) { throw 'Expected a clean account' }
$version = (Get-Content Cargo.toml | Select-String '^version = "([^"]+)"$').Matches.Groups[1].Value
$prefix = Join-Path $env:GITHUB_WORKSPACE "dist\FoldArc-Rust-$version-windows-x64"
$root = Join-Path $env:RUNNER_TEMP 'FoldArc menu check'
$install = Join-Path $root 'Installed copy'
$portable = Join-Path $root 'Portable copy'
$flags = '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART'
$setupArgs = "$flags /DIR=""$install"""
Expand-Archive -LiteralPath "$prefix.zip" -DestinationPath $portable
$installedExe = Join-Path $install 'FoldArc.exe'
$portableExe = Join-Path $portable 'FoldArc\FoldArc.exe'

function Invoke-FoldArcCheck([string]$File, [string]$Arguments) {
    $stderr = Join-Path $root 'command-error.txt'
    $p = Start-Process -FilePath $File -ArgumentList $Arguments -WindowStyle Hidden -Wait -PassThru -RedirectStandardError $stderr
    if ($p.ExitCode) {
        Get-Content -LiteralPath $stderr -Encoding UTF8
        throw "$File $Arguments exited with $($p.ExitCode)"
    }
}
function Test-FoldArcIdentity {
    $pkg = Get-AppxPackage -Name $identity
    if (!$pkg -or [version]$pkg.Version -ne [version]"$version.0" -or $pkg.Status -ne 'Ok') {
        throw 'Wrong or missing Windows 11 registration'
    }
    $doc = Get-AppxPackageManifest -Package $pkg.PackageFullName
    $verbs = $doc.SelectNodes("//*[local-name()='Verb' and @Clsid='72917442-e5d7-464b-ab4b-16f2ef7bd540']")
    if ($verbs.Count -ne 2 -or ( ($verbs | ForEach-Object { $_.ParentNode.Type } | Sort-Object) -join ',' ) -ne '*,Directory') {
        throw 'File and directory commands must both be registered'
    }
    Write-Output "Verified $($pkg.PackageFullName) file and directory verbs"
}
function Test-FoldArcRemoved {
    if (Get-AppxPackage -Name $identity) { throw 'Unexpected menu registration' }
}
function Test-FoldArcCommands([string]$Exe) {
    $env:FOLDARC_REGISTERED_EXE = $Exe
    cargo test --locked -p foldarc-winmenu --lib registered_surrogate -- --ignored --nocapture
    if ($LASTEXITCODE) { throw 'Modern IExplorerCommand activation failed' }
}

Invoke-FoldArcCheck "$prefix-setup.exe" $setupArgs
Test-FoldArcRemoved
try {
    Invoke-FoldArcCheck "$prefix-setup.exe" "$setupArgs /TASKS=win11menu"
    Test-FoldArcIdentity
    # Another directory cannot move or remove the installed copy's menu.
    Invoke-FoldArcCheck $portableExe '--refresh-modern-menu'
    Test-FoldArcCommands $installedExe
} finally {
    Invoke-FoldArcCheck "$install\unins000.exe" $flags
}
Test-FoldArcRemoved
try {
    Invoke-FoldArcCheck $portableExe '--register-modern-menu'
    Test-FoldArcIdentity
    Test-FoldArcCommands $portableExe
} finally {
    Invoke-FoldArcCheck $portableExe '--unregister-modern-menu'
}
Test-FoldArcRemoved

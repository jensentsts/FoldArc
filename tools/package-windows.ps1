# Installer tests modify the runner's current user registration.
$ErrorActionPreference = 'Stop'
if ($env:FOLDARC_RUNNER -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') {
    throw 'Installer tests require a clean GitHub-hosted Windows runner.'
}
$vs = & "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (!$vs) { throw 'Missing MSVC' }
Import-Module "$vs\Common7\Tools\Microsoft.VisualStudio.DevShell.dll"
Enter-VsDevShell -VsInstallPath $vs -SkipAutomaticLocation -DevCmdArguments '-arch=amd64 -host_arch=amd64'
Set-Location -LiteralPath $env:GITHUB_WORKSPACE
$env:PATH += ";$vs\Common7\IDE\CommonExtensions\Microsoft\CMake\Ninja"
$env:CC = $env:CXX = 'cl'
$compiler = Get-ChildItem -Path "${env:ProgramFiles(x86)}\Inno Setup *\ISCC.exe" | Select-Object -Last 1
if (!$compiler) {
    choco install innosetup --yes --no-progress
    if ($LASTEXITCODE) { throw 'Inno Setup installation failed' }
    $compiler = Get-ChildItem -Path "${env:ProgramFiles(x86)}\Inno Setup *\ISCC.exe" | Select-Object -Last 1
}
if (!$compiler) { throw 'Missing Inno Setup' }

./build.ps1 -CoreUiSource deps/core-ui -QuickJsSource deps/quickjs
$payload = (Resolve-Path -LiteralPath dist/FoldArc).Path
foreach ($notice in 'LICENSE', 'THIRD_PARTY.txt') {
    $copy = Join-Path $payload $notice
    if ((Get-FileHash -LiteralPath $copy).Hash -ne (Get-FileHash -LiteralPath $notice).Hash) {
        throw "License mismatch in $copy"
    }
}
$historyCheck = Join-Path $env:RUNNER_TEMP 'release-history'
$previousCheck = $env:FOLDARC_SMOKE_HISTORY_ONLY
try {
    $env:FOLDARC_SMOKE_HISTORY_ONLY = '1'
    $proc = Start-Process -FilePath "$payload\FoldArc.exe" -ArgumentList "--check-ui ""$historyCheck""" -WindowStyle Hidden -Wait -PassThru
    if ($proc.ExitCode -or (Get-Content -LiteralPath "$historyCheck\result.txt" -Raw) -ne 'ok') {
        throw 'Could not open the embedded release history.'
    }
} finally {
    $env:FOLDARC_SMOKE_HISTORY_ONLY = $previousCheck
}
./tools/setup.ps1 -Compiler $compiler.FullName -Payload $payload
$version = (Get-Item -LiteralPath "$payload\FoldArc.exe").VersionInfo.ProductVersion
$prefix = "$env:GITHUB_WORKSPACE\dist\FoldArc-Rust-$version-windows-x64"
[IO.Compression.ZipFile]::CreateFromDirectory($payload, "$prefix.zip", [IO.Compression.CompressionLevel]::Optimal, $true)
$unpacked = Join-Path $env:RUNNER_TEMP 'FoldArc portable'
Expand-Archive -LiteralPath "$prefix.zip" -DestinationPath $unpacked
$files = Get-ChildItem -LiteralPath $payload -File
function Test-FoldArcPayload([string]$Directory) {
    foreach ($file in $files) {
        $copy = Join-Path $Directory $file.Name
        if ((Get-FileHash -LiteralPath $copy).Hash -ne (Get-FileHash -LiteralPath $file.FullName).Hash) {
            throw "Payload mismatch in $copy"
        }
    }
    & "$Directory\foldarc-cli.exe" list rust --json | Out-Null
    if ($LASTEXITCODE) { throw 'Cannot list the workspace' }
}
Test-FoldArcPayload "$unpacked\FoldArc"
foreach ($language in 'zh','en','ja') {
    $install = Join-Path $env:RUNNER_TEMP "FoldArc Rust $language"
    $flags = '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART'
    $proc = Start-Process -FilePath "$prefix-setup.exe" -ArgumentList "$flags /LANG=$language /DIR=""$install""" -WindowStyle Hidden -Wait -PassThru
    if ($proc.ExitCode) { throw "Installation failed ($language)" }
    Test-FoldArcPayload $install
    $proc = Start-Process -FilePath "$install\unins000.exe" -ArgumentList $flags -WindowStyle Hidden -Wait -PassThru
    if ($proc.ExitCode -or (Test-Path -LiteralPath "$install\FoldArc.exe")) { throw "Uninstall failed ($language)" }
}

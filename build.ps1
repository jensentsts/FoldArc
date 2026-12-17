[CmdletBinding()]
param(
    [string]$CoreUiDll,
    [string]$CoreUiSource,
    [string]$QuickJsSource,
    [string]$OutDir = (Join-Path $PSScriptRoot 'dist/FoldArc'),
    [string]$MenuSigningThumbprint,
    [switch]$Offline
)
$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    if (!$CoreUiDll) {
        if (!$CoreUiSource -or !$QuickJsSource) { throw 'Specify -CoreUiDll or -CoreUiSource and -QuickJsSource. See README.md.' }
        $build = Join-Path $PSScriptRoot 'target/core-ui'
        $include = (Resolve-Path 'src/windows/theme.cmake').Path.Replace('\','/')
        $qjs = (Resolve-Path -LiteralPath $QuickJsSource).Path.Replace('\','/')
        & cmake -S $CoreUiSource -B $build -G Ninja "-DCMAKE_PROJECT_core-ui-project_INCLUDE:FILEPATH=$include" "-DUI_CORE_MSVC_STATIC_CRT=ON" "-DUI_CORE_BUILD_STATIC_ARCHIVE=OFF" "-DFETCHCONTENT_SOURCE_DIR_QUICKJS:PATH=$qjs" "-DCMAKE_BUILD_TYPE=Release"
        if ($LASTEXITCODE) { throw 'Core UI configuration failed.' }
        & cmake --build $build --target core-ui --parallel 4
        if ($LASTEXITCODE) { throw 'Core UI build failed.' }
        $CoreUiDll = Join-Path $build 'core-ui.dll'
    }
    $renderer = (Resolve-Path -LiteralPath $CoreUiDll).Path
    $options = @('build','--workspace','--locked','--release')
    if ($Offline) { $options += '--offline' }
    & cargo @options
    if ($LASTEXITCODE) { throw 'Rust build failed.' }
    $target = (cargo metadata --format-version 1 --locked --no-deps | ConvertFrom-Json).target_directory
    if ($LASTEXITCODE -or !$target) { throw 'Unable to locate the Cargo target directory.' }
    if (Test-Path -LiteralPath $OutDir) { throw 'Select a new output directory to avoid mixing versions.' }
    $output = (New-Item -ItemType Directory -Path $OutDir).FullName
    Copy-Item -LiteralPath (Join-Path $target 'release/foldarc.exe') -Destination (Join-Path $output 'FoldArc.exe')
    Copy-Item -LiteralPath (Join-Path $target 'release/foldarc-cli.exe') -Destination $output
    Copy-Item -LiteralPath $renderer -Destination (Join-Path $output 'core-ui.dll')
    Copy-Item -LiteralPath 'LICENSE','THIRD_PARTY.txt','README.md' -Destination $output
    & "$PSScriptRoot/src/windows/shell/package.ps1" -Bin $output -Target $target -SigningThumbprint $MenuSigningThumbprint
    Write-Output $output
} finally {
    Pop-Location
}

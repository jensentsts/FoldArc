param([switch]$ReleaseAll)
$ErrorActionPreference = "Stop"
Set-Location -LiteralPath $PSScriptRoot
$parent = Split-Path -Parent $PSScriptRoot
$tools = Join-Path $parent ".tools"
if (Test-Path "$tools\go\bin\go.exe") {
    $env:PATH = "$tools\go\bin;$env:PATH"
    $env:GOPATH = "$tools\gopath"
    $env:GOCACHE = "$tools\gocache"
}
$tempDir = New-Item -Type Directory -Force "$tools\tmp"
$env:GOTMPDIR = $tempDir.FullName
$env:CGO_ENABLED = "0"
$env:PYTHONUTF8 = "1"
$ui = "$parent\core-ui"
$build = "$parent\build-staticcrt"
$qjs = "$parent\build-release\_deps\quickjs-src"
$bin = "$parent\build-foldarc\windows-amd64"
function Invoke-CheckedProcess {
    param([string]$Program,[string[]]$Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program exited $LASTEXITCODE" }
}
function Initialize-BuildDependency {
    param([string]$Directory, [string]$Repository, [string]$Tag, [string]$Revision)
    if (!(Test-Path -LiteralPath $Directory)) {
        Invoke-CheckedProcess git @("clone", "--depth", "1", "--branch", $Tag, $Repository, $Directory)
    }
    if (!(Test-Path -LiteralPath "$Directory\CMakeLists.txt")) {
        throw "Expected $Repository at $Directory. Existing files have been left intact."
    }
    if (Test-Path -LiteralPath "$Directory\.git") {
        $actual = & git -C $Directory rev-parse HEAD
        if ($LASTEXITCODE -ne 0 -or $actual -ne $Revision) {
            throw "Expected $Repository at $Revision in $Directory. Existing checkout has been left intact."
        }
    }
}
# Use an x64 Native Tools shell with CMake and Ninja on PATH for the first build.
Initialize-BuildDependency $ui "https://github.com/ghboke/core-ui.git" "v1.9.0" "1840d689b51a32d392dbf06b8d594aef96696a80"
Initialize-BuildDependency $qjs "https://github.com/quickjs-ng/quickjs.git" "v0.14.0" "3c051980ab7e783dfbfb1c70c014ce5e05ecf24c"
$theme = Join-Path $PSScriptRoot "src\windows\theme.cmake"
$runtime = Get-Item -LiteralPath "$build\core-ui.dll" -ErrorAction SilentlyContinue
$runtimeInputs = Get-ChildItem -LiteralPath "$PSScriptRoot\src\windows" -File | Where-Object { $_.Extension -in '.h', '.cpp', '.cmake', '.patch' }
if (!$runtime -or ($runtimeInputs | Where-Object { $_.LastWriteTimeUtc -gt $runtime.LastWriteTimeUtc })) {
    Invoke-CheckedProcess cmake @("-S",$ui,"-B",$build,"-G","Ninja","-DCMAKE_PROJECT_core-ui-project_INCLUDE:FILEPATH=$theme","-DUI_CORE_MSVC_STATIC_CRT=ON","-DUI_CORE_BUILD_STATIC_ARCHIVE=OFF","-DFETCHCONTENT_SOURCE_DIR_QUICKJS:PATH=$qjs","-DCMAKE_BUILD_TYPE=Release","-DCMAKE_TRY_COMPILE_CONFIGURATION=Release")
    Invoke-CheckedProcess cmake @("--build",$build,"--target","core-ui","foldarc-style-test","-j","5")
}
if (Test-Path -LiteralPath "$build\foldarc-style-test.exe") {
    Invoke-CheckedProcess "$build\foldarc-style-test.exe" @("src/ui/main.uix")
}
Invoke-CheckedProcess go @("test","-count=1","./...")
Invoke-CheckedProcess go @("vet","./...")
New-Item -Type Directory -Force $bin | Out-Null
Copy-Item -LiteralPath "$build\core-ui.dll" -Destination $bin
& "$PSScriptRoot\src\windows\shell\build.ps1" -Bin $bin
if ($ReleaseAll) {
    Invoke-CheckedProcess python @("tools/release.py")
} else {
    Invoke-CheckedProcess go @("build","-trimpath","-buildvcs=false","-ldflags","-s -w -H=windowsgui","-o","$bin\FoldArc.exe","./src/foldarc")
    Invoke-CheckedProcess mt.exe @("-nologo","-manifest","src\windows\shell\FoldArc.manifest","-outputresource:$bin\FoldArc.exe;#1")
}
Copy-Item -LiteralPath "$PSScriptRoot\LICENSE", "$PSScriptRoot\THIRD_PARTY.txt" -Destination $bin
Write-Output "$bin\FoldArc.exe"

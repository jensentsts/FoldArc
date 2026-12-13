param([Parameter(Mandatory=$true)][string]$Bin)
$ErrorActionPreference = "Stop"
$work = Join-Path (Split-Path -Parent $Bin) 'shell-build'
$package = Join-Path $work 'identity'
New-Item -ItemType Directory -Force $package,$Bin | Out-Null
$flags = @('/nologo','/utf-8','/std:c++17','/O1','/EHsc','/MT','/DUNICODE','/D_UNICODE')
$libs = @('shell32.lib','shlwapi.lib','ole32.lib','uuid.lib','user32.lib','gdi32.lib')
& cl.exe @flags /LD "/Fo$work\shell.obj" "/Fe$Bin\FoldArcShell.dll" "$PSScriptRoot\FoldArcShell.cpp" /link /EXPORT:DllGetClassObject /EXPORT:DllCanUnloadNow "/IMPLIB:$work\shell.lib" @libs
if ($LASTEXITCODE) {throw 'Explorer extension build failed'}
Copy-Item -LiteralPath "$PSScriptRoot\AppxManifest.xml","$PSScriptRoot\..\..\assets\foldarc.png" -Destination $package
# Sparse packages reference the EXE and DLL under ExternalLocation.
# /nv skips the local payload check. XML schema validation still runs.
& makeappx.exe pack /o /nv /d $package /p "$Bin\FoldArcShell.msix"
if ($LASTEXITCODE) {throw 'Explorer identity package build failed'}
& cl.exe @flags "/Fo$work\probe.obj" "/Fe$work\probe.exe" "$PSScriptRoot\probe.cpp" /link @libs
if ($LASTEXITCODE) {throw 'Shell probe build failed'}
Compress-Archive -LiteralPath "$PSScriptRoot\AppxManifest.xml" -DestinationPath "$work\test.zip" -Force
& "$work\probe.exe" "$Bin\FoldArcShell.dll" "$work\test.zip" "$work\probe.exe"
if ($LASTEXITCODE) {throw 'Shell contracts failed'}

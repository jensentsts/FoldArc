param([Parameter(Mandatory=$true)][string]$Bin)
$ErrorActionPreference = "Stop"
$work = Join-Path (Split-Path -Parent $Bin) 'shell-build'
$package = Join-Path $work 'identity'
New-Item -ItemType Directory -Force $package,$Bin | Out-Null
$manifest = [xml](Get-Content -LiteralPath "$PSScriptRoot\AppxManifest.xml" -Raw -Encoding UTF8)
$version = ([version]$manifest.Package.Identity.Version).ToString(3)
$component = "FoldArcShell-$version"
if ($manifest.SelectSingleNode("//*[local-name()='Class']").Path -ne "$component.dll") {
    throw 'The identity package must reference the matching versioned Explorer DLL'
}
$app = $manifest.Package.Applications.Application
$binding = ([xml](Get-Content -LiteralPath "$PSScriptRoot\identity.manifest" -Raw -Encoding UTF8)).assembly.msix
if ($app.Executable -cne "$component.exe" -or $app.Id -cne $binding.applicationId -or
    $manifest.Package.Identity.Name -cne $binding.packageName -or $manifest.Package.Identity.Publisher -cne $binding.publisher) {
    throw 'Explorer activation target and package identity differ'
}
$flags = @('/nologo','/utf-8','/std:c++17','/O1','/EHsc','/MT','/DUNICODE','/D_UNICODE')
$libs = @('shell32.lib','shlwapi.lib','ole32.lib','uuid.lib','user32.lib','gdi32.lib','propsys.lib')
& cl.exe @flags /LD "/Fo$work\shell.obj" "/Fe$Bin\$component.dll" "$PSScriptRoot\FoldArcShell.cpp" /link /EXPORT:DllGetClassObject /EXPORT:DllCanUnloadNow "/IMPLIB:$work\shell.lib" @libs
if ($LASTEXITCODE) {throw 'Explorer extension build failed'}
& cl.exe @flags "/Fo$work\identity.obj" "/Fe$Bin\$component.exe" "$PSScriptRoot\identity.cpp" /link /SUBSYSTEM:WINDOWS /MANIFEST:NO
if ($LASTEXITCODE) {throw 'Explorer activation target build failed'}
& mt.exe -nologo -manifest "$PSScriptRoot\identity.manifest" "-outputresource:$Bin\$component.exe;#1"
if ($LASTEXITCODE) {throw 'Explorer identity binding failed'}
Copy-Item -LiteralPath "$PSScriptRoot\AppxManifest.xml","$PSScriptRoot\..\..\ui\assets\foldarc.png" -Destination $package
# Sparse packages reference the EXE and DLL under ExternalLocation.
# /nv skips the local payload check. XML schema validation still runs.
& makeappx.exe pack /o /nv /d $package /p "$Bin\$component.msix"
if ($LASTEXITCODE) {throw 'Explorer identity package build failed'}
& cl.exe @flags "/Fo$work\probe.obj" "/Fe$work\probe.exe" "$PSScriptRoot\probe.cpp" /link @libs
if ($LASTEXITCODE) {throw 'Shell probe build failed'}
# Make the shell display name differ from the on-disk parent of both inputs.
$fixture = New-Item -ItemType Directory -Force "$work\Downloads"
Set-Content -LiteralPath "$fixture\desktop.ini" -Value @('[.ShellClassInfo]', 'LocalizedResourceName=Localized') -Encoding Unicode
$fixture.Attributes = $fixture.Attributes -bor [IO.FileAttributes]::ReadOnly
Compress-Archive -LiteralPath $package -DestinationPath "$fixture\test.zip" -Force
& "$work\probe.exe" "$Bin\$component.dll" "$fixture\test.zip" "$fixture\desktop.ini"
if ($LASTEXITCODE) {throw 'Shell contracts failed'}

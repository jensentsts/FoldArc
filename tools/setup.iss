#ifndef Version
  #define Version "1.0.0"
#endif
[Setup]
AppId=FoldArc.Desktop
AppName=FoldArc
AppVersion={#Version}
AppPublisher=FoldArc contributors
AppPublisherURL=https://github.com/jensentsts/FoldArc
AppSupportURL=https://github.com/jensentsts/FoldArc/issues
DefaultDirName={localappdata}\Programs\FoldArc
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.16299
OutputDir=..\..\releases
OutputBaseFilename=FoldArc-{#Version}-windows-x64-setup
SetupIconFile=..\assets\foldarc.ico
UninstallDisplayIcon={app}\FoldArc.exe
Compression=lzma2/fast
SolidCompression=yes
WizardStyle=modern
ChangesAssociations=yes
CloseApplications=yes
RestartApplications=no
[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
#if FileExists(AddBackslash(CompilerPath) + "Languages\Japanese.isl")
Name: "ja"; MessagesFile: "compiler:Languages\Japanese.isl"
#endif
#if FileExists(AddBackslash(CompilerPath) + "Languages\ChineseSimplified.isl")
Name: "zh"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"
#endif
[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked
[Files]
Source: "..\..\build-foldarc\windows-amd64\FoldArc.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\build-foldarc\windows-amd64\core-ui.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\THIRD_PARTY.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
[Icons]
Name: "{userprograms}\FoldArc"; Filename: "{app}\FoldArc.exe"
Name: "{userdesktop}\FoldArc"; Filename: "{app}\FoldArc.exe"; Tasks: desktopicon
[Registry]
Root: HKCU; Subkey: "Software\Classes\Applications\FoldArc.exe"; ValueType: string; ValueName: "FriendlyAppName"; ValueData: "FoldArc"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\Applications\FoldArc.exe\shell\open\command"; ValueType: string; ValueData: """{app}\FoldArc.exe"" ""%1"""
[Run]
Filename: "{app}\FoldArc.exe"; Description: "{cm:LaunchProgram,FoldArc}"; Flags: nowait postinstall skipifsilent

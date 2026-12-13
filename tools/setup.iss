#ifndef Version
  #define Version "1.3.2"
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
ShowLanguageDialog=yes
LanguageDetectionMethod=uilanguage
UsePreviousLanguage=no

[Languages]
; Required languages. Missing files must fail the build instead of silently dropping a language.
Name: "zh"; MessagesFile: "ChineseSimplified.isl"
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ja"; MessagesFile: "compiler:Languages\Japanese.isl"

[CustomMessages]
zh.ShellMenu=添加资源管理器右键菜单
en.ShellMenu=Add FoldArc to the File Explorer context menu
ja.ShellMenu=エクスプローラーの右クリックメニューに追加する
[Tasks]
Name: "shellmenu"; Description: "{cm:ShellMenu}"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked
[Files]
Source: "..\..\build-foldarc\windows-amd64\FoldArc.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\build-foldarc\windows-amd64\core-ui.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\THIRD_PARTY.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\build-foldarc\windows-amd64\FoldArcShell.dll"; DestDir: "{app}"; Flags: ignoreversion restartreplace uninsrestartdelete
Source: "..\..\build-foldarc\windows-amd64\FoldArcShell.msix"; DestDir: "{app}"; Flags: ignoreversion
[Icons]
Name: "{userprograms}\FoldArc"; Filename: "{app}\FoldArc.exe"
Name: "{userdesktop}\FoldArc"; Filename: "{app}\FoldArc.exe"; Tasks: desktopicon
[Registry]
Root: HKCU; Subkey: "Software\Classes\Applications\FoldArc.exe"; ValueType: string; ValueName: "FriendlyAppName"; ValueData: "FoldArc"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Classes\Applications\FoldArc.exe\shell\open\command"; ValueType: string; ValueData: """{app}\FoldArc.exe"" ""%1"""
[UninstallRun]
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-shell"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Shell"
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-archives"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Archive"
[Run]
Filename: "{app}\FoldArc.exe"; Parameters: "--register-shell"; Tasks: shellmenu; Flags: runhidden waituntilterminated
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-shell"; Tasks: not shellmenu; Flags: runhidden waituntilterminated
Filename: "{app}\FoldArc.exe"; Parameters: "--register-archives"; Flags: runhidden waituntilterminated
Filename: "{app}\FoldArc.exe"; Description: "{cm:LaunchProgram,FoldArc}"; Flags: nowait postinstall skipifsilent

[Code]
procedure InitializeWizard();
begin
  Log('FoldArc [' + ActiveLanguage + '] ' + SetupMessage(msgSetupAppTitle) +
      ' / ' + SetupMessage(msgSelectLanguageTitle) + ' / ' + SetupMessage(msgButtonInstall));
end;

procedure InitializeUninstallProgressForm();
begin
  Log('FoldArc [' + ActiveLanguage + '] ' + SetupMessage(msgUninstallAppTitle) +
      ' / ' + SetupMessage(msgConfirmUninstall));
end;

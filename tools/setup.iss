#ifndef Version
  #define Version "1.7.1"
#endif
[Setup]
AppId=FoldArc.Desktop
AppName=FoldArc
AppVersion={#Version}
VersionInfoVersion={#Version}.0
VersionInfoProductVersion={#Version}.0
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
SetupIconFile=..\src\ui\assets\foldarc.ico
Uninstallable=yes
UninstallDisplayName={cm:InstalledName}
UninstallDisplayIcon={app}\FoldArc.exe
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ChangesAssociations=yes
; Explorer can keep a context menu DLL mapped for the entire session.
; Never enlist it (or the archive editor) in Restart Manager shutdown.
CloseApplications=no
CloseApplicationsFilterExcludes=*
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
zh.InstalledName=叠卷 · FoldArc
en.InstalledName=FoldArc
ja.InstalledName=FoldArc
zh.FilesBusy=叠卷的程序文件正在使用。请先保存更改并退出叠卷，再重试。无需关闭资源管理器。
en.FilesBusy=FoldArc files are in use. Save your changes, exit FoldArc and try again. Leave File Explorer running.
ja.FilesBusy=FoldArc のファイルを使用中です。変更を保存し、FoldArc を終了してから再試行してください。エクスプローラーを閉じる必要はありません。
zh.OtherEdition=此目录已有另一版叠卷。请为两个版本选择不同的安装目录。
en.OtherEdition=This folder contains another edition of FoldArc. Choose a separate installation folder.
ja.OtherEdition=別のエディションの FoldArc があります。別のインストール先を選択してください。
[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked
[Files]
Source: "..\..\build-foldarc\windows-amd64\FoldArc.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\build-foldarc\windows-amd64\core-ui.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\THIRD_PARTY.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\CHANGELOG.md"; DestDir: "{app}"; Flags: ignoreversion
; Side-by-side menu payloads. Never replace a loaded DLL on upgrade or repair.
Source: "..\..\build-foldarc\windows-amd64\FoldArcShell-{#Version}.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist
Source: "..\..\build-foldarc\windows-amd64\FoldArcShell-{#Version}.exe"; DestDir: "{app}"; Flags: onlyifdoesntexist
Source: "..\..\build-foldarc\windows-amd64\FoldArcShell-{#Version}.msix"; DestDir: "{app}"; Flags: onlyifdoesntexist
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
; Menu registration is explicit in Settings. An upgrade must not resurrect
; a disabled menu, or silently remove and redeploy an existing identity.
Filename: "{app}\FoldArc.exe"; Parameters: "--register-archives"; Flags: runhidden waituntilterminated
Filename: "{app}\FoldArc.exe"; Description: "{cm:LaunchProgram,FoldArc}"; Flags: nowait postinstall skipifsilent

[Code]
function FileBusy(const Name: String): Boolean;
var
  Path: String;
  Stream: TFileStream;
begin
  Path := ExpandConstant('{app}\') + Name;
  Result := False;
  if not FileExists(Path) then Exit;
  try
    Stream := TFileStream.Create(Path, fmOpenReadWrite or fmShareExclusive);
    Stream.Free;
  except
    Log('FoldArc cannot update ' + Name + ': ' + GetExceptionMessage);
    Result := True;
  end;
end;

function AppFilesBusy(): Boolean;
begin
  Result := FileBusy('FoldArc.exe') or FileBusy('core-ui.dll');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if FileExists(ExpandConstant('{app}\foldarc-cli.exe')) then
    Result := CustomMessage('OtherEdition')
  else if AppFilesBusy() then
    Result := CustomMessage('FilesBusy');
end;

function InitializeUninstall(): Boolean;
begin
  Result := not AppFilesBusy();
  if not Result then
    SuppressibleMsgBox(CustomMessage('FilesBusy'), mbError, MB_OK, IDOK);
end;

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

#ifndef Payload
  #define Payload "..\dist\FoldArc"
#endif
#ifndef Version
  #error Pass the validated app version with tools/setup.ps1
#endif
[Setup]
AppId=FoldArc.Rust.Desktop
AppName=FoldArc Rust
AppVersion={#Version}
VersionInfoVersion={#Version}.0
VersionInfoProductVersion={#Version}.0
AppPublisher=FoldArc contributors
AppPublisherURL=https://github.com/jensentsts/FoldArc
AppSupportURL=https://github.com/jensentsts/FoldArc/issues
DefaultDirName={localappdata}\Programs\FoldArc Rust
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.16299
OutputDir=..\dist
OutputBaseFilename=FoldArc-Rust-{#Version}-windows-x64-setup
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
; Do not replay an old installer choice after the user removed the menu in Settings.
UsePreviousTasks=no

[Languages]
; Required languages. Missing files must fail the build instead of silently dropping a language.
Name: "zh"; MessagesFile: "ChineseSimplified.isl"
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ja"; MessagesFile: "compiler:Languages\Japanese.isl"

[CustomMessages]
zh.InstalledName=叠卷 · FoldArc Rust
en.InstalledName=FoldArc Rust
ja.InstalledName=FoldArc Rust
zh.FilesBusy=叠卷的程序文件正在使用。请先保存更改并退出叠卷，再重试。无需关闭资源管理器。
en.FilesBusy=FoldArc files are in use. Save your changes, exit FoldArc and try again. Leave File Explorer running.
ja.FilesBusy=FoldArc のファイルを使用中です。変更を保存し、FoldArc を終了してから再試行してください。エクスプローラーを閉じる必要はありません。
zh.OtherEdition=此目录已有另一版叠卷。请为两个版本选择不同的安装目录。
en.OtherEdition=This folder contains another edition of FoldArc. Choose a separate installation folder.
ja.OtherEdition=別のエディションの FoldArc があります。別のインストール先を選択してください。
zh.ModernMenu=启用 Windows 11 新版右键菜单
en.ModernMenu=Enable the Windows 11 context menu
ja.ModernMenu=Windows 11 の新しい右クリックメニューを有効にする
zh.MenuUnavailable=叠卷已安装。Windows 未确认新版菜单已启用。请在「设置 → 压缩与解压」中检查状态，或选择经典右键菜单。
en.MenuUnavailable=FoldArc is installed. Windows could not confirm menu registration. Check Settings > Compression or choose the classic context menu.
ja.MenuUnavailable=インストールは完了しました。新しいメニューの登録を確認できませんでした。設定の圧縮と展開で状態を確認するか、従来のメニューを選択してください。
[Tasks]
Name: "win11menu"; Description: "{cm:ModernMenu}"; MinVersion: 10.0.22000; Flags: unchecked
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked
[Files]
Source: "{#Payload}\FoldArc.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\foldarc-cli.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\core-ui.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\THIRD_PARTY.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\README.md"; DestDir: "{app}"; Flags: ignoreversion
; Explorer can keep these files mapped. Never replace a loaded DLL.
Source: "{#Payload}\FoldArcMenu-{#Version}.0.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist
Source: "{#Payload}\FoldArcMenu-{#Version}.0.exe"; DestDir: "{app}"; Flags: onlyifdoesntexist
Source: "{#Payload}\FoldArcMenu-{#Version}.0.msix"; DestDir: "{app}"; Flags: onlyifdoesntexist
Source: "{#Payload}\FoldArcPreview-{#Version}.0.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist
[Icons]
Name: "{userprograms}\FoldArc Rust"; Filename: "{app}\FoldArc.exe"
Name: "{userdesktop}\FoldArc Rust"; Filename: "{app}\FoldArc.exe"; Tasks: desktopicon
[UninstallRun]
; The app checks ownership before removing each optional integration.
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-modern-menu"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Rust.Modern"
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-zip-preview"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Rust.Preview"
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-classic-menu"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Rust.Classic"
Filename: "{app}\FoldArc.exe"; Parameters: "--unregister-archives"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FoldArc.Rust.Archive"
[Run]
; Registration is opt-in. Do not claim Applications\FoldArc.exe from the Go edition.
Filename: "{app}\FoldArc.exe"; Description: "{cm:LaunchProgram,FoldArc Rust}"; Flags: nowait postinstall skipifsilent

[Code]
procedure CurStepChanged(CurStep: TSetupStep);
var
  Action: String;
  Code: Integer;
  Version: TWindowsVersion;
begin
  if CurStep <> ssPostInstall then Exit;
  GetWindowsVersionEx(Version);
  if Version.Build < 22000 then Exit;
  if WizardIsTaskSelected('win11menu') then
    Action := '--register-modern-menu'
  else
    Action := '--refresh-modern-menu';
  if not Exec(ExpandConstant('{app}\FoldArc.exe'), Action, '', SW_HIDE,
              ewWaitUntilTerminated, Code) or (Code <> 0) then begin
    Log('FoldArc ' + Action + ' failed (' + IntToStr(Code) + ')');
    SuppressibleMsgBox(CustomMessage('MenuUnavailable'), mbInformation, MB_OK, IDOK);
  end;
end;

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
  Result := FileBusy('FoldArc.exe') or FileBusy('foldarc-cli.exe') or FileBusy('core-ui.dll');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if FileExists(ExpandConstant('{app}\FoldArc.exe')) and not FileExists(ExpandConstant('{app}\foldarc-cli.exe')) then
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

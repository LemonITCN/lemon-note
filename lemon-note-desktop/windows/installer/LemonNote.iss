; Lemon Note（柠檬笔记）Windows 安装程序（Inno Setup 6.3 或更新）。
; 按用户安装、不需要管理员（装到 %LOCALAPPDATA%\Programs\Lemon Note），开始菜单快捷方式、可选桌面快捷方式，
; 在文件夹右键菜单里加「用柠檬笔记打开为仓库」，「打开方式」里登记 .md（不抢默认程序）；
; 卸载时询问是否一并删除客户端数据目录 %LOCALAPPDATA%\LemonNoteDesktop（默认不删；仓库文件夹本身从不删除）。
;
; 由 lemon-note-desktop/scripts/build-windows.sh --installer 调用：
;   ISCC /DAppVersion=0.1.0.42 /DAppVersionNum=0.1.0.42 /DArch=x64|arm64 /DSourceDir=<组装好的程序目录> /DOutputDir=<输出目录> LemonNote.iss
; 客户端在线升级时静默运行：LemonNote-Desktop-<版本>-windows-<架构>-setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOSEAPPLICATIONS

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef AppVersionNum
  #define AppVersionNum AppVersion
#endif
#ifndef Arch
  #define Arch "x64"
#endif
#ifndef SourceDir
  #define SourceDir "..\dist\LemonNote-Desktop-" + AppVersion + "-windows-" + Arch
#endif
#ifndef OutputDir
  #define OutputDir "..\dist"
#endif
#if Arch != "x64" && Arch != "arm64"
  #error Arch 只能是 x64 或 arm64
#endif
#define HasChinese FileExists(AddBackslash(CompilerPath) + "Languages\ChineseSimplified.isl")
#define HasIcon FileExists(AddBackslash(SourcePath) + "..\Resources\LemonNote.ico")

[Setup]
AppId={{3C8A1F42-5D6B-4E0B-9A71-6E2F0C4B8D19}
AppName=Lemon Note
AppVersion={#AppVersion}
AppVerName=Lemon Note {#AppVersion}
AppPublisher=LemonIT.CN
AppPublisherURL=https://github.com/LemonITCN/lemon-note
AppSupportURL=https://github.com/LemonITCN/lemon-note/issues
AppUpdatesURL=https://github.com/LemonITCN/lemon-note/releases
AppCopyright=Copyright (C) 2026 LemonIT.CN
VersionInfoVersion={#AppVersionNum}
VersionInfoProductVersion={#AppVersionNum}
VersionInfoDescription=Lemon Note Setup
; 按用户安装：不需要管理员，{autopf} 即 %LOCALAPPDATA%\Programs
PrivilegesRequired=lowest
DefaultDirName={autopf}\Lemon Note
DefaultGroupName=Lemon Note
DisableProgramGroupPage=yes
DisableDirPage=auto
DisableReadyPage=yes
UsePreviousAppDir=yes
#if Arch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
; Windows 10 1809 起（界面清单里声明的最低版本）
MinVersion=10.0.17763
OutputDir={#OutputDir}
OutputBaseFilename=LemonNote-Desktop-{#AppVersion}-windows-{#Arch}-setup
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ShowLanguageDialog=auto
UninstallDisplayName=Lemon Note
UninstallDisplayIcon={app}\LemonNote.exe
; 升级时用重启管理器关掉正在运行的界面与核心（静默升级配合 /CLOSEAPPLICATIONS）
CloseApplications=yes
RestartApplications=no
ChangesAssociations=yes
#if HasIcon
SetupIconFile=..\Resources\LemonNote.ico
#endif

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
#if HasChinese
Name: "zh"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"
#endif

[CustomMessages]
en.DeleteData=Also delete Lemon Note client data on this computer?%n%n%1%n%nIt holds the workspace list, settings, cached server data and offline changes that have not been uploaded yet. Your vault folders are never deleted. This cannot be undone.
en.StillRunning=Lemon Note is still running. Quit Lemon Note (including from the notification area) and try again.
en.OpenAsVault=Open as Lemon Note vault
#if HasChinese
zh.DeleteData=同时删除这台电脑上的柠檬笔记客户端数据吗？%n%n%1%n%n里面有工作区列表、设置、服务器数据的本机副本与还没上传的离线改动。你的仓库文件夹不会被删除。删除后无法恢复。
zh.StillRunning=柠檬笔记还在运行。请先退出（包括通知区域里的图标），再重试。
zh.OpenAsVault=用柠檬笔记打开为仓库
#endif

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Lemon Note"; Filename: "{app}\LemonNote.exe"; WorkingDir: "{app}"
Name: "{autodesktop}\Lemon Note"; Filename: "{app}\LemonNote.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Registry]
; 文件夹右键「用柠檬笔记打开为仓库」。PrivilegesRequired=lowest 时 HKA 即 HKCU\Software\Classes
Root: HKA; Subkey: "Software\Classes\Directory\shell\LemonNote.OpenVault"; ValueType: string; ValueName: ""; ValueData: "{cm:OpenAsVault}"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Classes\Directory\shell\LemonNote.OpenVault"; ValueType: string; ValueName: "Icon"; ValueData: "{app}\LemonNote.exe,0"
Root: HKA; Subkey: "Software\Classes\Directory\shell\LemonNote.OpenVault\command"; ValueType: string; ValueName: ""; ValueData: """{app}\LemonNote.exe"" --open-vault ""%1"""
; 「打开方式」：只加到 OpenWithProgids，不改默认程序
Root: HKA; Subkey: "Software\Classes\LemonNote.Markdown"; ValueType: string; ValueName: ""; ValueData: "Markdown"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Classes\LemonNote.Markdown\DefaultIcon"; ValueType: string; ValueName: ""; ValueData: "{app}\LemonNote.exe,0"
Root: HKA; Subkey: "Software\Classes\LemonNote.Markdown\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\LemonNote.exe"" ""%1"""
Root: HKA; Subkey: "Software\Classes\Applications\LemonNote.exe"; ValueType: string; ValueName: "FriendlyAppName"; ValueData: "Lemon Note"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Classes\Applications\LemonNote.exe\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\LemonNote.exe"" ""%1"""
Root: HKA; Subkey: "Software\Classes\Applications\LemonNote.exe\SupportedTypes"; ValueType: string; ValueName: ".md"; ValueData: ""
Root: HKA; Subkey: "Software\Classes\.md\OpenWithProgids"; ValueType: string; ValueName: "LemonNote.Markdown"; ValueData: ""; Flags: uninsdeletevalue

[Run]
Filename: "{app}\LemonNote.exe"; Description: "{cm:LaunchProgram,Lemon Note}"; Flags: nowait postinstall skipifsilent

[Code]
// 界面运行期间一直持有这个互斥量（AppHost.Run）；卸载前检查，避免删不掉正在运行的程序
function InitializeUninstall(): Boolean;
begin
  Result := True;
  if CheckForMutexes('LemonNoteDesktopApp') then
  begin
    if not UninstallSilent then
      MsgBox(CustomMessage('StillRunning'), mbError, MB_OK);
    Result := False;
  end;
end;

// 客户端数据目录（工作区列表、设置、副本与离线改动）默认保留；询问后才删，默认按钮是「否」。仓库文件夹从不删除
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
begin
  if CurUninstallStep <> usPostUninstall then
    Exit;
  DataDir := ExpandConstant('{localappdata}\LemonNoteDesktop');
  if (not UninstallSilent) and DirExists(DataDir) then
    if MsgBox(FmtMessage(CustomMessage('DeleteData'), [DataDir]), mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
      DelTree(DataDir, True, True, True);
end;

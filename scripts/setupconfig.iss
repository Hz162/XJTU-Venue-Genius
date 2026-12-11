#define MyAppName "XJTU Venue Genius"
#define MyAppVersion "1.2.2"
#define MyAppPublisher "Hz"
#define MyAppExeName "xjtu_venue_genius.exe"

[Setup]
AppId={{9A6E4B12-7D3F-48E1-B5C4-2E9F1A8D3C7B}}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
DefaultDirName={autopf}\XJTUVenueGenius
UsePreviousAppDir=yes
UninstallDisplayIcon={app}\{#MyAppExeName}
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
DisableProgramGroupPage=yes
OutputDir=..\dist
OutputBaseFilename=XJTU-Venue-Genius-Setup-v{#MyAppVersion}
SolidCompression=yes
Compression=lzma2/ultra
SetupIconFile=..\frontend\windows\runner\resources\app_icon.ico
WizardStyle=modern
PrivilegesRequiredOverridesAllowed=dialog

[Languages]
Name: "chinesesimplified"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "..\frontend\build\windows\x64\runner\Release\xjtu_venue_genius.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\frontend\build\windows\x64\runner\Release\*.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\frontend\build\windows\x64\runner\Release\data\*"; DestDir: "{app}\data"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\backend\xjtu-venue-genius.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\XJTU-Venue-Genius-使用说明书.pdf"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{autoprograms}\{#MyAppName} 使用说明书"; Filename: "{app}\XJTU-Venue-Genius-使用说明书.pdf"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

[UninstallDelete]
Type: filesandordirs; Name: "{app}"

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent

[Code]
function InitializeUninstall(): Boolean;
var ResultCode: Integer;
begin
  Exec('taskkill', '/f /im xjtu_venue_genius.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec('taskkill', '/f /im xjtu-venue-genius.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Result := True;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var ResultCode: Integer;
begin
  Exec('taskkill', '/f /im xjtu_venue_genius.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec('taskkill', '/f /im xjtu-venue-genius.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Result := '';
end;

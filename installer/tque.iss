#ifndef AppVersion
  #error AppVersion is required
#endif
#ifndef StageDir
  #error StageDir is required
#endif
#ifndef OutputPath
  #error OutputPath is required
#endif
#ifndef TargetArch
  #define TargetArch "amd64"
#endif

[Setup]
AppId={{48DFF4F0-ECCF-4CFD-A61D-937F85F1C946}
AppName=tque
AppVersion={#AppVersion}
DefaultDirName={localappdata}\Programs\tque
DisableDirPage=yes
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
MinVersion=10.0.22000
#if TargetArch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
OutputDir={#OutputPath}
OutputBaseFilename=tque-server-{#AppVersion}-windows-{#TargetArch}-setup
Compression=lzma2
SolidCompression=yes
; Installed apps shows the icon linked into tque-server.exe (scripts/icon).
UninstallDisplayIcon={app}\tque-server.exe
SetupIconFile=..\cmd\tque-server\tque.ico
LicenseFile={#StageDir}\LICENSE
#ifdef EnableSigning
SignTool=tque_sign
SignedUninstaller=yes
SignToolRunMinimized=yes
#endif

; The installer is for the server PC only and handles tque-server.exe only
; (design 9). Clients use the release binaries. Remove 0.9 and earlier with
; their own uninstaller first (README).

[Files]
Source: "{#StageDir}\tque-server.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\README.ja.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\docs\*"; DestDir: "{app}\docs"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#StageDir}\CHANGELOG.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\third-party-licenses\*"; DestDir: "{app}\third-party-licenses"; Flags: ignoreversion recursesubdirs createallsubdirs

[Tasks]
; Checked by default; an update keeps the previous choice (UsePreviousTasks).
Name: "autostart"; Description: "Start the tque server at logon"

[Registry]
; The server starts at logon for the current user (design 9). No admin rights.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "tque-server"; ValueData: """{app}\tque-server.exe"""; Flags: uninsdeletevalue; Tasks: autostart

[Run]
; Start the server after installing or updating (design 9.2). A checkbox on
; the finish page, checked by default.
Filename: "{app}\tque-server.exe"; Description: "Start the tque server now"; Flags: nowait postinstall

[Code]
{ Stop the running server before files are replaced or removed (design 9.2).
  tque-server.exe --quit waits until the server process has exited and
  returns 0, or 1 when it did not exit in time. }
function StopServer(var Message: String): Boolean;
var
  Exe: String;
  Code: Integer;
begin
  Result := True;
  Exe := ExpandConstant('{app}\tque-server.exe');
  if not FileExists(Exe) then Exit;
  if not Exec(Exe, '--quit', '', SW_HIDE, ewWaitUntilTerminated, Code) then begin
    Message := 'Cannot run tque-server.exe --quit to stop the tque server.';
    Result := False;
  end else if Code <> 0 then begin
    Message := 'The tque server did not stop. Quit it from its notification area icon and try again.';
    Result := False;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Message: String;
begin
  Result := '';
  if not StopServer(Message) then Result := Message;
end;

function InitializeUninstall(): Boolean;
var
  Message: String;
begin
  Result := StopServer(Message);
  if not Result then MsgBox(Message, mbError, MB_OK);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  { Unchecking autostart on an update removes the logon entry. }
  if (CurStep = ssPostInstall) and not WizardIsTaskSelected('autostart') then
    RegDeleteValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Run', 'tque-server');
end;

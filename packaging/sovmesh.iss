; The setup program for Windows. build-windows.sh calls it.
[Setup]
AppId={{6B0C2B5E-7C0E-4C36-9C5D-2F1B7E3B9A41}
AppName=sovmesh
AppVersion={#Version}
AppPublisher=sovmesh project
AppPublisherURL=https://github.com/jehadbaeth/sovmesh
VersionInfoVersion={#Version}
DefaultDirName={autopf}\sovmesh
; The service has all rights, so its program must stay where only administrators can write.
DisableDirPage=yes
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
; The first version with everything the local socket needs.
MinVersion=10.0.17763
LicenseFile=..\LICENSE
SetupIconFile=..\desktop\icon.ico
UninstallDisplayIcon={app}\sovmesh.exe
OutputDir=..\dist
OutputBaseFilename=sovmesh-{#Version}-windows-setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ChangesEnvironment=yes
; We close our own window ourselves, see PrepareToInstall.
CloseApplications=no

[Tasks]
Name: incoming; Description: "My other devices may use services on this computer, such as shared folders"; Flags: unchecked
Name: autostart; Description: "Start sovmesh when I sign in, as a small icon next to the clock"; Check: NotAskedYet
Name: path; Description: "Use the command ""mesh"" in the terminal"

[InstallDelete]
Type: filesandordirs; Name: "{app}\app"
Type: filesandordirs; Name: "{app}\runtime"

[Files]
Source: "..\desktop\build\compose\binaries\main\app\sovmesh\*"; DestDir: "{app}"; Flags: recursesubdirs ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"
Source: "..\dist\THIRD-PARTY-LICENCES.txt"; DestDir: "{app}"

[Icons]
Name: "{autoprograms}\sovmesh"; Filename: "{app}\sovmesh.exe"

[Registry]
; The app writes it when the person wants the icon after signing in.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "sovmesh"; Flags: dontcreatekey uninsdeletevalue

[Run]
; As the person at the keyboard, who may be somebody else than the administrator. The app has a switch for it too.
Filename: "{sys}\reg.exe"; Parameters: "add HKCU\Software\Microsoft\Windows\CurrentVersion\Run /v sovmesh /d ""\""{app}\sovmesh.exe\"" --hidden"" /f"; Tasks: autostart; Flags: runasoriginaluser runhidden
Filename: "{app}\sovmesh.exe"; Description: "Open sovmesh"; Flags: postinstall nowait skipifsilent runasoriginaluser

[Code]
const
  Environment = 'SYSTEM\CurrentControlSet\Control\Session Manager\Environment';

{ Asked only once. An update must not switch it on again after somebody has switched it off in the app. }
function NotAskedYet: Boolean;
begin
  Result := not RegValueExists(HKLM, 'Software\sovmesh', 'AskedAutostart');
end;

function Tools: String;
begin
  Result := ExpandConstant('{app}\app\resources');
end;

procedure SetPath(Wanted: Boolean);
var
  Old, New: String;
begin
  if not RegQueryStringValue(HKLM, Environment, 'Path', Old) then exit;
  New := ';' + Old + ';';
  StringChangeEx(New, ';' + Tools + ';', ';', True);
  New := Copy(New, 2, Length(New) - 2);
  if Wanted then begin
    if (New <> '') and (New[Length(New)] <> ';') then New := New + ';';
    New := New + Tools;
  end;
  if New <> Old then RegWriteExpandStringValue(HKLM, Environment, 'Path', New);
end;

procedure CloseEverything(Update: Boolean);
var
  Code: Integer;
begin
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im sovmesh.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
  { Keeps the internet closed while the new version takes over, see setup_windows.go. }
  if Update then Exec(ExpandConstant('{sys}\sc.exe'), 'control sovmesh 128', '', SW_HIDE, ewWaitUntilTerminated, Code);
  Exec(ExpandConstant('{sys}\net.exe'), 'stop sovmesh', '', SW_HIDE, ewWaitUntilTerminated, Code);
  { A "mesh ping" in some terminal would lock the file, and then the update fails. }
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im mesh.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

{ A folder in which any file is open cannot be moved. Then the files could not all
  be replaced, and half a version would stay. }
function Free(Folder: String): Boolean;
var
  I: Integer;
begin
  Folder := ExpandConstant('{app}\') + Folder;
  Result := not DirExists(Folder);
  for I := 1 to 20 do begin
    if Result then exit;
    if DirExists(Folder) then RenameFile(Folder, Folder + '.free');
    if DirExists(Folder + '.free') then Result := RenameFile(Folder + '.free', Folder);
    if not Result then Sleep(500);
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  CloseEverything(True);
  if Free('app') and Free('runtime') then exit;
  Exec(ExpandConstant('{sys}\net.exe'), 'start sovmesh', '', SW_HIDE, ewWaitUntilTerminated, Code);
  Result := 'Another program has files of sovmesh open. Please close it, or restart the computer, and try again.';
end;

procedure CurStepChanged(Step: TSetupStep);
var
  Code: Integer;
  Args: String;
begin
  if Step <> ssPostInstall then exit;
  SetPath(WizardIsTaskSelected('path'));
  RegWriteStringValue(HKLM, 'Software\sovmesh', 'AskedAutostart', 'yes');
  Args := 'install';
  { An update from inside must not change what somebody has chosen since then. }
  if ExpandConstant('{param:update|0}') = '1' then
  else if WizardIsTaskSelected('incoming') then Args := Args + ' -allow-incoming' else Args := Args + ' -allow-incoming=false';
  if not Exec(Tools + '\mesh.exe', Args, '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
    RaiseException('The background service could not be set up. In a terminal opened with "Run as administrator", this shows the reason:' + #13#10 + '"' + Tools + '\mesh.exe" install');
  { The person at the keyboard may use the app without being asked again. If that
    is somebody else than this administrator, the app asks once. }
  Exec(Tools + '\mesh.exe', 'allow "' + GetUserNameString + '"', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  Code: Integer;
  Args: String;
begin
  if Step <> usUninstall then exit;
  CloseEverything(False);
  Args := 'uninstall';
  if SuppressibleMsgBox('Also delete the key of this computer? Then it needs a new code to come back.', mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) = IDYES then
    Args := Args + ' -purge';
  Exec(Tools + '\mesh.exe', Args, '', SW_HIDE, ewWaitUntilTerminated, Code);
  SetPath(False);
  RegDeleteKeyIncludingSubkeys(HKLM, 'Software\sovmesh');
end;

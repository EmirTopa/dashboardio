#define Name "Dashboardio"
[Setup]
AppName={#Name}
AppVersion={#Version}
VersionInfoVersion={#Version}.0
AppPublisher=EmirTopa
AppPublisherURL=https://github.com/EmirTopa/dashboardio
DefaultDirName={localappdata}\Programs\PcDashboard
DisableDirPage=yes
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
WizardStyle=modern
DisableWelcomePage=no
SetupIconFile=..\assets\dashboardio.ico
UninstallDisplayIcon={app}\PcDashboard.exe
OutputBaseFilename=Dashboardio-Setup
Compression=lzma2
SolidCompression=yes
CloseApplications=yes
RestartApplications=no
#ifdef SmokeTest
AppId=DashboardioSmokeTest
UsePreviousAppDir=no
#else
AppId=Dashboardio
#endif

[Files]
Source: "{#BuildDir}\PcDashboard.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#BuildDir}\server\*.js"; DestDir: "{app}\server"; Flags: ignoreversion
Source: "{#BuildDir}\server\public\index.html"; DestDir: "{app}\server\public"; Flags: ignoreversion
Source: "{#BuildDir}\lhm.ps1"; DestDir: "{app}"; Flags: ignoreversion

#ifndef SmokeTest
[Tasks]
Name: startup; Description: "Start Dashboardio when I sign in"; Check: not Updating
Name: sensors; Description: "Set up LibreHardwareMonitor for temperatures and fan speeds (uses WinGet)"; Check: FreshInstall

[Icons]
Name: "{userprograms}\Dashboardio"; Filename: "{app}\PcDashboard.exe"
Name: "{userstartup}\PC Dashboard"; Filename: "{app}\PcDashboard.exe"; Tasks: startup; Check: not Updating

[InstallDelete]
Type: files; Name: "{userstartup}\PC Dashboard.lnk"; Check: RemoveStartup

[UninstallDelete]
Type: files; Name: "{userstartup}\PC Dashboard.lnk"

[Run]
Filename: "{sys}\WindowsPowerShell\v1.0\powershell.exe"; Parameters: "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File ""{app}\lhm.ps1"""; Tasks: sensors; Flags: waituntilterminated; Check: not Updating
Filename: "{app}\PcDashboard.exe"; Description: "Launch Dashboardio"; Flags: nowait postinstall skipifsilent
Filename: "{app}\PcDashboard.exe"; Flags: nowait; Check: RestartFromSetup
#endif

[Code]
var
  SetupCompleted: Boolean;

function Updating: Boolean;
begin
  Result := ExpandConstant('{param:UPDATE|0}') = '1';
end;

function RestartFromSetup: Boolean;
begin
  Result := Updating and (ExpandConstant('{param:WATCHED|0}') <> '1');
end;

function FreshInstall: Boolean;
begin
  Result := not Updating and not FileExists(ExpandConstant('{app}\PcDashboard.exe'));
end;

function RemoveStartup: Boolean;
begin
  Result := not Updating and not WizardIsTaskSelected('startup');
end;

function InitializeSetup: Boolean;
begin
#ifdef SmokeTest
  Result := True;
#else
  Result := not IsAdmin;
  if not Result then
    MsgBox('Run Dashboardio Setup without administrator privileges.', mbError, MB_OK);
#endif
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var i: Integer;
begin
  Result := '';
#ifndef SmokeTest
  if Updating then begin
    for i := 1 to 100 do begin
      if not CheckForMutexes('Local\PcDashboardAppBar') then exit;
      Sleep(100);
    end;
    Result := 'Dashboardio is still running. Exit the app and retry.';
  end;
#endif
end;

#ifndef SmokeTest
procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssDone then SetupCompleted := True;
end;

procedure DeinitializeSetup;
var ResultCode: Integer;
begin
  if RestartFromSetup and not SetupCompleted and not IsAdmin and
     not CheckForMutexes('Local\PcDashboardAppBar') and
     FileExists(ExpandConstant('{localappdata}\Programs\PcDashboard\PcDashboard.exe')) then
    Exec(ExpandConstant('{localappdata}\Programs\PcDashboard\PcDashboard.exe'), '', '',
         SW_SHOWNORMAL, ewNoWait, ResultCode);
end;
#endif

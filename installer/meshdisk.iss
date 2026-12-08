; MeshDisk for Windows – installer (Inno Setup 6). Built by the release pipeline:
;   ISCC.exe /DAppVersion=0.4.1 installer\meshdisk.iss
; expects dist\app\MeshDisk.exe and dist\app\syncthing.exe (see .github/workflows/container.yml).
; Installs for the current user only (no administrator rights). The data in
; %LOCALAPPDATA%\MeshDisk (settings, recovery key, copies of others) stays when uninstalling.

#ifndef AppVersion
  #define AppVersion "dev"
#endif

[Setup]
AppId={{6D3B5C2E-8F1A-4E77-9B0C-4D2A61E5A9F3}
AppName=MeshDisk
AppVersion={#AppVersion}
AppVerName=MeshDisk {#AppVersion}
AppPublisher=MeshDisk
AppPublisherURL=https://meshdisk.com
AppSupportURL=https://github.com/VGottselig/meshdisk
DefaultDirName={localappdata}\Programs\MeshDisk
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=MeshDisk-Setup
SetupIconFile=..\cmd\meshdisk-desktop\meshdisk.ico
UninstallDisplayIcon={app}\MeshDisk.exe
UninstallDisplayName=MeshDisk
WizardStyle=modern
Compression=lzma2
SolidCompression=yes
CloseApplications=force
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "de"; MessagesFile: "compiler:Languages\German.isl"

[CustomMessages]
en.Autostart=Start MeshDisk when I sign in to Windows (recommended – backups only run while MeshDisk runs)
de.Autostart=MeshDisk bei der Anmeldung an Windows starten (empfohlen – gesichert wird nur, solange MeshDisk läuft)
en.LaunchNow=Start MeshDisk now
de.LaunchNow=MeshDisk jetzt starten

[Tasks]
Name: "autostart"; Description: "{cm:Autostart}"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked

[Files]
Source: "..\dist\app\MeshDisk.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\app\syncthing.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"
Source: "THIRD_PARTY.txt"; DestDir: "{app}"
Source: "..\third_party\syncthing-LICENSE.txt"; DestDir: "{app}"

[Icons]
Name: "{autoprograms}\MeshDisk"; Filename: "{app}\MeshDisk.exe"
Name: "{autodesktop}\MeshDisk"; Filename: "{app}\MeshDisk.exe"; Tasks: desktopicon

[Registry]
; same value the "Start with Windows" switch in the notification area menu sets
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "MeshDisk"; ValueData: """{app}\MeshDisk.exe"""; Tasks: autostart; Flags: uninsdeletevalue

[Run]
Filename: "{app}\MeshDisk.exe"; Description: "{cm:LaunchNow}"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM MeshDisk.exe"; Flags: runhidden; RunOnceId: "StopMeshDisk"
; only the Syncthing that MeshDisk started (from its own folder) – not one the user runs separately
Filename: "powershell.exe"; Parameters: "-NoProfile -Command ""Get-Process syncthing -ErrorAction SilentlyContinue | Where-Object {{ $_.Path -like '{app}\*' } | Stop-Process -Force"""; Flags: runhidden; RunOnceId: "StopSyncthing"

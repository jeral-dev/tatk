; Instalador Inno Setup de Takt v1.0.1
; Instalación por usuario en {localappdata}\Takt (sin privilegios de administrador).
; build.ps1 descarga y verifica el binario, lo deja en build\takt.exe y compila.

#define AppName "Takt"
#define AppVersion "1.0.1"
#define AppPublisher "jeral-dev"
#define AppExeName "takt.exe"

[Setup]
AppId={{9F1B0B34-4B5D-4A77-A1B2-6C3D8E9F0A11}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
AppPublisherURL=https://github.com/jeral-dev/tatk
AppSupportURL=https://github.com/jeral-dev/tatk
AppUpdatesURL=https://github.com/jeral-dev/tatk/releases
DefaultDirName={localappdata}\Takt
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=Takt-Setup-1.0.1
SetupIconFile=..\logo.ico
UninstallDisplayIcon={app}\takt.exe
UninstallDisplayName={#AppName} {#AppVersion}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
MinVersion=10.0
VersionInfoVersion=1.0.1.0
VersionInfoProductName={#AppName}
VersionInfoProductVersion={#AppVersion}
VersionInfoDescription=Instalador de {#AppName} {#AppVersion}

[Languages]
Name: "spanish"; MessagesFile: "compiler:Languages\Spanish.isl"

[Tasks]
Name: "tools"; Description: "Descargar yt-dlp y ffmpeg para YouTube Music en {localappdata}\Takt\bin (opcional, requiere Internet)"; Flags: unchecked

[Files]
Source: "build\takt.exe"; DestDir: "{app}"; DestName: "takt.exe"; Flags: ignoreversion
Source: "tools.ps1"; DestDir: "{tmp}"; Flags: deleteafterinstall

[Icons]
Name: "{group}\{#AppName}"; Filename: "{app}\takt.exe"; IconFilename: "{app}\takt.exe"
Name: "{group}\Desinstalar {#AppName}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\takt.exe"; IconFilename: "{app}\takt.exe"

[Run]
Filename: "{sys}\WindowsPowerShell\v1.0\powershell.exe"; Parameters: "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File ""{tmp}\tools.ps1"" -DestDir ""{localappdata}\Takt\bin"""; StatusMsg: "Descargando yt-dlp y ffmpeg (opcional)..."; Flags: runhidden; Tasks: tools
Filename: "{app}\takt.exe"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
Type: filesandordirs; Name: "{localappdata}\Takt\bin"
Type: files; Name: "{tmp}\yt-dlp-*.exe"
Type: filesandordirs; Name: "{tmp}\takt-ffmpeg-*"
Type: filesandordirs; Name: "{tmp}\takt"
Type: dirifempty; Name: "{localappdata}\Takt"

[Code]
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: string;
begin
  if CurUninstallStep = usUninstall then
  begin
    DataDir := ExpandConstant('{userappdata}\takt');
    if (not UninstallSilent) and DirExists(DataDir) then
    begin
      if MsgBox('¿Quieres borrar también tus datos de configuración y favoritos de Takt?' + #13#10 +
                DataDir + #13#10#13#10 +
                'Pulsa No para conservarlos (recomendado si vas a actualizar o reinstalar).',
                mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
        DelTree(DataDir, True, True, True);
    end;
  end;
end;

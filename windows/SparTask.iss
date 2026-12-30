; SparTask Native Windows Installer (Inno Setup 6)
; Builds a single offline "Next -> Next" installer (SparTask-Setup-<version>.exe) that installs
; SparTask natively as a Windows service (PostgreSQL 16 + NATS + Caddy + SparTask engine)
; without Hyper-V or Docker.
;
; Compile with:
;   ISCC.exe /DAppVersion=1.0.0 /DStageDir=.\dist\stage /DOutDir=.\dist .\windows\SparTask.iss

#ifndef AppVersion
  #define AppVersion "1.0.0"
#endif
#ifndef StageDir
  #define StageDir "..\dist\windows-stage"
#endif
#ifndef OutDir
  #define OutDir "..\dist"
#endif

[Setup]
AppId={{8D62E5C4-42F9-4F92-9A01-2B7E5E3B8C11}
AppName=SparTask
AppVersion={#AppVersion}
AppVerName=SparTask {#AppVersion}
AppPublisher=SparTask
AppPublisherURL=https://spartask.ai
AppSupportURL=https://github.com/spartaskai/spartask-deploy
AppUpdatesURL=https://github.com/spartaskai/spartask-deploy/releases
DefaultDirName={autopf}\SparTask
DefaultGroupName=SparTask
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
OutputDir={#OutDir}
OutputBaseFilename=SparTask-Setup-{#AppVersion}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
SetupIconFile=assets\spartask.ico
WizardImageFile=assets\wizard-banner.bmp
WizardSmallImageFile=assets\wizard-small.bmp
WizardImageStretch=yes
CloseApplications=no
RestartIfNeededByRun=no
UninstallDisplayName=SparTask {#AppVersion}
UninstallDisplayIcon={app}\spartask.ico

; The license page shows the free on-prem license agreement; Next stays disabled until it is
; accepted. license\*.txt are plain-text copies of https://accounts.spartask.ai/yasal/on-prem-lisans
; (the English file adds an English notice above the binding Turkish text): replace both when the
; agreement's version changes, so the installer shows the version the license service accepts.
[Languages]
Name: "turkish"; MessagesFile: "compiler:Languages\Turkish.isl"; LicenseFile: "license\on-prem-lisans-tr.txt"
Name: "english"; MessagesFile: "compiler:Default.isl"; LicenseFile: "license\on-prem-lisans-en.txt"

[CustomMessages]
; Turkish
turkish.ModeTitle=Kurulum Türü
turkish.ModeSubTitle=SparTask'ı nasıl çalıştırmak istediğinizi seçin.
turkish.ModeDesc=SparTask, Hyper-V veya Docker olmadan doğrudan Windows servisi olarak kurulur. Kurulum yapacağınız makineye uygun modu seçin:
turkish.ModeServer=Windows Sunucu (Kurumsal / Alan Adı + HTTPS 80/443)
turkish.ModeServerHint=accounts.spartask.ai/onprem adresinde kendi alan adınızla (ör. https://spartask.firmaniz.com.tr) aldığınız kodla çalışır.
turkish.ModeLocal=Kişisel Bilgisayar / Yerel Deneme (Localhost)
turkish.ModeLocalHint=Port 80/443 gerekmez; accounts.spartask.ai/onprem adresinde http://localhost:8080 için aldığınız kodla hemen açılır.
turkish.ModeLocalLanCheck=Aynı Wi-Fi/ofis ağındaki telefon ve bilgisayarlardan erişime izin ver (yalnızca Özel ağ)
turkish.ModeWebSetupCheck=İlk kurulumu tarayıcıda tamamla (Önerilen — lisans, firma ve yönetici tarayıcıda açılır)
turkish.ModeCustomerDBCheck=Yerleşik müşteri veritabanı oluştur (harici veritabanı kurmadan hemen kullanmak için)
turkish.NetDomainLabel=Alan Adı (ör. spartask.firmaniz.com.tr):
turkish.NetAcmeEmailLabel=Let's Encrypt E-posta Adresi (Let's Encrypt seçiliyse):
turkish.ErrDomainRequired=Sunucu modunda tarayıcı kurulumu için geçerli bir alan adı girin.
turkish.ErrAcmeEmailRequired=Let's Encrypt sertifikası için geçerli bir e-posta adresi girin.
turkish.ErrPreflightFailed=Ön denetim başarısız oldu (port çakışması olabilir).%n%nAyrıntı için: C:\ProgramData\SparTask\logs\install.log

turkish.ActTitle=Aktivasyon Kodu
turkish.ActSubTitle=accounts.spartask.ai/onprem sayfasından aldığınız aktivasyon kodunu yapıştırın.
turkish.ActDesc=Firma adı, çalışacak adres (URL / port), ücretsiz on-prem lisansı ve Marketplace bağlantısı bu koddan otomatik okunur; tekrar girmeniz gerekmez.
turkish.ActCodeLabel=Aktivasyon Kodu (Zorunlu):
turkish.ActServerLabel=Lisans Sunucusu Adresi:

turkish.NetTitle=SSL/TLS Sertifika Ayarı
turkish.NetSubTitle=Sunucunuzun HTTPS sertifika yöntemini seçin.
turkish.NetServerDesc=Kullanıcılar sunucunuza nasıl ulaşacak?
turkish.TlsAcme=Let's Encrypt (Otomatik ücretsiz HTTPS — 80 ve 443 portları internetten açık olmalı)
turkish.TlsFiles=Şirket Sertifikası (PEM sertifika ve özel anahtar dosyası — şirket ağı / VPN için)
turkish.TlsInternal=Dahili Sertifika (Caddy yerel CA — kapalı ağ testleri için; kök CA yüklenmeden mobil bağlanmaz)
turkish.CertFileLabel=Sertifika Dosyası (PEM, tam zincir):
turkish.KeyFileLabel=Özel Anahtar Dosyası (PEM):

turkish.AdminTitle=Yönetici Hesabı ve Yedekleme
turkish.AdminSubTitle=İlk şirket yöneticisi hesabını ve otomatik yedeklemeyi ayarlayın.
turkish.AdminDesc=Kurulum tamamlandığında SparTask'a bu e-posta ve şifre ile giriş yapacaksınız.
turkish.AdminNameLabel=Yönetici Adı Soyadı:
turkish.AdminEmailLabel=Yönetici E-posta Adresi:
turkish.AdminPassLabel=Yönetici Şifresi (12 - 72 karakter):
turkish.AdminPassConfirmLabel=Şifre (Tekrar):
turkish.BackupCheck=Her gece 03:30'da otomatik şifreli yedekleme görevini kur (Önerilen)

turkish.ErrActivationRequired=Lütfen accounts.spartask.ai/onprem sayfasından aldığınız aktivasyon kodunu girin.
turkish.ErrCertRequired=Şirket sertifikası seçildiğinde hem sertifika (.pem) hem özel anahtar (.key) dosyası seçilmelidir.
turkish.ErrAdminRequired=Yönetici adı soyadı ve geçerli bir e-posta adresi zorunludur.
turkish.ErrPassLen=Yönetici şifresi en az 12, en fazla 72 karakter olmalıdır.
turkish.ErrPassMismatch=Girdiğiniz şifreler eşleşmiyor.
turkish.ErrBackupFailed=Güncelleme öncesi yedekleme veya servis durdurma başarısız oldu. Ayrıntı için C:\ProgramData\SparTask\logs klasörünü kontrol edin.
turkish.ErrProvisionFailed=SparTask yapılandırması tamamlanamadı (hata kodu: %d).%n%nHata: %s%n%nAyrıntılı log: C:\ProgramData\SparTask\logs\install.log
turkish.FinishedFailedHeading=SparTask kurulumu tamamlanamadı
turkish.FinishedFailedBody=Dosyalar kopyalandı ancak SparTask başlatılamadı veya yapılandırma adımı hata verdi.%n%nSon hata: %s%n%nAyrıntılı log: C:\ProgramData\SparTask\logs\install.log%nSorunu giderdikten sonra kurulumu tekrar çalıştırabilirsiniz.
turkish.StatusProvisioning=SparTask veritabanı, servis ve ilk yapılandırma kuruluyor (1-2 dakika sürebilir)...
turkish.StatusUpgrading=SparTask güncelleniyor ve veritabanı geçişleri uygulanıyor...
turkish.OpenBrowser=SparTask'ı tarayıcıda aç
turkish.PurgePrompt=Veritabanı, ayarlar ve yedekler (C:\ProgramData\SparTask) de silinsin mi?%n%nHayır derseniz verileriniz ve yedekleriniz korunur.
turkish.MenuOpen=SparTask'ı Aç
turkish.MenuStatus=SparTask Durumu
turkish.MenuBackup=SparTask Yedek Al
turkish.MenuLogs=SparTask Logları (API)
turkish.MenuUninstall=SparTask'ı Kaldır

; English
english.ModeTitle=Deployment Mode
english.ModeSubTitle=Choose how you want to run SparTask on this machine.
english.ModeDesc=SparTask installs natively as a Windows service with no Hyper-V or Docker required. Select the mode that matches this computer:
english.ModeServer=Windows Server (Company Domain + HTTPS 80/443)
english.ModeServerHint=Uses an activation code registered at accounts.spartask.ai/onprem for your domain (e.g. https://spartask.company.com).
english.ModeLocal=Personal PC / Local Evaluation (Localhost)
english.ModeLocalHint=No port 80/443 needed; uses an activation code registered for http://localhost:8080.
english.ModeLocalLanCheck=Allow access from phones and PCs on the same Wi-Fi/office network (Private network only)
english.ModeWebSetupCheck=Complete initial setup in the browser (Recommended — activate license and create admin in browser)
english.ModeCustomerDBCheck=Create built-in customer database (start immediately without setting up an external database)
english.NetDomainLabel=Domain (e.g. spartask.company.com):
english.NetAcmeEmailLabel=Let's Encrypt E-mail (when Let's Encrypt is selected):
english.ErrDomainRequired=Please enter a valid domain name for server browser setup.
english.ErrAcmeEmailRequired=Please enter a valid e-mail address for Let's Encrypt.
english.ErrPreflightFailed=Pre-flight port check failed (required ports may already be in use).%n%nSee: C:\ProgramData\SparTask\logs\install.log

english.ActTitle=Activation Code
english.ActSubTitle=Paste the activation code from accounts.spartask.ai/onprem.
english.ActDesc=Your company name, installation URL/port, free on-prem license and Marketplace link are fetched automatically from this code.
english.ActCodeLabel=Activation Code (Required):
english.ActServerLabel=License Server URL:

english.NetTitle=SSL/TLS Certificate Settings
english.NetSubTitle=Select how your server serves HTTPS.
english.NetServerDesc=How will users reach your SparTask server?
english.TlsAcme=Let's Encrypt (Automatic free HTTPS — ports 80 and 443 must be reachable from the internet)
english.TlsFiles=Company Certificate (PEM full chain + private key — for company network / VPN)
english.TlsInternal=Internal Certificate (Caddy local CA — closed network testing; mobile requires installing root CA)
english.CertFileLabel=Certificate File (PEM, full chain):
english.KeyFileLabel=Private Key File (PEM):

english.AdminTitle=Administrator Account & Backup
english.AdminSubTitle=Set up the initial company administrator and daily backups.
english.AdminDesc=You will sign in to SparTask with this e-mail and password once installation completes.
english.AdminNameLabel=Administrator Full Name:
english.AdminEmailLabel=Administrator E-mail:
english.AdminPassLabel=Administrator Password (12 - 72 characters):
english.AdminPassConfirmLabel=Confirm Password:
english.BackupCheck=Schedule daily encrypted backups at 03:30 (Recommended)

english.ErrActivationRequired=Please enter the activation code obtained from accounts.spartask.ai/onprem.
english.ErrCertRequired=When using company certificate files, both certificate (.pem) and private key (.key) files are required.
english.ErrAdminRequired=Administrator full name and a valid e-mail address are required.
english.ErrPassLen=Administrator password must be between 12 and 72 characters.
english.ErrPassMismatch=The passwords do not match.
english.ErrBackupFailed=Pre-upgrade backup or service stop failed. Check C:\ProgramData\SparTask\logs for details.
english.ErrProvisionFailed=SparTask provisioning did not complete (exit code: %d).%n%nError: %s%n%nFull log: C:\ProgramData\SparTask\logs\install.log
english.FinishedFailedHeading=SparTask setup did not complete
english.FinishedFailedBody=Program files were copied, but SparTask failed to start or finish configuration.%n%nLast error: %s%n%nFull log: C:\ProgramData\SparTask\logs\install.log%nResolve the issue and run the installer again to resume.
english.StatusProvisioning=Initializing PostgreSQL, Windows service and SparTask configuration (this may take 1-2 minutes)...
english.StatusUpgrading=Upgrading SparTask and applying database migrations...
english.OpenBrowser=Open SparTask in browser
english.PurgePrompt=Also delete database, configuration and backups in C:\ProgramData\SparTask?%n%nChoose No to keep your data and backups safe.
english.MenuOpen=Open SparTask
english.MenuStatus=SparTask Status
english.MenuBackup=Run SparTask Backup
english.MenuLogs=SparTask API Logs
english.MenuUninstall=Uninstall SparTask

[Files]
Source: "{#StageDir}\spartaskctl.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "assets\spartask.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#StageDir}\bin\*"; DestDir: "{app}\bin"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#StageDir}\tinyasr\models\*"; DestDir: "{app}\tinyasr\models"; Flags: ignoreversion recursesubdirs createallsubdirs skipifsourcedoesntexist
Source: "{#StageDir}\deps\*"; DestDir: "{app}\deps"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#StageDir}\templates\*"; DestDir: "{app}\templates"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#StageDir}\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\{cm:MenuOpen}"; Filename: "{cmd}"; Parameters: "/c for /f ""usebackq delims="" %u in (""{commonappdata}\SparTask\install-url.txt"") do start """" ""%u"""; IconFilename: "{app}\spartask.ico"
Name: "{group}\{cm:MenuStatus}"; Filename: "powershell.exe"; Parameters: "-NoProfile -WindowStyle Hidden -Command ""Start-Process powershell -Verb RunAs -ArgumentList '-NoExit','-Command','& ''{app}\spartaskctl.exe'' -dir ''{commonappdata}\SparTask'' status'"""; IconFilename: "{app}\spartask.ico"
Name: "{group}\{cm:MenuBackup}"; Filename: "powershell.exe"; Parameters: "-NoProfile -WindowStyle Hidden -Command ""Start-Process powershell -Verb RunAs -ArgumentList '-NoExit','-Command','& ''{app}\spartaskctl.exe'' -dir ''{commonappdata}\SparTask'' backup'"""; IconFilename: "{app}\spartask.ico"
Name: "{group}\{cm:MenuLogs}"; Filename: "powershell.exe"; Parameters: "-NoProfile -WindowStyle Hidden -Command ""Start-Process powershell -Verb RunAs -ArgumentList '-NoExit','-Command','& ''{app}\spartaskctl.exe'' -dir ''{commonappdata}\SparTask'' logs api'"""; IconFilename: "{app}\spartask.ico"
Name: "{group}\{cm:MenuUninstall}"; Filename: "{uninstallexe}"; IconFilename: "{app}\spartask.ico"

[Run]
Filename: "{code:GetInstalledURL}"; Description: "{cm:OpenBrowser}"; Flags: shellexec postinstall skipifsilent nowait; Check: IsProvisionOK

[Code]
function SetEnvironmentVariable(lpName, lpValue: string): Boolean;
  external 'SetEnvironmentVariableW@kernel32.dll stdcall';

var
  ModePage: TWizardPage;
  RadioServer: TNewRadioButton;
  RadioLocal: TNewRadioButton;
  LocalLanCheck: TNewCheckBox;
  WebSetupCheck: TNewCheckBox;
  CustomerDBCheck: TNewCheckBox;

  ActivationPage: TInputQueryWizardPage;

  NetworkPage: TWizardPage;
  DomainLbl: TNewStaticText;
  DomainEdit: TEdit;
  AcmeEmailLbl: TNewStaticText;
  AcmeEmailEdit: TEdit;
  RadioAcme: TNewRadioButton;
  RadioFiles: TNewRadioButton;
  RadioInternal: TNewRadioButton;
  CertEdit: TEdit;
  CertBrowseBtn: TNewButton;
  KeyEdit: TEdit;
  KeyBrowseBtn: TNewButton;

  AdminPage: TWizardPage;
  AdminNameEdit: TEdit;
  AdminEmailEdit: TEdit;
  AdminPassEdit: TPasswordEdit;
  AdminPassConfirmEdit: TPasswordEdit;
  BackupCheckBox: TNewCheckBox;

  ProvisionOK: Boolean;
  LastInstallError: string;

function DataDir(): string;
begin
  Result := ExpandConstant('{commonappdata}\SparTask');
end;

function RollbackBinDir(): string;
begin
  Result := DataDir() + '\data\.upgrade-rollback-bin';
end;

function IsUpgrade(): Boolean;
begin
  Result := FileExists(DataDir() + '\.env') and (not FileExists(DataDir() + '\install-state.json'));
end;

function IsServerMode(): Boolean;
begin
  Result := RadioServer.Checked;
end;

function IsProvisionOK(): Boolean;
begin
  Result := ProvisionOK;
end;

function GetInstallLogLineCount(): Integer;
var
  Lines: TArrayOfString;
begin
  Result := 0;
  if LoadStringsFromFile(DataDir() + '\logs\install.log', Lines) then
    Result := GetArrayLength(Lines);
end;

function ReadLastInstallError(StartLine: Integer): string;
var
  Lines: TArrayOfString;
  I, ScanStart: Integer;
  Line: string;
begin
  Result := '(see C:\ProgramData\SparTask\logs\install.log)';
  if not LoadStringsFromFile(DataDir() + '\logs\install.log', Lines) then
    Exit;
  if GetArrayLength(Lines) <= StartLine then
    Exit;
  ScanStart := StartLine;
  { Only inspect lines written after the latest "=== ... spartaskctl native ..." run header. }
  for I := GetArrayLength(Lines) - 1 downto StartLine do
  begin
    Line := Trim(Lines[I]);
    if (Pos('===', Line) = 1) and (Pos('spartaskctl native ', Line) > 0) then
    begin
      ScanStart := I + 1;
      Break;
    end;
  end;
  { Prefer the last explicit ERROR: summary line written by spartaskctl in this run. }
  for I := GetArrayLength(Lines) - 1 downto ScanStart do
  begin
    Line := Trim(Lines[I]);
    if Pos('ERROR:', Line) = 1 then
    begin
      Result := Trim(Copy(Line, 7, Length(Line)));
      Exit;
    end;
  end;
  { Fallback to the last non-empty non-header line from this run. }
  for I := GetArrayLength(Lines) - 1 downto ScanStart do
  begin
    Line := Trim(Lines[I]);
    if (Line <> '') and (Pos('===', Line) <> 1) then
    begin
      Result := Line;
      Exit;
    end;
  end;
end;

function GetInstalledURL(Param: string): string;
var
  Lines: TArrayOfString;
begin
  Result := 'http://localhost:8080';
  if LoadStringsFromFile(DataDir() + '\install-url.txt', Lines) then
  begin
    if GetArrayLength(Lines) > 0 then
      if Trim(Lines[0]) <> '' then
        Result := Trim(Lines[0]);
  end;
end;

procedure UpdateLocalLanState();
begin
  LocalLanCheck.Enabled := RadioLocal.Checked;
  if not RadioLocal.Checked then
    LocalLanCheck.Checked := False;
end;

procedure ModeRadioClick(Sender: TObject);
begin
  UpdateLocalLanState();
end;

procedure UpdateCertFieldState();
var
  FilesMode, WebSrv: Boolean;
begin
  FilesMode := RadioFiles.Checked;
  WebSrv := WebSetupCheck.Checked and RadioServer.Checked;
  DomainLbl.Visible := WebSrv;
  DomainEdit.Visible := WebSrv;
  DomainEdit.Enabled := WebSrv;
  AcmeEmailLbl.Visible := WebSrv and RadioAcme.Checked;
  AcmeEmailEdit.Visible := WebSrv and RadioAcme.Checked;
  AcmeEmailEdit.Enabled := WebSrv and RadioAcme.Checked;
  CertEdit.Enabled := FilesMode;
  CertBrowseBtn.Enabled := FilesMode;
  KeyEdit.Enabled := FilesMode;
  KeyBrowseBtn.Enabled := FilesMode;
end;

procedure TlsRadioClick(Sender: TObject);
begin
  UpdateCertFieldState();
end;

procedure BrowseCertClick(Sender: TObject);
var
  FileName: string;
begin
  FileName := CertEdit.Text;
  if GetOpenFileName('', FileName, '', 'PEM Certificate (*.pem;*.crt;*.cer)|*.pem;*.crt;*.cer|All Files (*.*)|*.*', 'pem') then
    CertEdit.Text := FileName;
end;

procedure BrowseKeyClick(Sender: TObject);
var
  FileName: string;
begin
  FileName := KeyEdit.Text;
  if GetOpenFileName('', FileName, '', 'PEM Private Key (*.pem;*.key)|*.pem;*.key|All Files (*.*)|*.*', 'key') then
    KeyEdit.Text := FileName;
end;

procedure InitializeWizard();
var
  DescLbl, Hint1, Hint2, Lbl: TNewStaticText;
  TopPos: Integer;
begin
  ProvisionOK := False;

  { Page 1: Deployment Mode }
  ModePage := CreateCustomPage(wpSelectDir, CustomMessage('ModeTitle'), CustomMessage('ModeSubTitle'));
  DescLbl := TNewStaticText.Create(ModePage);
  DescLbl.Parent := ModePage.Surface;
  DescLbl.Caption := CustomMessage('ModeDesc');
  DescLbl.AutoSize := True;
  DescLbl.WordWrap := True;
  DescLbl.Width := ModePage.SurfaceWidth;
  DescLbl.Top := 0;

  RadioServer := TNewRadioButton.Create(ModePage);
  RadioServer.Parent := ModePage.Surface;
  RadioServer.Caption := CustomMessage('ModeServer');
  RadioServer.Top := DescLbl.Top + DescLbl.Height + ScaleY(16);
  RadioServer.Width := ModePage.SurfaceWidth;
  RadioServer.Checked := True;
  RadioServer.OnClick := @ModeRadioClick;

  Hint1 := TNewStaticText.Create(ModePage);
  Hint1.Parent := ModePage.Surface;
  Hint1.Caption := CustomMessage('ModeServerHint');
  Hint1.Left := ScaleX(20);
  Hint1.Top := RadioServer.Top + RadioServer.Height + ScaleY(4);
  Hint1.Width := ModePage.SurfaceWidth - ScaleX(20);
  Hint1.WordWrap := True;
  Hint1.AutoSize := True;

  RadioLocal := TNewRadioButton.Create(ModePage);
  RadioLocal.Parent := ModePage.Surface;
  RadioLocal.Caption := CustomMessage('ModeLocal');
  RadioLocal.Top := Hint1.Top + Hint1.Height + ScaleY(16);
  RadioLocal.Width := ModePage.SurfaceWidth;
  RadioLocal.OnClick := @ModeRadioClick;

  Hint2 := TNewStaticText.Create(ModePage);
  Hint2.Parent := ModePage.Surface;
  Hint2.Caption := CustomMessage('ModeLocalHint');
  Hint2.Left := ScaleX(20);
  Hint2.Top := RadioLocal.Top + RadioLocal.Height + ScaleY(4);
  Hint2.Width := ModePage.SurfaceWidth - ScaleX(20);
  Hint2.WordWrap := True;
  Hint2.AutoSize := True;

  LocalLanCheck := TNewCheckBox.Create(ModePage);
  LocalLanCheck.Parent := ModePage.Surface;
  LocalLanCheck.Caption := CustomMessage('ModeLocalLanCheck');
  LocalLanCheck.Left := ScaleX(20);
  LocalLanCheck.Top := Hint2.Top + Hint2.Height + ScaleY(8);
  LocalLanCheck.Width := ModePage.SurfaceWidth - ScaleX(20);
  LocalLanCheck.Checked := False;
  UpdateLocalLanState();

  WebSetupCheck := TNewCheckBox.Create(ModePage);
  WebSetupCheck.Parent := ModePage.Surface;
  WebSetupCheck.Caption := CustomMessage('ModeWebSetupCheck');
  WebSetupCheck.Left := 0;
  WebSetupCheck.Top := LocalLanCheck.Top + LocalLanCheck.Height + ScaleY(14);
  WebSetupCheck.Width := ModePage.SurfaceWidth;
  WebSetupCheck.Checked := True;

  { Opt-in: a second PostgreSQL server (127.0.0.1:54330) gives the first company a database. }
  CustomerDBCheck := TNewCheckBox.Create(ModePage);
  CustomerDBCheck.Parent := ModePage.Surface;
  CustomerDBCheck.Caption := CustomMessage('ModeCustomerDBCheck');
  CustomerDBCheck.Left := 0;
  CustomerDBCheck.Top := WebSetupCheck.Top + WebSetupCheck.Height + ScaleY(8);
  CustomerDBCheck.Width := ModePage.SurfaceWidth;
  CustomerDBCheck.Checked := False;

  { Page 2: Activation Code (company name and URL/port are fetched from this code) }
  ActivationPage := CreateInputQueryPage(ModePage.ID, CustomMessage('ActTitle'), CustomMessage('ActSubTitle'), CustomMessage('ActDesc'));
  ActivationPage.Add(CustomMessage('ActCodeLabel'), False);
  ActivationPage.Add(CustomMessage('ActServerLabel'), False);
  ActivationPage.Values[1] := 'https://accounts.spartask.ai';

  { Page 3: TLS Certificate (Server mode only; skipped automatically in Local PC mode) }
  NetworkPage := CreateCustomPage(ActivationPage.ID, CustomMessage('NetTitle'), CustomMessage('NetSubTitle'));
  Lbl := TNewStaticText.Create(NetworkPage);
  Lbl.Parent := NetworkPage.Surface;
  Lbl.Caption := CustomMessage('NetServerDesc');
  Lbl.Top := 0;
  Lbl.Width := NetworkPage.SurfaceWidth;
  Lbl.WordWrap := True;
  Lbl.AutoSize := True;

  TopPos := Lbl.Top + Lbl.Height + ScaleY(8);
  DomainLbl := TNewStaticText.Create(NetworkPage);
  DomainLbl.Parent := NetworkPage.Surface;
  DomainLbl.Caption := CustomMessage('NetDomainLabel');
  DomainLbl.Top := TopPos;
  DomainLbl.AutoSize := True;

  DomainEdit := TEdit.Create(NetworkPage);
  DomainEdit.Parent := NetworkPage.Surface;
  DomainEdit.Top := DomainLbl.Top + DomainLbl.Height + ScaleY(3);
  DomainEdit.Width := NetworkPage.SurfaceWidth;

  TopPos := DomainEdit.Top + DomainEdit.Height + ScaleY(10);
  RadioAcme := TNewRadioButton.Create(NetworkPage);
  RadioAcme.Parent := NetworkPage.Surface;
  RadioAcme.Caption := CustomMessage('TlsAcme');
  RadioAcme.Top := TopPos;
  RadioAcme.Width := NetworkPage.SurfaceWidth;
  RadioAcme.Checked := True;
  RadioAcme.OnClick := @TlsRadioClick;

  AcmeEmailLbl := TNewStaticText.Create(NetworkPage);
  AcmeEmailLbl.Parent := NetworkPage.Surface;
  AcmeEmailLbl.Caption := CustomMessage('NetAcmeEmailLabel');
  AcmeEmailLbl.Left := ScaleX(20);
  AcmeEmailLbl.Top := RadioAcme.Top + RadioAcme.Height + ScaleY(4);
  AcmeEmailLbl.AutoSize := True;

  AcmeEmailEdit := TEdit.Create(NetworkPage);
  AcmeEmailEdit.Parent := NetworkPage.Surface;
  AcmeEmailEdit.Left := ScaleX(20);
  AcmeEmailEdit.Top := AcmeEmailLbl.Top + AcmeEmailLbl.Height + ScaleY(2);
  AcmeEmailEdit.Width := NetworkPage.SurfaceWidth - ScaleX(20);

  RadioFiles := TNewRadioButton.Create(NetworkPage);
  RadioFiles.Parent := NetworkPage.Surface;
  RadioFiles.Caption := CustomMessage('TlsFiles');
  RadioFiles.Top := AcmeEmailEdit.Top + AcmeEmailEdit.Height + ScaleY(8);
  RadioFiles.Width := NetworkPage.SurfaceWidth;
  RadioFiles.OnClick := @TlsRadioClick;

  RadioInternal := TNewRadioButton.Create(NetworkPage);
  RadioInternal.Parent := NetworkPage.Surface;
  RadioInternal.Caption := CustomMessage('TlsInternal');
  RadioInternal.Top := RadioFiles.Top + RadioFiles.Height + ScaleY(8);
  RadioInternal.Width := NetworkPage.SurfaceWidth;
  RadioInternal.OnClick := @TlsRadioClick;

  Lbl := TNewStaticText.Create(NetworkPage);
  Lbl.Parent := NetworkPage.Surface;
  Lbl.Caption := CustomMessage('CertFileLabel');
  Lbl.Top := RadioInternal.Top + RadioInternal.Height + ScaleY(14);
  Lbl.AutoSize := True;

  CertEdit := TEdit.Create(NetworkPage);
  CertEdit.Parent := NetworkPage.Surface;
  CertEdit.Top := Lbl.Top + Lbl.Height + ScaleY(4);
  CertEdit.Width := NetworkPage.SurfaceWidth - ScaleX(85);

  CertBrowseBtn := TNewButton.Create(NetworkPage);
  CertBrowseBtn.Parent := NetworkPage.Surface;
  CertBrowseBtn.Caption := '...';
  CertBrowseBtn.Left := CertEdit.Left + CertEdit.Width + ScaleX(6);
  CertBrowseBtn.Top := CertEdit.Top - ScaleY(1);
  CertBrowseBtn.Width := ScaleX(75);
  CertBrowseBtn.Height := CertEdit.Height + ScaleY(2);
  CertBrowseBtn.OnClick := @BrowseCertClick;

  Lbl := TNewStaticText.Create(NetworkPage);
  Lbl.Parent := NetworkPage.Surface;
  Lbl.Caption := CustomMessage('KeyFileLabel');
  Lbl.Top := CertEdit.Top + CertEdit.Height + ScaleY(10);
  Lbl.AutoSize := True;

  KeyEdit := TEdit.Create(NetworkPage);
  KeyEdit.Parent := NetworkPage.Surface;
  KeyEdit.Top := Lbl.Top + Lbl.Height + ScaleY(4);
  KeyEdit.Width := NetworkPage.SurfaceWidth - ScaleX(85);

  KeyBrowseBtn := TNewButton.Create(NetworkPage);
  KeyBrowseBtn.Parent := NetworkPage.Surface;
  KeyBrowseBtn.Caption := '...';
  KeyBrowseBtn.Left := KeyEdit.Left + KeyEdit.Width + ScaleX(6);
  KeyBrowseBtn.Top := KeyEdit.Top - ScaleY(1);
  KeyBrowseBtn.Width := ScaleX(75);
  KeyBrowseBtn.Height := KeyEdit.Height + ScaleY(2);
  KeyBrowseBtn.OnClick := @BrowseKeyClick;

  UpdateCertFieldState();

  { Page 4: Admin Account & Backup }
  AdminPage := CreateCustomPage(NetworkPage.ID, CustomMessage('AdminTitle'), CustomMessage('AdminSubTitle'));
  Lbl := TNewStaticText.Create(AdminPage);
  Lbl.Parent := AdminPage.Surface;
  Lbl.Caption := CustomMessage('AdminDesc');
  Lbl.Top := 0;
  Lbl.Width := AdminPage.SurfaceWidth;
  Lbl.WordWrap := True;
  Lbl.AutoSize := True;

  TopPos := Lbl.Top + Lbl.Height + ScaleY(12);
  Lbl := TNewStaticText.Create(AdminPage);
  Lbl.Parent := AdminPage.Surface;
  Lbl.Caption := CustomMessage('AdminNameLabel');
  Lbl.Top := TopPos;
  Lbl.AutoSize := True;

  AdminNameEdit := TEdit.Create(AdminPage);
  AdminNameEdit.Parent := AdminPage.Surface;
  AdminNameEdit.Top := Lbl.Top + Lbl.Height + ScaleY(3);
  AdminNameEdit.Width := AdminPage.SurfaceWidth;

  Lbl := TNewStaticText.Create(AdminPage);
  Lbl.Parent := AdminPage.Surface;
  Lbl.Caption := CustomMessage('AdminEmailLabel');
  Lbl.Top := AdminNameEdit.Top + AdminNameEdit.Height + ScaleY(8);
  Lbl.AutoSize := True;

  AdminEmailEdit := TEdit.Create(AdminPage);
  AdminEmailEdit.Parent := AdminPage.Surface;
  AdminEmailEdit.Top := Lbl.Top + Lbl.Height + ScaleY(3);
  AdminEmailEdit.Width := AdminPage.SurfaceWidth;

  Lbl := TNewStaticText.Create(AdminPage);
  Lbl.Parent := AdminPage.Surface;
  Lbl.Caption := CustomMessage('AdminPassLabel');
  Lbl.Top := AdminEmailEdit.Top + AdminEmailEdit.Height + ScaleY(8);
  Lbl.AutoSize := True;

  AdminPassEdit := TPasswordEdit.Create(AdminPage);
  AdminPassEdit.Parent := AdminPage.Surface;
  AdminPassEdit.Top := Lbl.Top + Lbl.Height + ScaleY(3);
  AdminPassEdit.Width := AdminPage.SurfaceWidth;

  Lbl := TNewStaticText.Create(AdminPage);
  Lbl.Parent := AdminPage.Surface;
  Lbl.Caption := CustomMessage('AdminPassConfirmLabel');
  Lbl.Top := AdminPassEdit.Top + AdminPassEdit.Height + ScaleY(8);
  Lbl.AutoSize := True;

  AdminPassConfirmEdit := TPasswordEdit.Create(AdminPage);
  AdminPassConfirmEdit.Parent := AdminPage.Surface;
  AdminPassConfirmEdit.Top := Lbl.Top + Lbl.Height + ScaleY(3);
  AdminPassConfirmEdit.Width := AdminPage.SurfaceWidth;

  BackupCheckBox := TNewCheckBox.Create(AdminPage);
  BackupCheckBox.Parent := AdminPage.Surface;
  BackupCheckBox.Caption := CustomMessage('BackupCheck');
  BackupCheckBox.Top := AdminPassConfirmEdit.Top + AdminPassConfirmEdit.Height + ScaleY(12);
  BackupCheckBox.Width := AdminPage.SurfaceWidth;
  BackupCheckBox.Checked := True;
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := False;
  if IsUpgrade() then
  begin
    if (PageID = ModePage.ID) or (PageID = ActivationPage.ID) or (PageID = NetworkPage.ID) or (PageID = AdminPage.ID) then
      Result := True;
    Exit;
  end;
  { Browser setup skips Activation and Admin pages; everything finishes in /setup. }
  if WebSetupCheck.Checked and ((PageID = ActivationPage.ID) or (PageID = AdminPage.ID)) then
  begin
    Result := True;
    Exit;
  end;
  { In Local PC mode, skip the TLS page. }
  if (PageID = NetworkPage.ID) and (not IsServerMode()) then
    Result := True;
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  if CurPageID = NetworkPage.ID then
    UpdateCertFieldState();
  if (CurPageID = wpFinished) and (not ProvisionOK) then
  begin
    WizardForm.FinishedHeadingLabel.Caption := CustomMessage('FinishedFailedHeading');
    WizardForm.FinishedLabel.Caption := Format(CustomMessage('FinishedFailedBody'), [LastInstallError]);
  end;
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Email, Pass: string;
begin
  Result := True;

  if CurPageID = ActivationPage.ID then
  begin
    if Trim(ActivationPage.Values[0]) = '' then
    begin
      MsgBox(CustomMessage('ErrActivationRequired'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
  end;

  if CurPageID = NetworkPage.ID then
  begin
    if WebSetupCheck.Checked and (Trim(DomainEdit.Text) = '') then
    begin
      MsgBox(CustomMessage('ErrDomainRequired'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
    if WebSetupCheck.Checked and RadioAcme.Checked and (Pos('@', Trim(AcmeEmailEdit.Text)) < 2) then
    begin
      MsgBox(CustomMessage('ErrAcmeEmailRequired'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
    if RadioFiles.Checked and ((Trim(CertEdit.Text) = '') or (Trim(KeyEdit.Text) = '')) then
    begin
      MsgBox(CustomMessage('ErrCertRequired'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
  end;

  if CurPageID = AdminPage.ID then
  begin
    Email := Trim(AdminEmailEdit.Text);
    Pass := AdminPassEdit.Text;
    if (Trim(AdminNameEdit.Text) = '') or (Pos('@', Email) < 2) then
    begin
      MsgBox(CustomMessage('ErrAdminRequired'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
    if (Length(Pass) < 12) or (Length(Pass) > 72) then
    begin
      MsgBox(CustomMessage('ErrPassLen'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
    if Pass <> AdminPassConfirmEdit.Text then
    begin
      MsgBox(CustomMessage('ErrPassMismatch'), mbError, MB_OK);
      Result := False;
      Exit;
    end;
  end;
end;

procedure BackupExistingBinariesForRollback();
var
  FindRec: TFindRec;
  SrcDir, DstDir: string;
begin
  SrcDir := ExpandConstant('{app}\bin');
  DstDir := RollbackBinDir();
  if not DirExists(SrcDir) then
    Exit;
  ForceDirectories(DstDir);
  if FindFirst(SrcDir + '\*.exe', FindRec) then
  begin
    try
      repeat
        FileCopy(SrcDir + '\' + FindRec.Name, DstDir + '\' + FindRec.Name, False);
      until not FindNext(FindRec);
    finally
      FindClose(FindRec);
    end;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ExePath: string;
  ResultCode: Integer;
begin
  Result := '';
  if not IsUpgrade() then
    Exit;

  ExePath := ExpandConstant('{app}\spartaskctl.exe');
  if not FileExists(ExePath) then
    Exit;

  { 1. Take encrypted backup before stopping service. }
  if (not Exec(ExePath, '-dir "' + DataDir() + '" backup', '', SW_HIDE, ewWaitUntilTerminated, ResultCode)) or (ResultCode <> 0) then
  begin
    Result := CustomMessage('ErrBackupFailed');
    Exit;
  end;
  { 2. Stop running service so binaries can be replaced cleanly. }
  if (not Exec(ExePath, '-dir "' + DataDir() + '" native stop', '', SW_HIDE, ewWaitUntilTerminated, ResultCode)) or (ResultCode <> 0) then
  begin
    Result := CustomMessage('ErrBackupFailed');
    Exit;
  end;
  { 3. Save previous binaries so native upgrade can roll back automatically on failure. }
  BackupExistingBinariesForRollback();
end;

function QuoteArg(const S: string): string;
begin
  Result := '"' + S + '"';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ExePath, Params, ModeVal, ActCode, LicSrv: string;
  ResultCode, LogStartLine: Integer;
begin
  if CurStep <> ssPostInstall then
    Exit;

  ProvisionOK := False;
  LastInstallError := '';
  ExePath := ExpandConstant('{app}\spartaskctl.exe');
  LogStartLine := GetInstallLogLineCount();

  if IsUpgrade() then
  begin
    WizardForm.StatusLabel.Caption := CustomMessage('StatusUpgrading');
    Params := '-dir ' + QuoteArg(DataDir()) +
      ' native upgrade -no-backup' +
      ' -program-dir ' + QuoteArg(ExpandConstant('{app}')) +
      ' -rollback-bin ' + QuoteArg(RollbackBinDir()) +
      ' -version ' + QuoteArg('{#AppVersion}');
    if Exec(ExePath, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) and (ResultCode = 0) then
      ProvisionOK := True
    else
    begin
      LastInstallError := ReadLastInstallError(LogStartLine);
      MsgBox(Format(CustomMessage('ErrProvisionFailed'), [ResultCode, LastInstallError]), mbError, MB_OK);
    end;
    Exit;
  end;

  WizardForm.StatusLabel.Caption := CustomMessage('StatusProvisioning');

  if IsServerMode() then
    ModeVal := 'server'
  else
    ModeVal := 'local';

  { Run pre-flight port check before provisioning a fresh installation. }
  Params := '-dir ' + QuoteArg(DataDir()) + ' native preflight -mode ' + ModeVal;
  if (ModeVal = 'local') and LocalLanCheck.Checked then
    Params := Params + ' -lan';
  if CustomerDBCheck.Checked then
    Params := Params + ' -customer-db';
  if (not Exec(ExePath, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode)) or (ResultCode <> 0) then
  begin
    LastInstallError := CustomMessage('ErrPreflightFailed');
    MsgBox(LastInstallError, mbError, MB_OK);
    Exit;
  end;

  if WebSetupCheck.Checked then
  begin
    Params := '-dir ' + QuoteArg(DataDir()) +
      ' native install -y -web-setup' +
      ' -mode ' + ModeVal +
      ' -program-dir ' + QuoteArg(ExpandConstant('{app}')) +
      ' -version ' + QuoteArg('{#AppVersion}') +
      ' -backup-job=true';

    if ModeVal = 'server' then
    begin
      Params := Params + ' -domain ' + QuoteArg(Trim(DomainEdit.Text));
      if RadioFiles.Checked then
        Params := Params + ' -tls files -cert ' + QuoteArg(Trim(CertEdit.Text)) + ' -key ' + QuoteArg(Trim(KeyEdit.Text))
      else if RadioInternal.Checked then
        Params := Params + ' -tls internal'
      else
        Params := Params + ' -tls acme -admin-email ' + QuoteArg(Trim(AcmeEmailEdit.Text));
    end
    else if LocalLanCheck.Checked then
      Params := Params + ' -lan';
    if CustomerDBCheck.Checked then
      Params := Params + ' -customer-db=true';

    if Exec(ExePath, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) and (ResultCode = 0) then
      ProvisionOK := True
    else
    begin
      LastInstallError := ReadLastInstallError(LogStartLine);
      MsgBox(Format(CustomMessage('ErrProvisionFailed'), [ResultCode, LastInstallError]), mbError, MB_OK);
    end;
    Exit;
  end;

  { Classic activation-code flow uses -mode auto so the mode always matches the code's URL. }
  ActCode := Trim(ActivationPage.Values[0]);
  LicSrv := Trim(ActivationPage.Values[1]);

  Params := '-dir ' + QuoteArg(DataDir()) +
    ' native install -y' +
    ' -mode auto' +
    ' -program-dir ' + QuoteArg(ExpandConstant('{app}')) +
    ' -version ' + QuoteArg('{#AppVersion}') +
    ' -activation ' + QuoteArg(ActCode) +
    ' -license-server ' + QuoteArg(LicSrv) +
    ' -admin-email ' + QuoteArg(Trim(AdminEmailEdit.Text)) +
    ' -admin-name ' + QuoteArg(Trim(AdminNameEdit.Text));

  if ModeVal = 'server' then
  begin
    if RadioFiles.Checked then
      Params := Params + ' -tls files -cert ' + QuoteArg(Trim(CertEdit.Text)) + ' -key ' + QuoteArg(Trim(KeyEdit.Text))
    else if RadioInternal.Checked then
      Params := Params + ' -tls internal'
    else
      Params := Params + ' -tls acme';
  end
  else if LocalLanCheck.Checked then
    Params := Params + ' -lan';
  if CustomerDBCheck.Checked then
    Params := Params + ' -customer-db=true';

  if BackupCheckBox.Checked then
    Params := Params + ' -backup-job=true'
  else
    Params := Params + ' -backup-job=false';

  { Pass admin password exclusively through process environment, never command line. }
  SetEnvironmentVariable('SPARTASK_ADMIN_PASSWORD', AdminPassEdit.Text);
  try
    if Exec(ExePath, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) and (ResultCode = 0) then
      ProvisionOK := True
    else
    begin
      LastInstallError := ReadLastInstallError(LogStartLine);
      MsgBox(Format(CustomMessage('ErrProvisionFailed'), [ResultCode, LastInstallError]), mbError, MB_OK);
    end;
  finally
    SetEnvironmentVariable('SPARTASK_ADMIN_PASSWORD', '');
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  ExePath, Params: string;
  ResultCode: Integer;
begin
  if CurUninstallStep = usUninstall then
  begin
    ExePath := ExpandConstant('{app}\spartaskctl.exe');
    if FileExists(ExePath) then
    begin
      Params := '-dir ' + QuoteArg(DataDir()) + ' native uninstall';
      if (not UninstallSilent) and (MsgBox(CustomMessage('PurgePrompt'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES) then
        Params := Params + ' -purge';
      Exec(ExePath, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    end;
  end;
end;

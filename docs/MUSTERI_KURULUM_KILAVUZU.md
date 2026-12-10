# SparTask Müşteri Kurulum Kılavuzu

Bu kılavuz, SparTask'ı kendi bilgisayarınıza, ofis ağınıza veya sunucunuza kurmanız için hazırlanmıştır. Kurulum sırasında tüm verileriniz kendi cihazınızda veya sunucunuzda kalır.

---

## 1. Hangi kurulum size uygun? (30 saniyede karar)

| Kullanım senaryosu | Önerilen yöntem | Alan adı / Port gerekir mi? | Mobil uygulama erişimi |
| :--- | :--- | :--- | :--- |
| **Tek bilgisayarda deneme / kişisel kullanım** | Windows `SparTask-Setup.exe` → **Yerel PC (`localhost`)** | Hayır | Yalnızca bu PC |
| **Küçük ofis / aynı Wi-Fi'daki telefon ve PC'ler** | Windows `SparTask-Setup.exe` → **Yerel PC** + **"Aynı ağdaki cihazlardan erişime izin ver"** kutucuğu | Hayır | Aynı Wi-Fi'da QR kod ile |
| **Her yerden erişim (saha ekibi, dış ofis, internet)** | Linux VPS / Ubuntu 24.04 (`install.sh` veya `cloud-init.yaml`) veya Windows Server → **Sunucu (Alan adı + HTTPS)** | Evet (`spartask.firmaniz.com` + 80/443 açık + statik IP) | Her yerden QR kod ile (HTTPS) |
| **Kapalı kurumsal ağ / sadece VPN** | Linux sunucu veya Windows Server → **Sunucu** + `-tls files` (kurum içi CA sertifikası) | Kurum içi DNS + kurum PEM sertifikası | VPN üzerinden (kurum CA güvenilir ise) |

> **Önemli:** Ev veya küçük ofis internet hatlarının çoğunda (CGNAT) dışarıdan 80/443 portu açılamaz. Her yerden erişim gerekiyorsa küçük bir bulut sunucu (VPS, Ubuntu 24.04, 2 vCPU / 4 GB RAM) kullanmanız en sorunsuz ve güvenli yöntemdir.

---

## 2. Başlamadan önce kontrol listesi

- **Donanım:** En az 2 çekirdek işlemci, 4 GB RAM, 10 GB boş disk alanı (üretim için 64 GB önerilir), 64-bit (x86_64) işletim sistemi.
- **Sistem saati:** Bilgisayar veya sunucu saati güncel olmalıdır (otomatik saat / NTP açık).
- **SparTask hesabı:** Ücretsiz `community-v2` veya ücretli on-prem lisans aktivasyonu için [accounts.spartask.ai](https://accounts.spartask.ai) hesabınız hazır olmalıdır.
- **Alan adı kullanacaksanız (Sunucu modu):**
  - Alan adınızın DNS ayarlarında `A` kaydı sunucunuzun genel (statik) IP adresine yönlendirilmiş olmalıdır (örn. `spartask.firmaniz.com.tr` → `203.0.113.10`).
  - Sunucunun güvenlik duvarında `80/TCP` ve `443/TCP` portları açık olmalıdır (Let's Encrypt otomatik HTTPS sertifikası için).

---

## 3. Windows kurulumu (Kişisel PC, Ofis Ağı veya Windows Server)

Windows kurulumu Hyper-V veya Docker gerektirmez; PostgreSQL, NATS ve SparTask servisleri tek paket halinde yerel Windows servisi olarak kurulur.

### Adım 1 — Aktivasyon kodunu alın (klasik yöntem) veya Web Kurulumu kullanın

1. Tarayıcıda **[accounts.spartask.ai/onprem](https://accounts.spartask.ai/onprem)** adresine gidin ve SparTask hesabınızla giriş yapın.
2. **Yeni kurulum** bölümünde:
   - **Firma adı:** Kurumunuzun adını yazın.
   - **Kurulum adresi:**
     - Tek PC veya ofis Wi-Fi için: `http://localhost:8080`
     - Alan adlı Windows Server için: `https://spartask.firmaniz.com.tr`
3. On-prem lisans sözleşmesini onaylayıp **Kurulumu kaydet ve aktivasyon kodu al** düğmesine basın.
4. Ekranda görünen aktivasyon kodunu kopyalayın (kod 24 saat geçerlidir).

> **İpucu (Tarayıcı kurulumu):** Komut satırından `spartaskctl native install -mode local -lan -web-setup` (veya sunucu için `-mode server -domain spartask.firmaniz.com.tr -web-setup`) çalıştırıldığında kurulum bitiminde tarayıcıda `/setup` sihirbazı açılır; lisans aktivasyonu, firma/yönetici oluşturma ve SMTP ayarları tamamen web ekranından tamamlanır.

### Adım 2 — `SparTask-Setup.exe` sihirbazını çalıştırın

1. İndirdiğiniz `SparTask-Setup.exe` dosyasına çift tıklayın (Yönetici izni ister).
   - *Windows SmartScreen uyarısı çıkarsa:* **Ek bilgi** → **Yine de çalıştır** seçeneğine tıklayın.
2. **Kurulum türü** ekranında:
   - **Yerel PC (`localhost`)** seçerseniz ve aynı Wi-Fi'daki telefonların/bilgisayarların bağlanmasını istiyorsanız **"Aynı ağdaki cihazlardan erişime izin ver (ofis Wi-Fi / mobil)"** kutucuğunu işaretleyin.
   - **Sunucu (alan adı + HTTPS)** seçerseniz alan adı ve sertifika seçeneğini belirleyin.
3. Aktivasyon kodunu, ilk yönetici e-posta adresini, adını ve şifresini (en az 12 karakter) girin.
4. **Kur** düğmesine basın. Kurulum tamamlandığında SparTask tarayıcınızda otomatik açılır.

### Ofis Wi-Fi erişimini sonradan açıp kapatmak

Kurulum sırasında yerel ağ erişimini işaretlemediyseniz veya sonradan kapatmak isterseniz PowerShell'i **Yönetici olarak** açıp şu komutları kullanabilirsiniz:

```powershell
& "C:\Program Files\SparTask\spartaskctl.exe" native lan enable
& "C:\Program Files\SparTask\spartaskctl.exe" native lan disable
& "C:\Program Files\SparTask\spartaskctl.exe" native lan status
```

> Güvenlik notu: Yerel ağ erişimi Windows Güvenlik Duvarı'nda yalnızca **Özel Ağ (Private)** profili için açılır; herkese açık (Public) Wi-Fi ağlarında kapalı kalır.

---

## 4. Linux sunucu / VPS kurulumu (Ubuntu 24.04)

### Seçenek A — Mevcut Linux sunucuda tek komutla kurulum

1. [accounts.spartask.ai/onprem](https://accounts.spartask.ai/onprem) adresinden alan adınız (`https://spartask.firmaniz.com.tr`) için aktivasyon kodunuzu alın.
2. Sunucuya SSH ile bağlanıp şu komutu çalıştırın:

```bash
curl -fsSL https://get.spartask.ai | sudo sh -s -- \
  -activation <AKTIVASYON_KODU> \
  -license-server https://accounts.spartask.ai
```

3. Kurulum Docker eksikse kendisi kurar, imajları indirir, Let's Encrypt HTTPS sertifikasını alır, ilk yönetici bilgilerinizi sorar ve SparTask'ı başlatır.

> **Kapalı kurumsal ağda kendi sertifikanızla kurulum:** Sertifika (`fullchain.pem`) ve gizli anahtar (`privkey.pem`) dosyalarını sunucuya kopyalayıp komutun sonuna `-tls files -cert /root/fullchain.pem -key /root/privkey.pem` ekleyin.

### Seçenek B — Yeni bulut sunucu (VPS) açarken otomatik kurulum (`cloud-init`)

Hetzner, DigitalOcean, Contabo, AWS EC2 veya Proxmox üzerinde sıfırdan bir Ubuntu 24.04 sunucusu açarken bu paketteki [`cloud-init.yaml`](../cloud-init.yaml) şablonunu sunucunun **User Data / Cloud-Init** alanına yapıştırabilirsiniz. Sunucu ilk açıldığında SparTask'ı kendisi kurar ve hazır hale getirir.

---

## 5. Mobil uygulamayı QR kod ile bağlama

1. SparTask web arayüzüne yönetici veya kullanıcı hesabınızla giriş yapın.
2. Üst menüden **Mobil Uygulama** penceresini açın ve **Bağlan (QR)** sekmesine geçin.
   - Yerel ağ erişimi açık Windows kurulumlarında sistem bilgisayarınızın yerel ağ IP adresini (`http://192.168.x.x:8080`) otomatik olarak QR koda yazar.
3. Telefonunuzda **SparTask Mobil** uygulamasını açın, giriş ekranında **QR kod ile bağlan** düğmesine dokunun ve ekrandaki QR kodu okutun.
4. Sunucu adresi (ve gerekiyorsa çalışma alanı) otomatik dolar; yalnızca e-posta ve şifrenizle giriş yapın.

> Not: Tek firmalı yerel / ofis ağı kurulumlarında **Çalışma alanı** alanı isteğe bağlıdır; boş bırakabilirsiniz.

---

## 6. Kurulum sonrası mutlaka yapın

1. **Giden e-posta (SMTP) ayarlarını web üzerinden yapılandırın:**
   - Davet e-postaları ve şifre sıfırlama bağlantıları için web arayüzünde **Ayarlar → Entegrasyonlar → Sistem e-postası (SMTP)** kartından SMTP bilgilerinizi girip **Test e-postası gönder** ile doğrulayın. `.env` dosyasına elle müdahale etmeniz gerekmez.
2. **`.env` dosyasını güvenli bir yere yedekleyin:**
   - Windows: `C:\ProgramData\SparTask\.env`
   - Linux: `/opt/spartask/.env`
   - İçindeki `SECRET_KEY`, `BACKUP_ENCRYPTION_KEY` ve `SPARTASK_INSTALLATION_KEY` anahtarları olmadan şifreli yedekler açılamaz. Bu dosyayı yalnızca güvenli bir şifre yöneticisinde saklayın.
3. **Otomatik yedeklemeyi kontrol edin:**
   - Windows kurulumu her gece `03:30` için otomatik yedekleme görevi ekler. Yedekler `backups/` klasörüne şifreli olarak alınır.

---

## 7. Sık karşılaşılan durumlar ve çözümleri

| Durum | Nedeni ve çözümü |
| :--- | :--- |
| **Windows SmartScreen "Bilgisayarınızı korudu" uyarısı** | Yeni yayınlanan kurulum dosyalarında görülebilir. **Ek bilgi → Yine de çalıştır** ile devam edin. |
| **"Kurulum adresi eşleşmiyor" / mod hatası** | `accounts.spartask.ai/onprem` sayfasında yazdığınız adres ile kurulum modu eşleşmelidir (`http://localhost:8080` → Yerel PC, `https://alanadi.com` → Sunucu). |
| **Let's Encrypt sertifikası alınamıyor** | Alan adının `A` kaydının sunucu IP'sini gösterdiğinden, 80/443 portlarının güvenlik duvarı ve modemde açık olduğundan ve hattın CGNAT arkasında olmadığından emin olun. |
| **Dahili (Internal) CA ile mobil uygulama bağlanamıyor** | Kendinden imzalı (internal) sertifikalar mobil cihazlarda varsayılan olarak güvenilmez. Mobil erişim için ya ofis Wi-Fi yerel ağ modunu (HTTP) ya da gerçek alan adı + Let's Encrypt / kurumsal CA sertifikasını kullanın. |
| **Windows'ta `spartaskctl` `.env` erişim reddedildi hatası** | `.env` güvenlik nedeniyle yalnızca Yöneticilere açıktır. PowerShell veya Komut İstemi'ni sağ tıklayıp **Yönetici olarak çalıştır** ile açın. |
| **"Invalid license" / saat hatası** | Kurulum bilgisayarının tarihi ve saati gerçek zamandan 15 dakikadan fazla sapmıştır. Windows/Linux otomatik saat eşitlemeyi (NTP) açıp tekrar deneyin. |

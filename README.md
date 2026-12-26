<p align="center">
  <img src="web/public/favicon.svg" width="72" alt="">
</p>

<h1 align="center">Kokpit</h1>

<p align="center"><b>Sunucunun kokpiti.</b> Linux sunucun için güvenlik odaklı, tek dosyalık web kontrol paneli.</p>

Sunucunun durumunu, çalışan projelerini ve güvenliğini tek ekrandan izler; servisleri yönetir, bir şey ters gidince Telegram'dan haber verir.

- **Tek dosya:** Arayüz dahil tek bir Go binary'si (~8 MB). Node, veritabanı veya Docker gerekmez.
- **Hafif:** Çalışırken ~15 MB RAM. 1–2 GB'lık küçük VPS'ler için tasarlandı.
- **Az bağımlılıklı backend:** Go standart kütüphanesi; tek istisna Veritabanları uygulaması için iki yaygın sürücü (`go-sql-driver/mysql`, `jackc/pgx`).
- **Kendini günceller:** Yeni sürümleri GitHub'dan kontrol eder, panelden tek tıkla kurulur (SHA-256 doğrulamalı).

<p align="center">
  <img src="docs/ekran/guvenlik.png" alt="Güvenlik ekranı" width="820">
</p>
<p align="center">
  <img src="docs/ekran/sablon.png" alt="Bildirim şablonu düzenleyici" width="820">
</p>
<p align="center">
  <img src="docs/ekran/saldiri.png" alt="Saldırı haritası" width="820">
</p>
<p align="center">
  <img src="docs/ekran/web-saldirilari.png" alt="Web saldırıları" width="820">
</p>
<p align="center">
  <img src="docs/ekran/siteler.png" alt="Yeni site sihirbazı" width="820">
</p>
<p align="center">
  <img src="docs/ekran/deploy.png" alt="Deploy çıktısı" width="820">
</p>
<p align="center">
  <img src="docs/ekran/dosyalar.png" alt="Dosya gezgini" width="820">
</p>
<p align="center">
  <img src="docs/ekran/uptime.png" alt="Uptime izleme" width="820">
</p>

## Özellikler

| | |
|---|---|
| **Sistem** | CPU, RAM, swap, disk, ağ, load, sıcaklık · canlı ve 7 günlük grafikler · en çok kaynak harcayan süreçler |
| **Projeler** | PM2 süreçleri, Docker container'ları, systemd servisleri · başlat / durdur / yeniden başlat · canlı log (arama, duraklatma) |
| **Uptime** | Siteleri ve OIDC kimlik sağlayıcılarını dakikada bir kontrol eder · 24 saat / 7 gün / 30 gün erişilebilirlik · yanıt süresi grafiği · kesinti geçmişi · SSL bitiş uyarısı |
| **Deploy** | GitHub'dan klonlama (gizli depolar için şifreli token) · tek tıkla git pull → derleme → PM2 yeniden başlatma → sağlık kontrolü · canlı çıktı · hata olursa otomatik geri alma · istenen sürüme dönüş |
| **Dosyalar** | İzin verilen klasörlerde dosya gezgini · sürükle bırak yükleme (büyük dosyalar parça parça, kaldığı yerden devam) · düzenleme · önizleme · zip indirme |
| **Telegram** | Bildirimler ve isteğe bağlı komutlar: `/durum`, `/siteler`, `/deploy`, `/saldirimodu` (onay butonlu) · sadece senin sohbetin |
| **Terminal** | Tarayıcıdan sunucu kabuğu · 15 dk boşta kapanır · her açılış kaydedilir ve Telegram'a bildirilir |
| **Veritabanları** | MySQL, MariaDB ve PostgreSQL (bu sunucu, başka sunucu veya hosting) · tablo gezgini ve satır düzenleme · SQL editörü · sadece okuma modu · CSV/JSON dışa aktarma, SQL dökümü ve içe aktarma · şifreler şifreli saklanır |
| **Siteler** | Nginx domainleri ve yönlendikleri port · SSL bitiş tarihleri · yanıt süresi kontrolü · `nginx -t` ve reload · **yeni site sihirbazı** (Nginx + Cloudflare Tünel + DNS + uptime tek seferde, hata olursa geri alınır) · tünelsiz yayında A kaydı ve Let's Encrypt veya Cloudflare Origin ile HTTPS · Node, statik ve PHP (WordPress, Laravel) siteleri |
| **Güvenlik** | 0–100 güvenlik skoru ve çözüm önerileri · Nginx'in bilinmeyen alan adlarına başka site göstermesine karşı tek tıkla varsayılan site · SSH saldırıları ve başarılı girişler · açık portlar · fail2ban ile IP engelleme · bekleyen güncellemeler |
| **Firewall** | Dinleyen portlar ve dışarıya açık olanlar · UFW kurallarını ekleme / silme · açarken otomatik geri alma (onaylamazsan kendiliğinden kapanır) · SSH'ı kilitlemeye karşı koruma |
| **Saldırılar** | SSH saldırılarının ülkelere göre dünya haritası · en çok deneyen IP'ler · ülke verisi sunucuda yerel (DB-IP Lite) · port taraması tespiti (internet geneli / hedefli ayrımı, isteğe bağlı otomatik engelleme) · web saldırıları (SQL injection, hassas dosya arama, saldırı araçları) ve dışarı sızan dosya tespiti · Cloudflare arkasında Nginx'e gerçek ziyaretçi IP'sini tek tıkla kaydettirme |
| **Log kuralları** | Uygulama loglarındaki şüpheli satırlara göre IP engelleme (fail2ban benzeri, panelden) · kaydetmeden önce mevcut loglarda deneme |
| **Cloudflare** (isteğe bağlı) | API token ile: IP engelleme · Under Attack modu (panelden veya Telegram'dan) · Cloudflare güvenlik olayları · yeni siteler için DNS kaydı · token tarayıcıya hiç gönderilmez |
| **Bildirimler** | Telegram: servis veya site çöktü, disk doluyor, CPU/RAM yüksek, **yeni IP'den SSH girişi**, hedefli port taraması, dışarıya yeni port açıldı, **hassas dosya dışarıdan okunabiliyor**, deploy sonucu, panele hatalı giriş, yeni sürüm · her olay için düzenlenebilir mesaj şablonu ve canlı önizleme |
| **Çalışma alanı** | Uygulama ekranı · davet bağlantısıyla kullanıcı ekleme · Yönetici, Üye ve özel roller (uygulama başına izin) · profil ve profil fotoğrafı · Kişiler · **Notlar** (Markdown, klasörler, paylaşma) · **Görevler** (Kanban, atama, yorumlar) · **Dosyalarım** (kota, paylaşım, parça parça yükleme) · **Kod** editörü · **Galeri** (albümler) · **Medya** (video, müzik, çalma listeleri) · **Sohbet** (birebir ve grup, gerçek zamanlı) · panel içi bildirimler · verisi seçtiğin MySQL/MariaDB/PostgreSQL veritabanında · tamamen kapatılabilir |
| **Ayarlar** | Her şey panelden: Telegram, eşikler, izlenen servisler, Cloudflare, klasör erişimleri ve terminal, şifre ve 2FA, kullanıcılar · açık/koyu tema |
| **Kayıtlar** | Panelde yapılan her işlem (kim, ne zaman, hangi IP) · açık oturumlar |

## Güvenlik modeli

```
Tarayıcı → Cloudflare Access → Cloudflare Tunnel → 127.0.0.1:3100 → Panel (şifre + TOTP 2FA)
```

- Panel **sadece `127.0.0.1`'de dinler**; sunucuda dışarıya açık port gerektirmez
- Şifre (PBKDF2-SHA256, 600k tur) + **TOTP 2FA**; aynı kod iki kez kullanılamaz
- 15 dakikada 5 hatalı deneme → IP kilitlenir ve Telegram'a bildirim gider
- Oturum çerezi HttpOnly + Secure + SameSite=Strict, IP'ye bağlı, en fazla 12 saat
- CSRF koruması, sıkı CSP, iframe'e gömülemez
- Komutlar shell kullanılmadan çalıştırılır, servis adları beyaz listeyle doğrulanır
- **Roller:** sunucu sayfaları ve API'leri sadece Yönetici rolüne açıktır; kontrol menüde değil API düzeyinde yapılır ve her adresi deneyen bir testle doğrulanır. Herkes için 2FA zorunludur

> Panel root olarak çalışır ve sunucunu tamamen yönetebilir. **Mutlaka** Cloudflare Access (veya VPN) arkasına koy.

## Kurulum

Gereksinimler: systemd kullanan bir Linux (Ubuntu 22.04+ / Debian 12+ önerilir), amd64 veya arm64, root erişimi.

```bash
curl -fsSL https://github.com/OsmanxCan/kokpit/releases/latest/download/install.sh -o install.sh
sudo bash install.sh
```

Script binary'yi indirir, SHA-256'sını doğrular, systemd servisini kurar ve senden panel kullanıcısını (şifre + 2FA) oluşturmanı ister.

Sonraki adımlar (Cloudflare Tunnel, Access, Telegram, sunucu sertleştirme) için: **[REHBER.md](REHBER.md)**

## Güncelleme

Panel 6 saatte bir GitHub'daki son sürümü kontrol eder. Yeni sürüm çıkınca kenar çubuğunda görünür ve Telegram'a bildirim gelir.

- **Panelden:** Güncellemeler → *Sürümü kur*
- **Terminalden:** `sudo kokpit guncelle`

Neler değişti: [CHANGELOG.md](CHANGELOG.md) · Sırada ne var: [PLAN.md](PLAN.md)

## Kendi bilgisayarında çalıştırma / geliştirme

**[GELISTIRME.md](GELISTIRME.md)**

```bash
git clone https://github.com/OsmanxCan/kokpit && cd kokpit
./dev.sh        # http://localhost:5173
```

## Lisans

[MIT](LICENSE)

Üçüncü taraf veriler:
- Ülke veritabanı: [IP Geolocation by DB-IP](https://db-ip.com) (CC BY 4.0), sunucuya ayda bir indirilir
- Dünya haritası: [svg-maps/world](https://github.com/VictorCazanave/svg-maps) (CC BY 4.0), boyutu küçültülerek kullanılıyor

---

### English

**Kokpit** (Turkish for *cockpit*) is a lightweight, security-focused web control panel for Linux servers: system metrics, PM2 / Docker / systemd management with live logs, Nginx sites and SSL expiry, a security score with SSH attack analysis, UFW and fail2ban, port scan and web attack detection, uptime monitoring, one-click git deploys, a file manager and web terminal, a new-site wizard (Nginx + Cloudflare Tunnel + DNS), optional Cloudflare integration, Telegram alerts and commands, an audit log, and self-update from GitHub Releases. A single dependency-free Go binary (~15 MB RAM) with an embedded React UI. Designed to sit behind Cloudflare Tunnel + Access, with password + TOTP 2FA. The interface is in Turkish.

Install: `curl -fsSL https://github.com/OsmanxCan/kokpit/releases/latest/download/install.sh -o install.sh && sudo bash install.sh`

# Kurulum Rehberi

Bu rehber, paneli bir sunucuya kurup internetten güvenli şekilde erişilebilir hale getirmeyi adım adım anlatır.

```
Tarayıcı → Cloudflare Access (e-posta doğrulama) → Cloudflare Tunnel → 127.0.0.1:3100 → Panel (şifre + 2FA)
```

1. [SSH anahtarı](#1-ssh-anahtarı)
2. [Paneli kur](#2-paneli-kur)
3. [Sunucuyu sertleştir](#3-sunucuyu-sertleştir)
4. [Cloudflare Tunnel](#4-cloudflare-tunnel)
5. [Cloudflare Access](#5-cloudflare-access)
6. [Telegram bildirimleri](#6-telegram-bildirimleri)
7. [Ayarlar](#7-ayarlar)
8. [Cloudflare API token (isteğe bağlı)](#8-cloudflare-api-token-isteğe-bağlı)
9. [Yeni site sihirbazı](#9-yeni-site-sihirbazı)
10. [Veritabanları](#10-veritabanları)
11. [Kullanıcılar ve çalışma alanı](#11-kullanıcılar-ve-çalışma-alanı)
12. [Telefon uygulaması ve bildirimler](#12-telefon-uygulaması-ve-bildirimler)
13. [Disk doluyor: Dosya Feneri](#13-disk-doluyor-dosya-feneri)
14. [Sık karşılaşılan durumlar](#14-sık-karşılaşılan-durumlar)

---

## 1. SSH anahtarı

Sertleştirme adımı SSH'ta şifreyle girişi kapatır. Önce kendi bilgisayarından anahtarla girebildiğinden emin ol:

```bash
ssh-keygen -t ed25519            # anahtarın yoksa
ssh-copy-id root@SUNUCU_IP
ssh root@SUNUCU_IP               # şifre sormadan girmeli
```

## 2. Paneli kur

Sunucuda:

```bash
curl -fsSL https://github.com/OsmanxCan/kokpit/releases/latest/download/install.sh -o install.sh
sudo bash install.sh
```

Kurulum sırasında panel kullanıcısını oluşturursun:

1. Kullanıcı adı ve şifre (en az 12 karakter)
2. Terminalde çıkan QR kodu **Aegis**, **2FAS** veya **Google Authenticator** ile okut
3. Uygulamadaki 6 haneli kodu yaz

Kurulumdan sonra panel `http://127.0.0.1:3100` adresinde çalışır. Bu adrese sadece sunucunun içinden erişilebilir.

**Şifreni değiştirmek veya 2FA'yı yeniden kurmak** için panelde **Ayarlar → Hesabım** sayfasını kullan. **Panele giremiyorsan** (şifreni veya telefonunu kaybettiysen) sunucuda şunu çalıştır; eski oturumlar kapanır:

```bash
sudo kokpit kullanici-ekle
```

## 3. Sunucuyu sertleştir

```bash
curl -fsSL https://github.com/OsmanxCan/kokpit/releases/latest/download/sertlestir.sh -o sertlestir.sh
sudo bash sertlestir.sh
```

Script her adımı ayrı sorar. **SSH ve firewall adımlarında 5 dakikalık otomatik geri alma** var. Değişiklikten sonra yeni bir terminalden girip test et. 5 dakika içinde onaylamazsan değişiklik kendiliğinden geri alınır, yani sunucunun dışında kalmazsın.

| Adım | Ne yapar |
|---|---|
| SSH | Şifreyle giriş kapanır, root sadece anahtarla girer, 3 deneme hakkı |
| Fail2ban | 10 dakikada 5 hatalı SSH denemesi → 1 saat ban (tekrarlarsa süre artar). Senin IP'n beyaz listede |
| UFW | Gelen her şey kapalı. Açık portları algılayıp tek tek sorar. 80/443'ü sadece Cloudflare'e açabilir |
| Uygulamalar | Tüm arayüzlerde dinleyen Node/PHP/Python uygulamalarını gösterir, localhost'a nasıl bağlanacağını anlatır |
| Güncellemeler | Otomatik güvenlik güncellemelerini açar |

> **80/443'ü sadece Cloudflare'e açacaksan**, tüm domainlerinin Cloudflare DNS'te **turuncu bulut (Proxied)** olması gerekir. Gri buluttaki siteler erişilemez olur.

## 4. Cloudflare Tunnel

Tünel, sunucunda port açmadan paneli internete bağlar.

**cloudflared kurulu değilse:**

```bash
curl -fsSL https://pkg.cloudflare.com/cloudflare-main.gpg | sudo tee /usr/share/keyrings/cloudflare-main.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/cloudflare-main.gpg] https://pkg.cloudflare.com/cloudflared $(lsb_release -cs) main" | sudo tee /etc/apt/sources.list.d/cloudflared.list
sudo apt update && sudo apt install cloudflared
cloudflared tunnel login
cloudflared tunnel create sunucu
```

**`/etc/cloudflared/config.yml`:**

```yaml
tunnel: <TUNEL_ID>
credentials-file: /root/.cloudflared/<TUNEL_ID>.json

ingress:
  - hostname: panel.alanadin.com
    service: http://127.0.0.1:3100
  # ... diğer kayıtların ...
  - service: http_status:404     # en sonda kalmalı
```

```bash
cloudflared tunnel route dns <TUNEL_ID> panel.alanadin.com
sudo cloudflared service install      # ilk kez kuruyorsan
sudo systemctl restart cloudflared
```

## 5. Cloudflare Access

**Bu adımı atlama.** Access olmadan panelin giriş sayfası herkese açık olur.

1. [one.dash.cloudflare.com](https://one.dash.cloudflare.com) → **Access → Applications → Add an application → Self-hosted**
2. Application domain: `panel.alanadin.com`
3. Session duration: 24 hours
4. Policy: **Allow** → Include → **Emails** → kendi e-posta adresin
5. Kaydet

Artık panel adresini açınca önce Cloudflare e-postana bir kod gönderir, ardından panelin şifre + 2FA ekranı gelir.

## 6. Telegram bildirimleri

Panelde **Ayarlar → Telegram** sayfasını aç. Sayfadaki adımları izle:

1. Telegram'da **@BotFather** → `/newbot` → bota bir ad ver → verdiği **token**'ın tamamını kopyala
2. Botunun sayfasını açıp **Başlat**'a bas
3. **@userinfobot**'a `/start` yaz → gelen **Id** senin chat id'n
4. Token ve chat id'yi gir → **Test mesajı gönder** → **Kaydet**

Hangi olayların bildirileceğini, tekrar bekleme sürelerini ve mesaj şablonlarını **Ayarlar → Bildirimler** sayfasından değiştirebilirsin. Şablonlarda `{{servis}}`, `{{ip}}`, `{{sunucu}}` gibi değişkenler ve `<b>kalın</b>`, `<i>italik</i>`, `<code>kod</code>` biçimleri kullanılabilir.

| Varsayılan seviye | Olay |
|---|---|
| 🔴 Kritik | PM2 süreci veya izlenen servis çöktü · site çöktü · disk doluyor · deploy başarısız · **daha önce görülmemiş IP'den SSH girişi** · **hassas dosya dışarıdan okunabiliyor** |
| 🟡 Uyarı | CPU/RAM uzun süre yüksek · Docker container durdu · SSL sertifikası bitiyor · yoğun SSH saldırısı · hedefli port taraması · dışarıya yeni port açıldı · log kuralı IP engelledi · web terminali açıldı · panele hatalı giriş |
| 🔵 Bilgi | SSH girişi · panele giriş · yeni Kokpit sürümü |
| 🟢 Düzeldi | Çöken süreç veya site tekrar çalışıyor · deploy tamamlandı · Kokpit başladı · güncelleme kuruldu |

**Telegram komutları** (isteğe bağlı, varsayılan kapalı) yine **Ayarlar → Telegram** sayfasından açılır: `/durum`, `/servisler`, `/siteler`, `/deploy`, `/yenidenbaslat` ve Cloudflare token'ı varsa `/saldirimodu`. Bot sadece kayıtlı chat id'den gelen mesajlara yanıt verir; deploy, yeniden başlatma ve saldırı modu önce onay butonu ister.

## 7. Ayarlar

Günlük ayarların hepsi panelde **Ayarlar** sayfasında:

| Sekme | İçerik |
|---|---|
| Genel | CPU / RAM / disk eşikleri, SSH saldırı eşiği, oturumu IP'ye bağlama, güncelleme kontrolü |
| Telegram | Bot token, chat id, bağlantı testi |
| Bildirimler | Her olayı aç/kapa, bekleme süresi, mesaj şablonu ve önizleme |
| İzlenen servisler | Çökünce bildirim gönderilecek systemd servisleri |
| Cloudflare | İsteğe bağlı API token, alan adları ve Under Attack modu, Cloudflare'de engellenen IP'ler ([8. bölüm](#8-cloudflare-api-token-isteğe-bağlı)) |
| Dosyalar ve terminal | Dosya gezgininde açılabilen klasörler (okuma / yazma / silme izni), web terminalini açma / kapatma |
| Hesabım | Şifre değiştirme, 2FA'yı yeniden kurma |
| Kullanıcılar | Kullanıcı ekleme ve silme |

Panelden yapılan ayarlar `/var/lib/kokpit/settings.json` dosyasında saklanır.

`/etc/kokpit/config.env` sadece sunucu düzeyindeki ayarlar içindir. Değiştirdikten sonra `sudo systemctl restart kokpit` çalıştır.

| Değişken | Varsayılan | Açıklama |
|---|---|---|
| `PANEL_ADDR` | `127.0.0.1:3100` | Dinlenen adres. **Dışarıya açma.** |
| `PANEL_DATA` | `/var/lib/kokpit` | Kullanıcılar, oturumlar, ayarlar, metrik geçmişi |
| `PANEL_PM2_BIN` | otomatik | pm2 yolu (nvm kurulumları otomatik bulunur) |
| `PM2_HOME` | — | PM2 ana klasörü, örn. `/root/.pm2` |
| `PANEL_REPO` | derlemeden gelir | Güncellemelerin alınacağı depo (fork'lar için) |

`TELEGRAM_*`, `ALERT_*`, `PANEL_WATCH_SERVICES`, `PANEL_SESSION_IP_BIND` ve `PANEL_UPDATE_CHECK` değişkenleri sadece ilk açılışta panele aktarılır.

## 8. Cloudflare API token (isteğe bağlı)

Token girersen saldırgan IP'ler Cloudflare'de (tüm alan adlarında) engellenebilir, Under Attack modu panelden veya Telegram'dan açılıp kapatılabilir, Cloudflare'in engellediği istekler görülebilir ve yeni site sihirbazı DNS kaydını kendisi ekler. Token olmadan da panelin geri kalanı çalışır.

1. Cloudflare panelinde **My Profile → API Tokens → Create Token → Custom token**
2. İzinler:
   - **Zone · Zone · Read**
   - **Zone · Firewall Services · Edit**
   - **Zone · Zone Settings · Edit**
   - **Zone · Analytics · Read**
   - **Zone · DNS · Edit** (isteğe bağlı; sadece yeni site sihirbazının DNS kaydı ekleyebilmesi için)
3. **Zone Resources** kısmında sadece kendi alan adını (veya alan adlarını) seç
4. İstersen **Client IP Address Filtering** ile token'ı sunucunun IP'sine kilitle
5. Panelde **Ayarlar → Cloudflare** sayfasına yapıştırıp **Doğrula ve kaydet**'e bas

Token kaydedilmeden önce Cloudflare'de doğrulanır ve tarayıcıya hiçbir zaman geri gönderilmez.

**Siteler Cloudflare'in arkasındaysa** (tünel veya turuncu bulut) Nginx ziyaretçinin değil Cloudflare'in ya da tünelin IP'sini (127.0.0.1) kaydeder; web saldırıları ve log kuralları yanlış IP görür. **Saldırılar → Web** sayfası bunu tespit eder ve tek tıkla `CF-Connecting-IP` ayarını ekler (başlığa sadece tünelden ve Cloudflare adreslerinden gelince güvenilir; `nginx -t` başarısız olursa geri alınır).

## 9. Yeni site sihirbazı

**Siteler → Yeni site** ile bir alan adını tek seferde yayına alırsın: alan adını ve site türünü seç (portta çalışan uygulama, statik dosyalar veya PHP), yapılacak her değişikliği önizleyip onayla.

- **Nginx:** siteye özel loglar, WebSocket desteği, `.env`/`.git` gibi gizli dosyalara erişim engeli; `nginx -t` ile doğrulanıp yeniden yüklenir
- **Cloudflare Tünel:** sadece yerel olarak yönetilen tünellerde (`/etc/cloudflared/config.yml`, [4. bölüm](#4-cloudflare-tunnel)). Kural eklenir, `cloudflared ingress validate` ile doğrulanır, tünel yeniden başlatılır; ayağa kalkmazsa eski dosyaya dönülür. Panel aynı tünelin arkasındaysa bu sırada bağlantı birkaç saniye kopabilir, sihirbaz sonucu bekler
- **DNS:** tünel kullanılıyorsa tünele yönlenen CNAME kaydı Cloudflare token'ı varsa API ile (token'da **Zone · DNS · Edit** izni olmalı), yoksa `cloudflared` sertifikası (`cert.pem`) varsa onunla eklenir; ikisi de yoksa eklemen gereken kayıt gösterilir. Tünel kullanılmıyorsa token varsa A (ve varsa AAAA) kaydı sunucunun IP'sine API ile eklenir; aynı isimde başka bir kayıt (örneğin tünelden kalan CNAME) varsa önizlemede gösterilir ve sadece "Mevcut kaydı değiştir" seçilirse değiştirilir
- **HTTPS (tünelsiz):** Let's Encrypt (certbot yüklü olmalı: `sudo apt install certbot python3-certbot-nginx`; 80 portu Let's Encrypt'e açık olmalı) veya Cloudflare Origin sertifikası (sertifika ve anahtarı yapıştırırsın, Cloudflare'de SSL modu Full (strict) olmalı)
- **PHP:** kurulu PHP-FPM sürümlerinden biri seçilir (`sudo apt install php-fpm`); WordPress için yükleme klasörlerinde PHP çalıştırma engellenir. Laravel'de site klasörü projenin `public` klasörü olmalı
- İsteğe bağlı uptime izleyicisi, ardından tek tıkla deploy projesi

**Nginx varsayılan sitesi:** sunucuya tanımlı olmayan bir alan adıyla gelen istekler (örneğin sertifikası olmayan yeni bir site HTTPS ile açılınca) Nginx'in bulduğu ilk siteye düşer. **Güvenlik** sayfası bunu tespit eder; **Düzelt** ile bu istekleri reddeden bir varsayılan site eklenir.

Bir adım başarısız olursa önceki adımlar geri alınır. Sihirbazla oluşturulan siteler aynı sayfadan kaldırılabilir; uygulamanın dosyalarına dokunulmaz.

**Sınırlar:**
- Sihirbaz paket kurmaz (PHP, certbot) ve veritabanı oluşturmaz; WordPress'in veritabanını ayrıca hazırlaman gerekir
- Tek alan adı kurulur (`www` gibi ek adlar elle eklenir); DNS otomasyonu sadece Cloudflare'de çalışır
- Sunucu NAT arkasındaysa (genel IP ağ arayüzünde yoksa) A kaydı ve Let's Encrypt otomatik yapılamaz
- Panel oluşturmanın ortasında kapanırsa site **yarım kalmış siteler** listesinde görünür ve oradan temizlenebilir
- Hangi projelerin hangi türle yayınlanacağı sihirbazdaki **"Hangi projeler destekleniyor?"** kutusunda listelenir

## 10. Veritabanları

**Veritabanları** sayfasından MySQL, MariaDB ve PostgreSQL veritabanlarını yönetirsin: tabloları gez, satırları düzenle, SQL çalıştır, döküm al veya içe aktar. MySQL'de prosedür veya tetikleyici tanımlarken istemcideki gibi `DELIMITER $$` satırını kullanabilirsin.

- **Bağlantı eklerken** sunucu, port, kullanıcı, şifre ve veritabanını gir; **Bağlantıyı test et** ile kaydetmeden önce dene. Şifre şifreli saklanır ve tarayıcıya geri gönderilmez.
- **Bu sunucudaki veritabanı:** sunucu adresi `127.0.0.1`. Kokpit için ayrı bir kullanıcı açmanı öneririz (sadece görüntüleyeceksen sadece `SELECT` yetkisiyle).
- **Hosting veritabanı:** çoğu hosting uzaktan bağlantıyı kapalı tutar. Hosting panelinde **Remote MySQL** (veya benzeri) bölümüne Kokpit sunucusunun IP adresini eklemen gerekir. Bağlanamazsan test sonucu nedenini ve ne yapacağını söyler.
- **Uzak sunucu:** internet üzerinden bağlanıyorsan TLS'i **zorunlu** veya **sertifika doğrulamalı** seç.
- **Sadece okuma:** bağlantıda açarsan Kokpit veriyi değiştiren her şeyi reddeder ve sorgular veritabanında salt okunur işlem içinde çalışır. En güvenlisi bunu, veritabanında sadece `SELECT` yetkisi olan bir kullanıcıyla birlikte kullanmak.
- **Tehlikeli sorgular** (DROP, TRUNCATE, ALTER, WHERE'siz UPDATE/DELETE) çalışmadan önce onay ister. Veriyi değiştiren her sorgu işlem kayıtlarına yazılır.
- **Döküm ve içe aktarma** için sunucuda istemci araçları gerekir: MySQL/MariaDB için `sudo apt install mariadb-client`, PostgreSQL için `sudo apt install postgresql-client`.

## 11. Kullanıcılar ve çalışma alanı

Kokpit'i ekibinle paylaşabilirsin. Sunucu sayfaları sadece **Yönetici** rolüne açıktır; diğer kullanıcılar sadece çalışma alanı uygulamalarını görür.

1. **Çalışma alanını kur:** Veritabanları'na çalışma alanı için bir MySQL/MariaDB/PostgreSQL bağlantısı ekle (ayrı bir veritabanı ve sadece o veritabanında yetkili bir kullanıcı önerilir). **Ayarlar → Çalışma alanı**'nda bu bağlantıyı seç, **Kur** ile tabloları oluştur ve çalışma alanını aç. Notlar, görevler ve mesajlar bu veritabanında, dosyalar sunucunun diskinde durur.
2. **Kullanıcı davet et:** **Ayarlar → Kullanıcılar → Davet et**. Kullanıcı adını ve rolü seç, oluşan bağlantıyı kişiye gönder. Bağlantı seçtiğin süre boyunca (varsayılan 10 dakika, en fazla 7 gün) geçerli ve tek kullanımlıktır; kişi şifresini ve 2FA'sını kendisi kurar.
3. **Roller:** hazır **Üye** rolü bütün çalışma alanı uygulamalarını kullanır ama Veritabanları'nı göremez. **Ayarlar → Roller**'den her uygulama için Yok / Görüntüle / Düzenle / Yönet izni veren özel roller oluşturabilirsin; Veritabanları için hangi bağlantıların görüneceğini de seçersin. Yönetici olmayan "yönet" yetkili kişiler sadece aynı sayfadaki **Veritabanı bağlantı adresleri** listesindeki adreslere yeni bağlantı açabilir (alan adı, IP veya 10.0.0.0/24 gibi aralık); liste boşsa yeni adresi sadece yöneticiler ekler. Çalışma alanı bağlantısı bir role verilemez.

- **Notlar:** kişiseldir; kimse, yönetici bile, başkasının özel notunu göremez. Notu paylaştığın kişiler görüntüleyebilir veya (izin verirsen) düzenleyebilir.
- **Görevler:** projeye eklediğin kişiler Sahip, Düzenleyen veya Görüntüleyen olur. Rolü "yönet" olan kullanıcılar ve yöneticiler bütün projeleri görür.
- **Dosyalarım, Galeri ve Medya:** dosyalar sunucunun diskinde, depolama klasörünün içinde (`/srv/kokpit-depo/calisma-alani/dosyalar`) rastgele adlarla durur; klasör yapısı ve paylaşımlar çalışma alanı veritabanındadır. Kota için **Ayarlar → Çalışma alanı** (varsayılan) ve **Ayarlar → Kullanıcılar** (kişiye özel) kullanılır.
- **Sohbet:** birebir ve grup sohbetleri gerçek zamanlıdır. Panel bir proxy veya Cloudflare Tünel arkasındaysa WebSocket bağlantılarına izin verilmeli (Cloudflare'de varsayılan olarak açıktır; Nginx kullanıyorsan `proxy_set_header Upgrade` ve `Connection` ayarları gerekir). Gruptan çıkarılan kişi eski mesajları da göremez.
- Video kapak resimleri ve süreler için sunucuda `ffmpeg` kurulu olmalı (`sudo apt install ffmpeg`); kurulu değilse videolar yine oynar, sadece kapak resmi olmaz.
- **Yedekleme:** çalışma alanı veritabanıyla birlikte depolama klasörünü (`/srv/kokpit-depo`) ve Kokpit'in veri klasöründeki `calisma-alani/ekler` klasörünü de yedekle. Biri olmadan diğeri işe yaramaz.
- Kokpit'i güncellediğinde çalışma alanı veritabanı açılışta kendiliğinden yeni sürüme geçer.
- Çalışma alanı kapalıyken sadece yöneticiler giriş yapabilir. Kapatmak veriyi silmez.
- Çalışma alanı veritabanına ulaşılamazsa sunucu paneli etkilenmez; sadece çalışma alanı uygulamaları "bağlantı yok" der.
- Bir kullanıcıyı askıya aldığında oturumları hemen kapanır. Son aktif yönetici askıya alınamaz, silinemez ve yetkisi düşürülemez.
- Şifreni veya 2FA'nı unutursan sunucuda `sudo kokpit kullanici-ekle` ile sıfırlayabilirsin (kullanıcıyı Yönetici yapar).

**Ana ekran:** girişten sonra uygulamalar, widget'lar ve altta dock görünür. Sağ üstteki profil menüsünden (veya ana ekranda boş bir yere sağ tıklayarak) **Duvar kağıdı** ve **Widget'ları düzenle**'yi açabilirsin; duvar kağıdı olarak kendi fotoğrafını da yükleyebilirsin (sadece sen görürsün). **Ctrl+K** veya dock'un üstündeki **Ara** ile uygulama ve sayfa ararsın. Bir uygulama ikonuna sağ tıklayıp (telefonda basılı tutup) dock'a ekler veya çıkarırsın. Bu tercihler hesabına kayıtlıdır, her cihazda aynı görünür ve diğer kullanıcıları etkilemez.

## 12. Telefon uygulaması ve bildirimler

Kokpit'i ayrı bir uygulama indirmeden telefonuna kurabilirsin. Panelin **https** ile açılıyor olması gerekir (Cloudflare Tunnel veya sertifikalı alan adı).

- **Android (Chrome):** **Ayarlar → Bu cihaz → Uygulamayı yükle** veya tarayıcı menüsünden **Ana ekrana ekle**.
- **iPhone / iPad (Safari):** Paylaş düğmesi → **Ana Ekrana Ekle**. Bildirimler sadece bu şekilde eklenmiş uygulamada çalışır (iOS 16.4 ve sonrası).
- **Bildirimler:** **Ayarlar → Bu cihaz → Bu cihazda bildirimleri aç**. Her cihaz için ayrı açılır; **Test bildirimi gönder** ile denersin. Sohbet mesajları (uygulama o an açık değilse), bahsetmeler, görev atamaları ve paylaşımlar gelir; yöneticiler sunucu uyarılarını da alır. Sessize aldığın sohbetlerden bildirim gelmez.
- **Paylaş menüsü:** telefondaki bir fotoğraf veya dosyayı paylaşırken **Kokpit**'i seç; Dosyalarım'a yükleyebilir veya bir sohbete gönderebilirsin.

Bildirimler dış bir servis hesabı gerektirmez: sunucu kendi anahtarını üretir (`/var/lib/kokpit/vapid.pem`) ve içeriği şifreleyip tarayıcının bildirim servisine gönderir. Sunucunun bu servislere (fcm.googleapis.com, push.services.mozilla.com, push.apple.com) https ile çıkabilmesi gerekir. Test bildirimi gelmiyorsa giden bağlantıları engelleyen bir firewall kuralı olup olmadığına bak.

## 13. Disk doluyor: Dosya Feneri

Diskin neyle dolduğunu görmek için uygulamalardan **Dosya Feneri**'ni aç (sadece yönetici).

1. **Diski tara**'ya bas. Birkaç saniye ile birkaç dakika sürer; dosyaların içeriği açılmaz.
2. **Klasörler** sekmesinde en büyük kutuya tıklayarak içine in; neyin yer kapladığını bulana kadar devam et. **En büyük dosyalar** tek tek büyük dosyaları, **Türler** neyin (log, video, node_modules, Docker…) ağır bastığını gösterir.
3. **Öneriler** sekmesinde güvenle temizlenebilecek şeyler boyutlarıyla listelenir: sistem günlüğü (son 200 MB kalır), apt önbelleği, eski döndürülmüş loglar, PM2 logları, kullanılmayan Docker imajları, çökme dökümleri. Düğmeye basıp onaylaman yeter.
4. Bir dosyayı silmek için o klasörün **Ayarlar → Dosyalar ve terminal**'de silme izni olan bir kök içinde olması gerekir. Diğer yerlerde Fener sadece yolu gösterir; gerekirse terminalden silersin.

**1.2.0 ve önceki sürümden güncellediysen:** port tarama tespitinin eski log kuralı `/var/log/syslog` ve `/var/log/kern.log` dosyalarını gigabaytlarca büyütmüş olabilir (içlerinde `KOKPIT-TARAMA` satırları). Güncellemeden sonra bu kural kendiliğinden kalkar. Birikmiş logları temizlemek için Fener'in Öneriler sekmesinden eski logları ve sistem günlüğünü temizle, aktif iki dosyayı da boşalt:
```bash
sudo truncate -s 0 /var/log/syslog /var/log/kern.log
```

Fener'in bulduğu toplam diskte görünen doluluktan çok azsa, büyük ihtimalle silinmiş ama hâlâ bir program tarafından açık tutulan bir dosya vardır (çoğunlukla log). `sudo lsof +L1` ile bulup ilgili servisi yeniden başlatınca alan geri gelir.

## 14. Sık karşılaşılan durumlar

**Panel açılmıyor**
```bash
sudo systemctl status kokpit
sudo journalctl -u kokpit -n 50
curl -I http://127.0.0.1:3100       # sunucunun içinden
```

**"Oturum yok" diyip sürekli girişe atıyor.** Mobil veride IP sık değişiyor olabilir. **Ayarlar → Genel** sayfasında "Oturumu IP adresine bağla" seçeneğini kapat.

**Güncelleme sonrası panel açılmadı.** Eski sürüm `/usr/local/bin/kokpit.eski` olarak saklanır:
```bash
sudo cp /usr/local/bin/kokpit.eski /usr/local/bin/kokpit && sudo systemctl restart kokpit
```

**Firewall sonrası bir şey bozuldu**
```bash
sudo ufw status numbered      # kuralları gör
sudo ufw allow 1234/udp       # eksik portu aç
sudo ufw disable              # acil durumda tamamen kapat
```

**Port taramaları sayfası boş.** Taramalar firewall'un engellediği bağlantılardan tespit edilir; UFW kapalıysa hiçbir tarama görünmez. **Firewall** sayfasından UFW'yi aç.

**Kaldırma**
```bash
sudo systemctl disable --now kokpit
sudo rm -f /usr/local/bin/kokpit* /etc/systemd/system/kokpit.service
sudo rm -rf /etc/kokpit /var/lib/kokpit
```

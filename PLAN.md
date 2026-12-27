# Yol Haritası

Kokpit'in nereden geldiği ve nereye gittiği. Yayımlanan sürümlerin ayrıntıları [CHANGELOG.md](CHANGELOG.md)'de.
Planlanan sürümlerin kapsamı onaylandıkça burada güncellenir. Her sürümün sonunda "Test listesi" maddeleri işaretlenir.

## Şu anki durum

Üzerinde çalışılan: **2.0, Kokpit Mobil** (ayrıntısı aşağıda, "2.0" başlığında).

| Aşama | Ne | Durum |
|---|---|---|
| A | Bluetooth ile internetsiz mesajlaşma | Kod hazır, telefon testi bekliyor |
| B | Yankı: şifreleme, kişiler, gruplar, sunucusuz kullanım | Kod hazır, telefon testi bekliyor |
| C | Sunucu bağlantısı: cihaz kaydı, eşitleme, köprü | Kod hazır, telefon testi bekliyor |
| D | Acil durum: iyiyim / yardım, enkaz modu, sarsıntı teyidi, AFAD | Kod hazır, telefon testi bekliyor |
| E | Çalışma alanı, yönetici ekranları, Ayarlar | Kod hazır, telefon testi bekliyor |
| F | Sinyal haritası, bina yoklaması, APK paylaşma | Kod hazır, telefon testi bekliyor |
| G | Yayın: Google Play, GitHub | Hazırlık bitti, yükleme sende |
| H | iPhone | Sonraya |

Telefon testi ayrıca bekleyenler: 1.2 (PWA) ve 1.3 (Dosya Feneri).

## Genel yön

Kokpit iki parçadan oluşacak:

1. **Sunucu paneli** (bugünkü Kokpit): durum, güvenlik, siteler, deploy, firewall, terminal. Sadece **Yönetici** rolü kullanır.
2. **Çalışma alanı** (isteğe bağlı, kapatılabilir): Notes, Tasks, Gallery, Media, Files, Chat ve Database uygulamaları. Rollerine göre ekipteki herkes kullanır.

Sıra: önce 0.5 ile sunucu tarafındaki eksikler kapanır, sonra çalışma alanı adım adım eklenir. 1.0, çalışma alanının tamamlandığı sürümdür.

## Genel kararlar

| Konu | Karar |
|---|---|
| Güvenlik modeli | Sunucu sayfaları ve API'leri sadece Yönetici rolüne açık; kontrol menüde değil API düzeyinde yapılır. Herkes için 2FA zorunlu. Her işlem kullanıcı adıyla işlem kayıtlarına yazılır |
| Kullanıcı içeriği | Markdown ve mesajlar temizlenerek (sanitize) gösterilir. Yüklenen dosyalar panelin içinde çalıştırılamaz: indirme olarak veya güvenli başlıklarla (`Content-Disposition`, `X-Content-Type-Options`, kısıtlı CSP) sunulur |
| Çalışma alanı verisi | Notlar, görevler, mesajlar, dosya ve medya kayıtları kullanıcının seçtiği **MySQL / MariaDB / PostgreSQL** veritabanında. Kokpit tablolarını kendisi oluşturur (`kokpit_` önekli) ve sürüm sürüm günceller (migration) |
| Dosyaların kendisi | Fotoğraf, video ve belgeler veritabanında değil sunucunun diskinde (`/srv/kokpit-depo/kullanicilar/<kullanıcı>` gibi); veritabanında sadece kayıtları |
| Giriş bilgileri | Kullanıcılar, roller, 2FA ve oturumlar Kokpit'in kendi veri klasöründe. Veritabanına ulaşılamasa da yönetici giriş yapıp sunucuyu yönetebilir |
| Bağımlılıklar | Sadece standart kütüphane kuralı veritabanı sürücüleri için esnetilir: `go-sql-driver/mysql` (MySQL, MariaDB), `jackc/pgx` (PostgreSQL). Başka paket eklenmez |
| Arayüz | Uygulama ekranı (ikon ızgarası) ve tam sayfa uygulamalar; telefonda rahat kullanım öncelikli. Pencereli masaüstü görünümü ileride ayrı bir seçenek olabilir |
| Çalışma alanı veritabanı | Tek bir veritabanı; bütün uygulamalar aynı veritabanını kullanır |
| Bildirimler | Çalışma alanı bildirimleri sadece panel içinde (Telegram ve e-posta yok) |
| Kaynak kullanımı | 2 GB RAM'li sunucularda da rahat çalışmalı: video dönüştürme yok, küçük resimler bir kez üretilip saklanır, bağlantı havuzları küçük tutulur |

## 0.5: Sunucu tarafını tamamlama (tamamlandı)

### 1. Tünelsiz yayın (yeni site sihirbazı)
- **DNS:** Cloudflare token'ı varsa A (ve varsa AAAA) kaydı API ile eklenir, proxy açık. Sunucunun IP'si ağ arayüzlerinden bulunur; NAT arkasındaysa elle ekleme talimatı gösterilir.
- **Çakışan kayıt:** aynı isimde başka türde bir kayıt (örneğin tünelden kalan CNAME) varsa önizlemede engelleyici uyarı çıkar. Kayıt ancak kullanıcı "mevcut kaydı değiştir" seçeneğini işaretlerse değiştirilir.
- **Port kontrolü:** 80 ve 443 firewall'da herkese açık değilse (örneğin sadece Cloudflare'e açıksa) Let's Encrypt doğrulamasının başarısız olacağı uyarılır.
- **HTTPS seçeneği:** yok / Let's Encrypt (certbot) / Cloudflare Origin sertifikası.
  - **certbot:** yüklü değilse kurulum komutu gösterilir; Kokpit kendisi `apt install` yapmaz. E-posta alanı isteğe bağlı. Kaydı Kokpit oluşturduysa önce proxy kapalı açılır, sertifika alınınca proxy açılır; böylece Cloudflare'in yönlendirmesi doğrulamayı bozmaz. certbot başarısız olursa site HTTP'de kalır ve hata çıktısı gösterilir.
  - **Origin sertifikası:** sertifika ve anahtar yapıştırılır, alan adını kapsayıp kapsamadığı doğrulanır, `/etc/ssl/kokpit/` altına yazılır (anahtar 0600). Nginx'e 443 bloğu ve 80'den 443'e yönlendirme eklenir. Cloudflare SSL modunun Full (strict) olması gerektiği belirtilir.
- Uptime izleyicisi sonuçtaki duruma göre http veya https ile eklenir. Site kaldırılınca DNS kaydı ve sertifika dosyaları da silinir.

### 2. Nginx varsayılan site ve güvenlik kontrolü
- **Güvenlik sayfasında yeni kontrol:** sunucuya tanımlı olmayan bir alan adıyla gelen istek başka bir siteyi gösteriyor mu? 80 ve 443 için ayrı ayrı kontrol edilir; testplatform'da 443'te CanOS'un görünmesi gibi.
- **Tek tıkla düzeltme:** 80'de `return 444`, 443'te `ssl_reject_handshake on` olan bir varsayılan site eklenir.
  - Başka bir `default_server` varsa önce kullanıcıya gösterilir; Ubuntu'nun `default` sitesi kullanıcı onaylarsa kaldırılır.
  - Değişiklik `nginx -t` ile doğrulanır, başarısız olursa geri alınır.
  - Eklemeden önce, şimdiye kadar tesadüfen varsayılan site olarak çalışan bir site varsa (`server_name`'i tutmuyorsa) uyarılır.
- Site sihirbazı, varsayılan site kurulu değilse önizlemede bunu da hatırlatır.

### 3. Deploy: GitHub'dan klonla
- Proje eklerken "Depo adresi" alanı. Klasör yoksa veya boşsa Kokpit `git clone` ile oluşturur. Klasör doluysa ve git deposu değilse işlem reddedilir.
- Gizli depolar için **erişim token'ı** (GitHub fine-grained token, sadece okuma) girilebilir. Token şifreli saklanır, tarayıcıya geri gönderilmez, adres içine yazılmaz; `git` komutuna geçici bir kimlik bilgisi aracıyla verilir. Sonraki `git fetch` işlemlerinde de kullanılır.
- Sadece `https://` adresleri kabul edilir; SSH anahtarı kararı değişmez.
- Klonlanan klasörün sahibi seçilen "çalıştıran kullanıcı" olur.

### 4. PHP-FPM sitesi
- Sihirbaza üçüncü tür: **PHP** (WordPress, klasik PHP, Laravel).
- Kurulu PHP-FPM sürümleri (`/run/php/php*-fpm.sock`) bulunur ve seçilir. Hiç yoksa kurulum komutu gösterilir; Kokpit kendisi kurmaz.
- **Nginx ayarı:** `index.php`, `try_files ... /index.php?$query_string`, `fastcgi_pass` ile seçilen soket, gizli dosya engeli, yükleme klasörlerinde PHP çalıştırma engeli (WordPress sertleştirmesi).
- **Laravel seçeneği:** site klasörünün `public` ile bitmesi gerektiği uyarılır.
- "Hangi projeler destekleniyor?" kutusu güncellenir: PHP siteleri ve tünelsiz HTTPS artık destekleniyor.

### 5. Bilinen eksikler
- **Cloudflare:** 50'den fazla alan adı olan hesaplar için sayfalama.
- **Port taramaları:** süresi dolan engel firewall'dan kaldırılamazsa kayıt silinmez, bir sonraki denemede tekrar denenir.
- **Site sihirbazı:** oluşturma başlarken "yarım" kaydı tutulur. Panel ortada kapanırsa açılışta "yarım kalmış siteler" olarak gösterilir ve tek tıkla temizlenebilir.
- **Web saldırıları:** gerçek IP kontrolü siteye özel loglara da bakar. `/.github/` gibi zararsız yollar "hassas dosya" sayılmaz.
- **Dinleyen portlar:** UFW kurallarının sırası dikkate alınır; bir ALLOW'dan önce gelen DENY görülür.

### Test listesi
- [x] Tünelsiz statik site: A kaydı, certbot ile HTTPS, proxy açık, uptime yeşil
- [x] Tünelsiz site: Origin sertifikası ile HTTPS
- [x] Çakışan CNAME uyarısı ve "değiştir" seçeneği
- [x] Güvenlik sayfasında varsayılan site uyarısı ve tek tıkla düzeltme; diğer siteler çalışmaya devam ediyor
- [x] Deploy: açık ve gizli depoyu klonlama, sonra deploy
- [x] PHP sitesi (basit `index.php`) ve WordPress kurulumu açılıyor
- [x] Yarım kalmış site temizleme

## 0.6: Database uygulaması (tamamlandı)

Çalışma alanının ilk uygulaması. Kullanıcı sistemi gelmeden, sadece yönetici için çalışır.

- **Bağlantılar:** MySQL, MariaDB ve PostgreSQL. Bu sunucu, başka bir sunucu veya hosting fark etmez.
  - Ad, sunucu, port, kullanıcı, şifre, veritabanı, TLS (kapalı / tercih edilir / zorunlu, sertifika doğrulamalı) girilir.
  - Kaydetmeden önce **bağlantı testi** yapılır: sürüm, gecikme ve yetkiler gösterilir.
  - Şifreler Kokpit'in veri klasöründe şifreli saklanır, tarayıcıya hiç gönderilmez.
  - Hosting veritabanları için uyarı: uzaktan bağlantıya izin verilmesi ve Kokpit sunucusunun IP'sinin hosting panelindeki "Remote MySQL" listesine eklenmesi gerekir.
- **Gezgin:** veritabanları, tablolar, görünümler; tablo yapısı (sütunlar, indeksler, yabancı anahtarlar), satır sayısı ve boyut.
- **Veri:** sayfalı satır görüntüleme, sıralama ve filtreleme; birincil anahtarı olan tablolarda satır ekleme, düzenleme ve silme.
- **SQL editörü:** sözdizimi renklendirme, çoklu sonuç, sorgu geçmişi, kayıtlı sorgular.
- **Dışa ve içe aktarma:** sonuçları CSV veya JSON olarak indirme; tablo veya veritabanını SQL dökümü olarak indirme; `.sql` dosyası içe aktarma (boyut sınırlı).
- **Güvenlik önlemleri:**
  - Bağlantı bazında **sadece okuma** modu (veritabanı düzeyinde salt okunur işlem olarak uygulanır).
  - Sorgu zaman aşımı, sonuç satır sınırı ve küçük bağlantı havuzu.
  - `DROP`, `TRUNCATE`, `ALTER` ve `WHERE`'siz `UPDATE`/`DELETE` için ayrıca onay.
  - Çalışan her değiştirici sorgu işlem kayıtlarına yazılır.
### Test listesi
- [x] Bu sunucudaki MySQL/MariaDB'ye bağlanma ve bağlantı testi
- [x] Uzak bir PostgreSQL'e (TLS ile) bağlanma
- [x] Bir hosting veritabanına bağlanma (Remote MySQL izni)
- [x] Tabloda satır ekleme, düzenleme ve silme
- [x] Sadece okuma modunda değiştirme denemesinin reddedilmesi
- [x] SQL editöründe tehlikeli sorgu onayı
- [x] SQL dökümü alıp başka bir veritabanına içe aktarma
- [x] Telefonda bütün ekranlar

## 0.7: Kullanıcılar, roller ve çalışma alanı temeli (tamamlandı)

- **Roller:**
  - Hazır roller: **Yönetici** (sunucu paneli ve her şey) ve **Üye** (sadece çalışma alanı). Ayrı bir Misafir rolü yok; gerekirse özel rolle yapılır.
  - İstenirse özel roller tanımlanabilir: her uygulama için "yok / görüntüle / düzenle / yönet" izni; Database'de hangi bağlantıların görüleceği.
  - Sunucu sayfaları sadece Yönetici'ye açıktır, bu değiştirilemez.
- **Kullanıcılar:**
  - Yönetici kullanıcı ekler ve tek kullanımlık **davet bağlantısı** oluşturur.
  - Kullanıcı ilk girişte şifresini ve 2FA'sını kurar.
  - Kullanıcı askıya alınabilir veya silinebilir. Oturumlar listelenir ve sonlandırılabilir.
- **Kişiler:** sadece çalışma alanındaki kullanıcıların rehberi (dışarıdan kişi eklenmez): ad, profil fotoğrafı, unvan, iletişim bilgileri, çevrimiçi durumu.
- **Çalışma alanı veritabanı kurulumu:**
  - Ayarlar'dan 0.6'daki bağlantılardan biri **çalışma alanı veritabanı** olarak seçilir.
  - Kokpit yetkileri kontrol eder (tablo oluşturma), `kokpit_` önekli tabloları kurar ve migration sürümünü tutar.
  - Veritabanına ulaşılamazsa çalışma alanı uygulamaları "bağlantı yok" ekranı gösterir; sunucu paneli etkilenmez.
- **Uygulama ekranı:** girişten sonra rolüne göre uygulamaların ikonları. Yönetici için "Sunucu" da bir uygulama olarak görünür ve bugünkü panel oraya taşınır. Yan menüden uygulamalar arasında hızlı geçiş yapılır.
- **Settings:** kullanıcı ayarları (profil, şifre, 2FA, tema, bildirim tercihleri) ve yönetici için sistem ayarları (bugünkü Ayarlar).
- **Çalışma alanını kapatma:** kapalıyken Kokpit bugünkü gibi sadece sunucu paneli olarak çalışır.
### Test listesi
- [x] Ayarlar → Çalışma alanı: bir veritabanı bağlantısı seçip kurma ve açma
- [x] Davet bağlantısıyla yeni kullanıcı (telefondan şifre ve 2FA kurulumu)
- [x] Üye ile giriş: sadece izinli uygulamalar görünüyor, sunucu sayfaları "yönetici yetkisi gerekir" diyor
- [x] Özel rol: Veritabanları'nda sadece seçilen bağlantı görünüyor, görüntüleme yetkisiyle değiştirme reddediliyor
- [x] Profil fotoğrafı, şifre ve 2FA değiştirme, oturum kapatma
- [x] Kullanıcıyı askıya alma: oturumu hemen kapanıyor
- [x] Çalışma alanı veritabanı kapalıyken yöneticinin giriş yapıp sunucuyu yönetebilmesi

## 0.8: Notes ve Tasks (tamamlandı)

- **Notes:**
  - Markdown editörü (yazarken önizleme), klasörler ve etiketler, sabitleme, arama.
  - Notu belirli kullanıcılarla görüntüleme veya düzenleme izniyle paylaşma.
  - Otomatik kaydetme; aynı not iki yerde düzenlenirse üzerine yazmak yerine uyarı.
  - Resim ekleme: dosya diske, kaydı veritabanına.
- **Tasks:**
  - Projeler; her projede liste ve **Kanban** görünümü.
  - Görev özellikleri: başlık, açıklama (Markdown), atanan kişiler, bitiş tarihi, öncelik, etiketler, alt görevler (yapılacaklar listesi), yorumlar, dosya ekleri.
  - Proje üyeleri ve izinleri.
  - "Bana atananlar" ve "bu hafta bitenler" görünümleri.
  - Bildirimler (panel içinde): atandığında, yorum yapıldığında, süresi yaklaştığında.
### Test listesi
- [x] Kokpit güncellenince çalışma alanı veritabanının kendiliğinden yeni sürüme geçmesi
- [x] Not yazma, otomatik kaydetme, klasör ve etiket
- [x] Nota telefondan resim ekleme
- [x] İki kullanıcıyla not paylaşma (görüntüleme ve düzenleme izni); özel notun diğer kullanıcıda görünmemesi
- [x] Proje oluşturma, üye ekleme, görev atama ve bildirimin gelmesi
- [x] Kanban'da sürükle bırak (telefonda basılı tutarak)
- [x] Göreve yorum ve dosya ekleme
- [x] Not ve yoruma zararlı kod yazılınca çalışmaması

## 0.9: Files, Code, Gallery ve Media (tamamlandı)

- **Code:** ayrı bir uygulama değil; mevcut dosya editörü geliştirilir (sekmeler, klasör ağacı, dosyada arama, daha fazla dil için renklendirme).
- **Files (kişisel):** her kullanıcının kendi depolama alanı, kota ile. Klasörler, yükleme (büyük dosyalarda parça parça), indirme, taşıma, çöp kutusu, kullanıcılar arası paylaşım. Yöneticinin sunucu dosya gezgini ayrı kalır.
- **Gallery:** Files'taki fotoğrafların zaman çizelgesi ve albüm görünümü. Küçük resimler bir kez üretilip saklanır; EXIF tarihi ve konumu (konum varsayılan olarak gizli). Albüm paylaşma.
- **Media:** video ve ses kütüphanesi, tarayıcının desteklediği biçimlerde oynatma (dönüştürme yok), kaldığın yerden devam, çalma listeleri. ffmpeg varsa video kapak resmi.
- Dosyalar diskte; veritabanında kayıtları, küçük resim yolları ve paylaşım bilgileri tutulur.
### Test listesi
- [x] Telefondan fotoğraf yükleme; küçük resimlerin ve Galeri'de çekim tarihinin görünmesi
- [x] Büyük bir video yükleme (bağlantı kopunca devam), oynatma ve ileri sarma
- [x] Kaldığın yerden devam ve çalma listesi; telefonda kilit ekranından müzik kontrolü
- [x] Klasör paylaşma (görüntüleme ve düzenleme); özel dosyaların diğer kullanıcıda görünmemesi
- [x] Albüm paylaşma: sadece izinli kişide görünmesi, paylaşım kaldırılınca erişimin bitmesi
- [x] Kota dolunca yükleme reddi
- [x] Çöp kutusu: geri yükleme ve kalıcı silme
- [x] Kod: dosya açma, düzenleme, kaydetme; Sunucu dosyalarındaki yeni editör

## 1.0: Chat (tamamlandı)

Ayrıca 1.0 öncesinde çalışma alanının bütün güvenliği, kodu yazmamış bağımsız bir incelemeyle gözden geçirildi; bulunan açıklar düzeltildi (CHANGELOG → Güvenlik). Kullanıcılar artık çalışma alanında değişmez kimliklerle tutuluyor.

- Birebir sohbetler ve gruplar (grup yöneticisi, üye ekleme ve çıkarma).
- WebSocket ile gerçek zamanlı mesajlaşma; mesajlar veritabanında saklanır.
- Okundu bilgisi, yazıyor göstergesi, çevrimiçi durumu.
- Dosya ve resim gönderme (Files altyapısıyla), mesaj düzenleme ve silme, arama.
- Bildirimler panel içinde.
- Mesajlar temizlenerek gösterilir, bağlantı önizlemesi sunucudan çekilmez (gizlilik ve SSRF riski).
### Test listesi
- [x] İki telefonda gerçek zamanlı mesajlaşma, yazıyor göstergesi ve okundu bilgisi
- [x] Grup kurma, üye ekleme, yönetici yapma; üye çıkarınca eski mesajlara erişiminin kesilmesi
- [x] Bağlantı kopup gelince (ör. telefonda uçak modu) kaçan mesajların gelmesi
- [x] Resim ve dosya gönderme
- [x] @bahsetme bildirimi, sessize alma, mesajlarda arama
- [x] Mesaja zararlı kod yazılınca çalışmaması

## 1.1: Masaüstü arayüzü (umbrelOS benzeri) (tamamlandı)

Kokpit'in klasik "kenar çubuğu + sayfa" düzeni yerine kişisel bir ana ekran. Hedef his: bir yönetim paneli değil, kendi sunucunda çalışan bir işletim sistemi.

- **Duvar kağıdı:** tam ekran manzara (kodla üretilmiş, telif sorunu yok) veya kendi fotoğrafın. Düğmeler ve odak halkası duvar kağıdının rengini alır.
- **Buzlu cam yüzeyler:** widget'lar, dock ve menüler duvar kağıdının üstünde yarı saydam, bulanık cam.
- **Ana ekran (umbrelOS düzeni):** ortada logo ve selamlama, küçük cam widget'lar (altında etiket), sayfalı uygulama ızgarası, dock'un üstünde arama (Ctrl+K).
- **Widget'lar:** yönetici için sunucu durumu (CPU, RAM, disk) ve uyarılar (çöken site, biten SSL, servis sorunları); herkes için görevlerim, okunmamış sohbetler, son dosyalar ve depolama. Gösterme, gizleme ve sıralama "Widget'ları düzenle" ile.
- **Dock:** altta ortada; sabitlenmiş uygulamalar, açık olanın altında nokta, sohbet rozeti. Ana ekranda bir ikona sağ tıklayıp (telefonda basılı tutup) Dock'a eklenir veya çıkarılır.
- **Uygulama penceresi:** uygulamalar ana ekranın üstünde büyük bir cam pencerede açılır, arkada bulanık ana ekran görünür. Telefonda tam ekran, üstte geri düğmesi.
- **Uygulamanın kendi menüsü:** eski uzun kenar çubuğu kalktı. Sunucu uygulamasının sayfaları (Genel bakış, Siteler, Firewall…) sadece Sunucu penceresinin içinde görünür.
- **Sağ tık menüsü:** ana ekranda boş yere sağ tıklayınca duvar kağıdını değiştir ve widget'ları düzenle.
- **Kişisel:** duvar kağıdı, dock ve widget düzeni hesaba bağlıdır (sunucuda saklanır), her cihazda aynı görünür.
- Tek animasyon: pencere açılırken büyüyerek gelir; "hareketi azalt" açıksa animasyon yok.

### Test listesi
- [x] Bilgisayarda ve telefonda ana ekran, widget'lar ve dock
- [x] Duvar kağıdı değiştirme ve kendi fotoğrafını yükleme; vurgu renginin değişmesi; başka cihazda aynı görünmesi
- [x] Ctrl+K araması
- [x] Widget gizleme, gösterme ve sıralama
- [x] Dock'a uygulama ekleme ve çıkarma (sağ tık ve telefonda basılı tutma)
- [x] Sunucu uygulamasının iç menüsü (bilgisayar ve telefon)
- [x] Üye rolündeki kullanıcıda sunucu widget'larının ve uygulamasının görünmemesi
- [x] Açık ve koyu temada okunabilirlik

## 1.2: Telefon uygulaması (PWA) (kod tamamlandı, test bekliyor)

Ayrı bir mağaza uygulaması yerine Kokpit telefona "Ana ekrana ekle" ile kurulur. Kod tabanı aynı kalır, güncellemeler sunucuyla birlikte gelir.

- [x] Kurulabilir uygulama: manifest, ikonlar (Android için maskelenebilir, iPhone ikonu), tam ekran, kısayollar (Sohbet, Dosyalarım, Görevler). Ayarlar > Bu cihaz ve profil menüsünde "Uygulamayı yükle"; iPhone için adım adım tarif.
- [x] Telefon bildirimleri: Web Push, dış kütüphane yok (internal/webpush). VAPID anahtarı her sunucuda üretilir (`vapid.pem`), içerik uçtan uca şifrelenir (RFC 8291, RFC test vektörüyle doğrulandı). Sadece bilinen push servislerine istek atılır (SSRF yok).
- [x] Ne zaman bildirim gelir: sohbet mesajı (uygulama o an açık değilse; sessize alınmış sohbetler hariç), bahsetme, görev ataması ve paylaşımlar (panel içi bildirimlerin hepsi), yöneticiye sunucu uyarıları.
- [x] Uygulama ikonunda okunmamış sohbet sayısı; sohbet açılınca o sohbetin bildirimleri kalkar; bildirime dokununca ilgili sayfa açılır.
- [x] Bağlantı yokken arayüz kabuğu açılır (API önbelleğe alınmaz).
- [x] Telefonun paylaş menüsünde "Kokpit": dosya, fotoğraf ve bağlantıları Dosyalarım'a yükle veya bir sohbete gönder.
- Gereksinim: panel https ile açılmalı (tünel veya sertifika); sunucu tarayıcıların push servislerine (fcm.googleapis.com, push.services.mozilla.com, push.apple.com) https ile erişebilmeli.
- iOS notu: bildirimler sadece Safari'den ana ekrana eklenmiş uygulamada çalışır (iOS 16.4+).

### Test listesi
- [ ] Android ve iPhone'da ana ekrana ekleme
- [ ] Uygulama kapalıyken sohbet ve görev bildirimi
- [ ] İkon rozeti
- [ ] Paylaş menüsünden dosya gönderme

## 1.1.1: Bilinen eksiklerin kapatılması (tamamlandı)

PWA'dan önce bütün bilinen eksikler kapatıldı:

- [x] **Token şifreleme:** Cloudflare ve Telegram token'ları ayar dosyasında şifreli (deploy token'larıyla aynı anahtar). Eski düz metin değerler ilk açılışta kendiliğinden şifrelenir.
- [x] **Silinen kullanıcılar:** paylaşımları, proje ve grup sohbeti üyelikleri, görev atamaları, bildirimleri ve izleme ilerlemesi silme anında temizlenir. Çalışma alanı kapalıyken silinenler ve eski sürümlerden kalanlar başlangıçta bir kez taranıp temizlenir. Birebir sohbetler karşı taraf için kalır.
- [x] **Veritabanları, sadece okuma modu:** yan etkili fonksiyonlar (pg_terminate_backend, pg_read_file, set_config, SLEEP, GET_LOCK, LOAD_FILE…) tırnaklı yazımlar dahil engellenir.
- [x] **Veritabanları, prosedürler:** birden fazla sonuç döndüren prosedürlerin bütün sonuçları gösterilir. SQL editörü MySQL'deki `DELIMITER $$` satırını tanır, prosedür ve tetikleyici tanımlanabilir.
- [x] **Roller ve iç ağ:** yönetici olmayanlar sadece izinli adreslere (Ayarlar > Roller > Veritabanı bağlantı adresleri) bağlantı açabilir. Çalışma alanı bağlantısı bir role verilemez ve yönetici dışındakilere hiç görünmez.
- [x] **Profil fotoğrafları:** önbellek her açılışta doğrulanır (ETag); yeni fotoğraf herkese hemen görünür.
- [x] **Dosyalarım:** sayfa yenilense veya sekme kapansa da yarım kalan yükleme panelde görünür; aynı dosya seçilince kaldığı yerden devam eder (24 saat).
- [x] **Kod:** kaydedilmemiş değişiklik varken tarayıcının geri tuşu da uyarır.
- [x] **Dinleyen portlar:** firewall kurallarındaki iç içe adres aralıkları aralık olarak karşılaştırılır.
- [x] **Site sihirbazı:** DNS kaydı ve uptime izleyicisi oluşturulmadan önce günlüğe yazılır; panel ortada çökse bile kaldırırken bulunup silinir.
- [x] **Deploy:** token ile girişte kullanıcı adı proje ayarından verilebilir (Bitbucket gibi sağlayıcılar).
- [x] **Testler:** her test paketi kendi veritabanını kullanır; `go test ./...` paralel çalışır.

## 1.3: Dosya Feneri

Sunucuda ne, nerede, ne kadar yer kaplıyor? Sadece yöneticiye açık bir sunucu uygulaması (çalışma alanından bağımsız).

- **Tarama:** seçilen diskin kökünden başlayarak paralel tarama; diğer disklere ve sanal dosya sistemlerine (/proc, /sys, /run…) geçmez, sabit bağlantılar bir kez sayılır, gerçek disk kullanımı (blok) ölçülür. İlerleme canlı görünür, iptal edilebilir. Sonuç bellekte tutulur.
- **Klasörler:** kutu haritası ve boyuta göre sıralı liste; tıklayarak içine inilir, üst klasörlere iz bağlantısıyla dönülür. Her klasörde en büyük dosyalar da listelenir.
- **En büyük dosyalar:** bütün diskteki en büyük 200 dosya.
- **Türler:** video, görsel, arşiv, log, veritabanı, kod/bağımlılık (node_modules), Docker gibi gruplara göre dağılım.
- **Öneriler ve temizlik:** sistem günlüğü (journal), apt önbelleği, döndürülmüş eski loglar, PM2 logları, Docker'ın kullanılmayan imajları ve derleme önbelleği, çökme dökümleri. Her biri boyutuyla gösterilir, tek tıkla güvenli komutla temizlenir.
- **Silme:** sadece Ayarlar > Dosyalar ve terminal'de silme izni verilen klasörlerin içinde (dosya gezginiyle aynı kural). Diğer yerler için "Sunucu dosyalarında aç" veya terminal yönlendirmesi.
- Dosya adları ve boyutları gösterilir, içerikleri açılmaz.

### Test listesi
- [x] Kök diskin taranması; Fener'deki toplamın `df` ile yakın çıkması
- [ ] Klasörlere inip çıkma, kutu haritası (bilgisayar ve telefon)
- [ ] En büyük dosyalar ve türler
- [x] Temizlik önerileri (journal, apt, eski loglar) ve kazanılan alan
- [ ] İzinli klasörde silme; izinsiz yerde silme düğmesinin çıkmaması

## İleride: Masaüstünde pencere modu (isteğe bağlı)

İki uygulamayı yan yana açmak (örneğin Sohbet ve Görevler); telefon tam ekran kalır.

## 2.0: Kokpit Mobil (Flutter + Kotlin) ve internetsiz haberleşme

Kokpit'in telefon uygulaması. İnternet varken sunucuyla, yokken yakındaki telefonlarla (Bluetooth) çalışır. Aynı depoda, `mobile/` klasöründe. Önce Android; mesaj biçimi ve şifreleme iPhone ile ortak olacak şekilde baştan ayrı tutulur (Bluetooth katmanı Android'de Kotlin, iPhone'da Swift). İnternetsiz bölümün çalışma adı: **Yankı**.

### İki kullanım
- **Sunuculu:** kullanıcı kendi Kokpit sunucusunu ekler. Çalışma alanı, sohbet ve rolüne göre ayarlar. İnternetsiz yazılanlar bağlantı gelince sunucuyla eşitlenir.
- **Sunucusuz:** hesap yok. Sadece internetsiz sohbet ve acil durum. Bu telefonlar da başkalarının mesajlarını şifreli olarak taşır.

### Ekranlar
- Herkes: Yankı (internetsiz sohbet), Acil durum.
- Sunuculu: çalışma alanı uygulamaları (role göre).
- Yönetici: Sistem, Uptime, Dosya Feneri.
- Ayarlar: role göre hepsi; **Cloudflare** ile **Dosyalar ve terminal** hariç.

### Giriş ve 2FA
- 2FA zorunluluğu sunucu hesabı için kalır, ama cihaz başına **bir kez**: ilk eklemede şifre + 2FA. Cihaz kendi anahtarını üretir (Android Keystore), sunucu onu "kayıtlı cihaz" olarak tanır.
- Kayıtlı cihaz Ayarlar'dan tek tek iptal edilebilir. Web oturumu kuralları (2 saat / 12 saat) değişmez; uygulama ayrı, uzun ömürlü ve iptal edilebilir bir cihaz oturumu kullanır.
- Yönetici ekranları telefonun parmak izi / ekran kilidiyle ayrıca açılır.
- Acil durum ve internetsiz sohbet sunucu girişi **istemez**; oturum düşmüş olsa da çalışır. Yeni kuran biri hesap açmadan kullanabilir.

### Mesajların yolu
- Her mesajın benzersiz kimliği, gönderenin imzası ve gönderilme zamanı vardır. Aynı mesaj iki kez yayılmaz, sunucuya iki kez kaydedilmez.
- Sabit sekme sınırı yok; döngü kimlikle, birikme süre ve kota ile önlenir. Taşınan (başkasına ait) mesajlar 72 saat sonra silinir. Kullanıcının **kendi** sohbetleri telefonda kalır.
- **Köprü:** interneti olan telefon, internetsiz telefonun mesajını sunucuya iletir; cevabı da geri taşır. Köprü telefon içeriği okuyamaz ve değiştiremez.
- Sunucu imzayı ve sohbet üyeliğini kontrol eder. Üyelikten çıkarılmış veya iptal edilmiş cihazın mesajı kabul edilmez.
- Öncelik: yardım çağrısı, "iyiyim", sohbet. Fotoğraf ve dosya Bluetooth'tan gitmez, internet gelince yüklenir.

### Acil durum
- Tetikleme: elle, yakındaki birkaç telefonun aynı anda sarsılması veya (internet varken) AFAD verisi. Erken uyarı sözü verilmez.
- "İyiyim / Yardım lazım" ekranı; son konum, pil ve hareket bilgisi sadece izin verilen kişilere.
- Enkaz modu: düşük pilde sürekli sinyal, düdük sesi, ritmik vuruşla yardım çağrısı.
- Geçen telefonların sinyal kayıtlarından "burada biri var" haritası.
- Gönüllü bina yoklaması.
- Uygulama 112'nin yerine geçmez; bu ekranda açıkça yazar.

### Uygulamayı internetsiz paylaşma (Android)
- Uygulama kendi APK'sini paylaşır: sistemin yakındaki cihazlara paylaşımı veya telefonun açtığı Wi-Fi ağı + karekod.
- Google Play normalde uygulamayı parçalı kurar ve parça başka telefona kurulamaz; bu yüzden parçalama kapatıldı.

### Sunucuda gerekenler
- Kayıtlı cihazlar: ekleme, listeleme, iptal.
- Sohbet mesajına istemci kimliği (tekil), telefondaki gönderilme zamanı ve "Yankı ile geldi" bilgisi; toplu eşitleme uç noktası (normal gönderme hız sınırından ayrı kotayla).
- Köprüden gelen imzalı mesajlar ve köprüye verilecek bekleyen cevaplar.
- Android bildirimleri.

### Aşamalar
- [ ] **A. Bluetooth denemesi:** iki Android telefon uçak modunda mesajlaşır; ekran kapalıyken de alır. Çalışmazsa tasarım değişir, bu yüzden ilk iş bu. (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **B. Yankı:** üç telefonla aktarma, taşıma, şifreleme, kalıcı sohbet, sunucusuz kullanım. (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **C. Sunucu bağlantısı:** cihaz kaydı, sohbet, eşitleme, köprü. (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **D. Acil durum:** iyiyim / yardım, enkaz modu, sarsıntı teyidi, AFAD. (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **E. Çalışma alanı, yönetici ekranları ve Ayarlar.** (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **F. Sinyal haritası, bina yoklaması, APK paylaşma.** (Kod yazıldı, telefon testi bekliyor; aşağıda.)
- [ ] **G. Yayın:** Google Play iç test, kapalı test, herkese açma; GitHub'da APK. (Hazırlık bitti: imza, metinler, görseller, form cevapları. Adımlar `mobile/YAYIN.md`'de.)
  - [ ] Yükleme anahtarı oluşturuldu ve yedeklendi
  - [ ] destek@ocbstd.com posta alıyor
  - [ ] İç testte aile telefonlarına Play'den kuruldu (en fazla 100 kişi, e-posta listesiyle)
  - [ ] A-F test listeleri iç test sürümüyle yapıldı
  - [ ] Mağaza sayfası, formlar, ön plan hizmeti videoları
  - [ ] Kapalı test: yeni kişisel hesap olduğu için en az 12 kişi, 14 gün kesintisiz
  - [ ] Herkese açık; Play'in imzaladığı APK GitHub'da
- [ ] **H. iPhone:** Bluetooth katmanı Swift ile yazılacak, TestFlight. Mac ve ücretli Apple geliştirici hesabı gerekir; ailede iPhone olmadığı için sonraya.

### A aşaması: kararlar
- **Hedef:** Android 7.0 (API 24) ve üstü bütün telefonlar. Marka ayrımı yok; arka planda uygulama kapatan telefonlar için pil izni ekranı var.
- **Ağın çekirdeği Kotlin'de**, Flutter'da değil: uygulama kapalıyken de çalışması gerekiyor. Flutter sadece ekranları çizer. iPhone'da aynı kurallar Swift ile yazılır; ortak tanım [mobile/PROTOKOL.md](mobile/PROTOKOL.md).
- **Bağlantı:** her telefon hem yayın yapar hem tarar. Karşılaşan iki telefon birbirine hangi mesajlara sahip olduğunu söyler, eksikler gönderilir. Bu yüzden kesintisiz zincir gerekmez, mesaj cepte taşınır.
- **Arka plan:** kalıcı bildirimli ön plan servisi, 10 dakikada bir uyandırma, telefon yeniden başlayınca kendiliğinden açılma.
- Dış paket yok (Flutter tarafında da).

### A aşaması: test listesi
- [ ] İki telefon uçak modunda, Bluetooth açık: mesaj iki yönde gidiyor
- [ ] Alıcının ekranı 10 dakika kapalıyken mesaj ve bildirim geliyor
- [ ] Uygulama son uygulamalardan kapatılınca hâlâ alıyor
- [ ] Uzaklaşıp geri dönünce yazılanlar kendiliğinden geliyor
- [ ] Üç telefon: birbirini görmeyen ikisi arasında ortadaki taşıyor
- [ ] Bir gece açık kalınca pil tüketimi

### B aşaması: kararlar
- **Açık oda:** yakındaki herkes okur, imzalıdır ama şifreli değildir. Afette tanımadığın birine seslenebilmek için var. **Varsayılan kapalı**, kullanıcı isterse açar; kapalıyken de yabancıların yardım çağrıları duyulur ve mesajlar taşınır.
- **Yankı listesi iki başlık:** Kokpit sohbetleri (sunucuyla eşitlenir, web'de görünür) ve sadece telefonlarda olanlar (sunucuya hiç gitmez).
- **Özel sohbet ve grup:** uçtan uca şifreli. Taşıyan telefon ne içeriği ne de kimden kime olduğunu görür. Taşıyıcının gördüğü: zaman, boyut, tür (açık, özel, grup) ve öncelik.
- **Şifreleme telefonun kendi altyapısıyla** (P-256, AES-256-GCM); Android 7'den itibaren, iPhone'da ve sunucudaki Go'da ayrıca paket gerektirmeden var. Kotlin kodu, Python'la yazılmış bağımsız bir sürümle karşılıklı doğrulandı ([mobile/vektorler.json](mobile/vektorler.json)).
- **Kişi ekleme:** karekodla, kodla veya açık odadaki mesajdan. Tanınmayan biri yazarsa "istek" olur; kabul edilene kadar ona mesajının ulaştığı bile söylenmez. Yan yana karşılaştırılan 30 haneli güvenlik kodu, araya girilmediğini doğrular.
- **Bluetooth kapalıyken de yazılır:** mesaj "yolda" kalır, ilk karşılaşmada gider. Özel sohbette "ulaştı" bilgisi gelir.
- Telefon başkaları için en çok 5000 mesaj taşır; dolunca en eski sohbetler bırakılır, yardım çağrıları en son.

Bilinen sınırlar:
- Bir telefonun anahtarı ele geçirilirse, o telefona daha önce gönderilip kaydedilmiş özel mesajlar çözülebilir (ileri gizlilik yok). Bağlantısız çalışmanın bedeli; ileride yenilenen anahtarlarla azaltılabilir.
- Gruptan üye çıkarma yok; gerekirse yeni grup kurulur. Yeni eklenen üye, telefonunun taşıdığı son üç günün grup mesajlarını okuyabilir.
- Uygulama silinirse anahtar da gider; kişi yeniden eklenir. Sunuculu kullanımda C'de çözülecek.
- Karekodla kişi ekleme yok; kamera gerektirdiği için E'ye bırakıldı.

### B aşaması: test listesi
- [ ] Açık odadan kişi ekleme, isteği kabul etme, özel mesaj ve "ulaştı" bilgisi
- [ ] Üçüncü telefon aradayken özel mesaj geçiyor, üçüncüde görünmüyor
- [ ] Grup kurma, üye ekleme, grup mesajı
- [ ] Bluetooth kapalıyken yazılan mesaj sonra gidiyor
- [ ] Engellenen kişinin mesajları görünmüyor
- [ ] Uygulama kapatılıp açılınca ve telefon yeniden başlayınca sohbetler duruyor

### C aşaması: kararlar
- **Tek anahtarlı sohbet:** her Kokpit sohbetinin sunucuda üretilen bir Yankı anahtarı vardır, üyelerin telefonlarına verilir. Aynı mesaj internetten de Bluetooth'tan da gelse kimliği aynıdır, bir kez görünür.
- **Köprü:** hesabı olan her telefon, taşıdığı grup paketlerini sunucuya bırakır; kendi sohbeti olmasına gerek yok. Sunucu getirene değil imzaya bakar. Sunucu da internetsiz kalmış üyelere gidecek mesajları şifreli paket olarak köprülere verir.
- **Üye ayrılınca** sohbetin anahtarı değişir. Eski anahtarla yazılmış mesaj 30 gün daha kabul edilir.
- **Telefonun yetkisi dardır:** cihaz anahtarı sadece uygulamada olan bölümlere ulaşır (liste E aşamasında); yönetici hesabı olsa bile terminal, sunucu dosyaları, firewall, deploy ve Cloudflare kapalıdır.
- Şifre veya 2FA değişince, hesap askıya alınınca ya da "oturumları kapat" denince telefonların bağlantısı düşer. Kayıtlı telefonlar: Ayarlar > Bu cihaz.
- Web'de sonradan gelen mesajda ne zaman yazıldığı görünür.
- Çalışma alanı veritabanı şema 7 (`kokpit_chat_yanki`, `kokpit_chat_keys`).

Bilinen sınırlar:
- Kokpit sohbetleri uçtan uca şifreli **değildir**: sunucu okuyabilir (web'de de öyle). Aradaki telefonlar okuyamaz.
- Panelin önünde Cloudflare Access varsa uygulama bağlanamaz; `/api/mobile/` için Access'te istisna gerekir.
- Sadece https adres kabul edilir.
- Dosyalar telefonda gösterilmez, sayısı yazılır. Telefondan yeni Kokpit sohbeti açma E'de.
- Hiç hesabı olmayan telefon mesajı taşır ama sunucuya kendisi bırakamaz; hesabı olan bir telefona rastlaması gerekir.

### C aşaması: test listesi
- [ ] Telefonu sunucuya bağlama (şifre + 2FA), mevcut sohbetlerin gelmesi
- [ ] Telefondan yazılanın web'de, web'den yazılanın telefonda görünmesi
- [ ] İnterneti kapalı telefondan yazılan mesajın, internetli üçüncü telefon üzerinden web'e ulaşması ve cevabın dönmesi
- [ ] İnternet gelince mesajların çift görünmemesi
- [ ] Panelden telefonu kaldırınca bağlantının düşmesi

### D aşaması: kararlar
- **Hesap ve internet gerekmez.** Yardım çağrısı Bluetooth'la yayılır; internet veya internetli bir köprü varsa Kokpit sohbetlerine de düşer (web'de normal mesaj olarak görünür).
- **Soru üç yoldan gelir:** kullanıcının kendisi, çevredeki en az 3 telefonun 12 saniye içinde sarsılması, sunucudan gelen deprem kaydı. İki telefon sarsılırsa sadece sessiz bir bildirim çıkar. Tek telefon hiçbir zaman karar vermez.
- **Sarsıntı** sadece telefon şarjdayken ve hareketsizken dinlenir (pil). Telefon çalarken sayılmaz.
- **Deprem kaydı:** sunucu, kayıtlı telefon varsa dakikada bir AFAD ve EMSC'ye sorar. Telefon uzaklığı kendi hesaplar; **konum sunucuya bunun için gönderilmez**. Yaklaşık yarıçap: 5,0 için 30 km, 6,0 için 100 km, 7,0 için 300 km. İki saatten eski deprem için sorulmaz.
- **Cevap verilmezse:** 3 dakika yüksek sesle çalar, sonra enkaz modu başlar: Bluetooth'ta yardım işareti, 10 dakikada bir düdük, üç vuruş + ara + üç vuruşla yardım çağrısı. "Cevap vermedi" haberi **sadece kullanıcı önceden izin verdiyse** gider.
- **Kime gider:** bütün kişiler, gruplar ve Kokpit sohbetleri; tek tek kapatılabilir. Yardım çağrısı ayrıca yakındaki yabancılara şifresiz gider (kapatılabilir). "İyiyim" yabancılara gitmez; önceden yardım istendiyse bittiği onlara da bildirilir.
- **Tekrar:** ilk 3 saat yarım saatte bir, sonra 3 saatte bir; konum belli olunca veya çok iyileşince hemen.
- **Arama ekranı:** kişinin uzaklığı, yönü, haritası, telefonunun sinyal gücü ("yaklaşıyorsun") ve telefonuna düdük çaldırma. Düdük isteğine sadece yardım işareti veren telefon uyar.
- **Kilit ekranı:** soru kilidin üstünde açılır; kilitliyken sohbetler görünmez.
- **Pil:** %30 altında vuruş dinlenmez, %15 altında sadece seyrek işaret verilir.
- **Tatbikat:** aynı ekran ve ses, kimseye haber gitmez.
- Google servisleri kullanılmaz; konum Android'in kendisinden alınır.

Bilinen sınırlar:
- **Erken uyarı değildir ve 112'nin yerini tutmaz.** AFAD kaydı depremden dakikalar sonra yayımlanır.
- AFAD kayıtlarının saat dilimi belgede yazmıyor; ilerideki bir saatle gelirse Türkiye saati sayılıyor. Gerçek kayıtla kontrol edilmeli.
- Sarsıntı ve vuruş eşikleri hesapla üretilmiş verilerle sınandı; gerçek telefonda ayar gerekebilir.
- Bluetooth sinyali yön göstermez; enkaz altında menzil birkaç metreye düşebilir.
- Telefon yeniden başlayıp uygulama hiç açılmadıysa Android konumu vermeyebilir; o zaman son bilinen konum kullanılır.
- Android 14 ve üstünde kilit ekranında açılma izni ayrıca istenebilir (Depreme hazırlık ekranında).
- Üç telefonu elinde tutan kötü niyetli biri yakındakilere yanlış soru sordurabilir. Yayılmaz: sarsıntı haberi sadece komşuya gider.

### D aşaması: test listesi
- [ ] Tatbikat: ekran kilitliyken yüksek sesle çalıyor ve kilidin üstünde açılıyor; kimseye haber gitmiyor
- [ ] "İyiyim" ve "Yardım lazım" ikinci telefona geliyor, yardım çağrısı sessizdeyken bile çalıyor
- [ ] Arama ekranında uzaklaşınca ve yaklaşınca sinyal değişiyor; "Düdük çaldır" çalışıyor
- [ ] Tatbikatta üç vuruş + ara + üç vuruş yardım çağrısına dönüşüyor
- [ ] Şarjdaki üç telefonun durduğu masa sallanınca soru geliyor
- [ ] Sunucuya bağlı telefonda günlükte deprem verisi hatası yok (panelin loglarında "deprem verisi alınamıyor" yazmamalı)
- [ ] Yardım işareti verirken bir gecelik pil tüketimi

### E aşaması: kararlar
- **Ana ekran:** sunucusu olan kullanıcıda iki bölüm: Kokpit (uygulamalar) ve Yankı ile acil durum. Sunucusuz kullanımda sadece Yankı.
- **Sistem ve Uptime Flutter'da.** Çalışma alanı uygulamaları, Dosya Feneri ve Ayarlar, panelin kendi ekranları olarak uygulamanın içinde açılır (WebView). Aynı ekranı iki kez yazıp ayrı ayrı bakımını yapmamak için; panele eklenen yenilik uygulamaya da kendiliğinden gelir.
- **Yeniden giriş yok:** her ekran açılışında kayıtlı telefon sunucudan kısa ömürlü bir oturum alır, düşerse kendisi yeniler. Telefonun kaydı silinince açık ekran da kapanır.
- **Yönetici kilidi:** Sistem, Uptime, Dosya Feneri ve yöneticinin Ayarlar'ı telefonun ekran kilidiyle açılır, 5 dakika kullanılmayınca yeniden sorulur. Kilit açılmadan alınan oturumla sunucu da yönetici isteklerini reddeder. Ekran kilidi olmayan telefonda bu ekranlar açılmaz.
- **Telefona kapalı bölümler sunucuda da kapalı:** terminal, sunucu dosyaları, projeler, siteler, deploy, firewall, güvenlik, işlem kayıtları, güncelleme, Cloudflare. Klasör izinleri ve terminal ayarı telefondan değiştirilemez.
- **Bildirimler:** görev, paylaşım ve sunucu uyarıları eşitlemeyle gelir, dokununca ilgili ekran açılır. Google bildirim servisi kullanılmaz.
- Dosya yükleme, indirme, tam ekran video uygulamanın içinde çalışır; dış bağlantılar tarayıcıda açılır.

Bilinen sınırlar:
- Bildirimler için Yankı'nın açık olması gerekir (arka plan servisi odur). Uygulama kapalıyken biriken bildirimler sunucuda en çok 24 saat ve bellekte durur; sunucu yeniden başlarsa telefona gitmez, panelde görünür.
- Uygulama arka plana geçince panel ekranı durur: müzik arka planda çalmaz, büyük yükleme yarıda kalabilir.
- Telefonun paylaş menüsünde Kokpit yok (PWA'da var); karekodla kişi ekleme F aşamasında geldi.
- Şifresini uygulamadan değiştiren kullanıcının bütün telefonları gibi o telefonu da düşer, yeniden bağlanması gerekir.

### E aşaması: test listesi
- [ ] Ana ekranda sadece rolün izin verdiği uygulamalar görünüyor ve hepsi açılıyor, giriş sormuyor
- [ ] Geri tuşu ve sol üstteki ok ana ekrana dönüyor; klavye yazı alanını kapatmıyor
- [ ] Galeri ve Dosyalarım'da yükleme; dosya, PDF ve veritabanı dışa aktarımı indirme
- [ ] Sistem, Uptime, Dosya Feneri ve Ayarlar parmak izi veya desen istiyor
- [ ] Görev atanınca ve bir site çökünce bildirim geliyor, dokununca ilgili ekran açılıyor
- [ ] Panelden telefonu kaldırınca açık ekran kapanıyor
- [ ] Ekran döndürme, koyu ve açık tema

### F aşaması: kararlar
- **Arama haritası:** yardım işareti veren telefonun yanından geçen telefon, işareti nerede ve ne güçte duyduğunu yayar. Kayıtlar telefonlar arasında taşınır; yeterince kayıt gelince telefonun yaklaşık yeri hesaplanır. İnternet ve harita verisi gerekmez: ekran kuzey yukarıda basit bir şema çizer, istenirse telefonun harita uygulaması açılır.
- **Geçen kişi adsızdır:** her kayıt yeni üretilen bir anahtarla imzalanır, içinde ad veya kimlik yoktur. Sadece depreme hazırlığı açmış ve "Arama haritasına yardım et" açık olan telefon gönderir; yakında yardım isteyen yoksa hiçbir şey gitmez.
- **Bina yoklaması:** şifreli grubun üzerine kurulu. Üyeler daireyi, kişi sayısını ve notu önceden yazar. "Yoklama başlat" bütün üyelere sorar, bildirimden cevaplanır. Telefonu susan üye için başkası "gördüm, iyi" veya "yardım lazım" diyebilir; kimin bildirdiği yazar. Bir grupta en fazla 25 telefon; büyük binada blok veya kat kat grup kurulur.
- **Uygulamayı verme:** önce Android'in paylaşımı (Quick Share, Bluetooth). Olmazsa telefon internetsiz bir Wi-Fi ağı açar; karşıdaki iki karekodu okutup indirir. Ağ 20 dakika sonra veya ekrandan çıkınca kapanır.
- **Karekodla kişi ekleme:** karşıdaki kendi kamerasıyla okutur, uygulama sormadan kimseyi eklemez. Açık odaya gerek kalmadı.

Bilinen sınırlar:
- Yer tahmini kabadır: en iyi halde 10-20 m, enkaz ve duvar yanıltır. Yanından en az birkaç telefon geçmeli.
- Kötü niyetli biri sahte kayıt yayabilir; harita ipucudur, kanıt değildir.
- iPhone'a uygulama verilemez. Bazı kamera uygulamaları kişi karekodunu açmaz, yazıyı gösterir; kod o zaman elle yapıştırılır.
- Bazı telefonlar kendi erişim noktası açıkken bu Wi-Fi ağını açamaz.
- Google Play'in "otomatik koruma" ayarı kapalı kalmalı, yoksa elden verilen kopya açılmaz (G aşaması).

### F aşaması: test listesi
- [ ] Bir telefon yardım isterken ikincisi konumu açık halde yanından geçiyor; üçüncü telefonda haritada yaklaşık yeri görünüyor
- [ ] Bina grubu: daire bilgileri herkeste görünüyor, sonradan eklenen de görüyor
- [ ] Yoklama başlatınca üyelere bildirim geliyor, bildirimden "İyiyim" listeye düşüyor
- [ ] "Paylaş" ile Quick Share veya Bluetooth'tan gönderilen uygulama kuruluyor
- [ ] Wi-Fi ağı ve iki karekodla indirme çalışıyor (Google Play'den kurulmuş telefondan da)
- [ ] Kişi karekodu kamerayla okununca uygulama açılıp soruyor

### G aşaması: kararlar
- Google'ın sohbet kuralları için kullanım koşulları kabulü, açık oda kuralları, mesajı ve kişiyi **bildirme** eklendi. Bildirim e-postayla gider: telefonlar arası mesajları gören bir sunucu yok.
- Konum izninden önce, uygulama kapalıyken de kullanıldığını anlatan açıklama çıkar.
- Yükleme anahtarı deponun dışında; `key.properties` commit edilmez. Yoksa derleme deneme anahtarıyla imzalanır.
- Play'in otomatik koruması kapalı kalır: açılırsa elden verilen kopya kullanıcıyı Play'e yönlendirir.
- GitHub'a Play'in imzaladığı APK konur, sürüm "son sürüm" olarak işaretlenmez; yoksa panelin güncellemesi bozulur.
- Gelen riskler: Google pil kısıtlaması iznini veya tam ekran bildirimi reddedebilir. İkisi olmadan da uygulama çalışır, izinleri kullanıcı ayarlardan verir.

Gelecek sürümler: LoRa (Meshtastic benzeri cihazlarla uzun mesafe).

## Yayımlanan sürümler

| Sürüm | Öne çıkanlar |
|---|---|
| **0.1.0** | İlk sürüm: sistem metrikleri, PM2 / Docker / systemd yönetimi, Nginx siteleri ve SSL, güvenlik skoru ve SSH saldırı analizi, Telegram bildirimleri, şifre + TOTP 2FA, kendini güncelleme, tek komutla kurulum ve sunucu sertleştirme |
| **0.1.1** | Daha hızlı açılış ve daha düşük bellek kullanımı (SSH logları arka planda, satır satır okunuyor) |
| **0.1.2** | Güvenlik kontrolleri daha anlaşılır; fail2ban'ın gerçekten çalışıp çalışmadığı kontrol ediliyor |
| **0.2.0** | Yeni arayüz, Ayarlar sayfası (her şey panelden), düzenlenebilir bildirim şablonları, hesap ve kullanıcı yönetimi, açık / koyu tema |
| **0.3.0** | Uptime izleme, Firewall sayfası (otomatik geri almalı), saldırı haritası, dosya gezgini, web terminali, tek tıkla deploy (otomatik geri almalı), Telegram komutları |
| **0.4.0** | Port tarama tespiti, dinleyen portlar, web saldırıları ve sızan dosya tespiti, Nginx gerçek IP ayarı, isteğe bağlı Cloudflare entegrasyonu, log kuralları, OIDC izleme, yeni site sihirbazı |
| **0.4.1** | Site sihirbazı tünel yeniden başlarken bağlantı kopsa da sonucu bekliyor; "Hangi projeler destekleniyor?" bilgi kutusu |
| **1.2.0** | Veritabanları, kullanıcılar ve roller, çalışma alanı uygulamaları (Notlar, Görevler, Dosyalar, Kod, Galeri, Medya), Sohbet, umbrelOS benzeri ana ekran, telefon uygulaması (PWA) ve bildirimler |
| **1.3.0** | Dosya Feneri: diskte ne, nerede, ne kadar yer kaplıyor; temizlik önerileri |
| **1.3.1** | Port tarama tespiti artık diske log yazmıyor (NFLOG); eski kural kendiliğinden kalkıyor |
| **1.3.2** | Dosya Feneri disk doluluğunu `df` ile aynı hesaplıyor |
| **1.4.0** | Kokpit Mobil (deneme) için sunucu desteği: telefon kaydı, eşitleme ve köprü, uygulama içi ekranlar, bildirimler, deprem kayıtları |
| **1.4.1** | Davet: süre seçimi (varsayılan 10 dakika), sayfa yenilenince 2FA kurulumu kaldığı yerden sürer, telefondaki uygulamaya ekleme düğmesi, saat farkı uyarısı |

## Bilinen eksikler

Şu an bilinen açık bir eksik yok. 1.1.1'de kapatılanlar aşağıda; yeni çıkanlar buraya eklenir.

Kod ile değil kullanımla dikkat edilmesi gerekenler:

- **Veritabanı "sadece okuma" modu:** yan etkili fonksiyonlar (oturum sonlandırma, dosya okuma, kilit, bekleme) engellenir, ama asıl güvence veritabanında sadece SELECT yetkisi olan bir kullanıcıdır.
- **Roller:** Veritabanları'nda "yönet" yetkisi sadece güvenilen kişilere verilmeli; bu kişiler yalnızca Ayarlar > Roller'deki izinli adreslere bağlantı açabilir.

## Kapsam dışı (bilinçli olarak eklenmeyecek)

| Özellik | Neden |
|---|---|
| Herkese açık durum sayfası | Panel dışarıya kapalı olacak şekilde tasarlandı; herkese açık bir sayfa bu modeli bozar. Bunun için ayrı araçlar var |
| Panelden SSH anahtarı yönetimi | Sunucuya erişimin anahtarını, sunucuyu yöneten panele bağlamak riski büyütür; anahtarlar SSH ile yönetilmeli |
| Cloudflare Access entegrasyonu | Panel kendi şifre + 2FA girişini kullanır; Access önüne bağımsız bir katman olarak konur |
| Yedek takibi ve dosya değişikliği uyarıları | Ayrı ve kapsamlı bir iş; bunu iyi yapan özel araçlar var, panelin hafif kalması öncelikli |
| Dosya paylaşım linkleri | Panelin içindeki dosyalara giriş yapmadan erişim açmak, güvenlik modeline aykırı |
| Push ile otomatik deploy (webhook) | Deploy bilinçli olarak sadece panelden ve Telegram butonundan başlatılır; dışarıdan tetiklenebilen bir uç nokta açılmaz |

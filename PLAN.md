# Yol Haritası

Kokpit'in nereden geldiği ve nereye gittiği. Yayımlanan sürümlerin ayrıntıları [CHANGELOG.md](CHANGELOG.md)'de.
Planlanan sürümlerin kapsamı onaylandıkça burada güncellenir. Her sürümün sonunda "Test listesi" maddeleri işaretlenir.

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
- [ ] Kök diskin taranması; Fener'deki toplamın `df` ile yakın çıkması
- [ ] Klasörlere inip çıkma, kutu haritası (bilgisayar ve telefon)
- [ ] En büyük dosyalar ve türler
- [ ] Temizlik önerileri (journal, apt, eski loglar) ve kazanılan alan
- [ ] İzinli klasörde silme; izinsiz yerde silme düğmesinin çıkmaması

## 1.4: Masaüstünde pencere modu (isteğe bağlı)

İki uygulamayı yan yana açmak (örneğin Sohbet ve Görevler); telefon tam ekran kalır.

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

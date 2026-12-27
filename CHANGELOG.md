# Değişiklik Günlüğü

Bu dosyadaki her `## [sürüm]` bölümü, GitHub Release notu olarak otomatik kullanılır.
Biçim: [Keep a Changelog](https://keepachangelog.com/tr-TR/1.1.0/), sürümleme: [SemVer](https://semver.org/lang/tr/).

## [1.4.1] - 2026-12-27

### Değişti
- Davet bağlantısının süresi seçilebiliyor: 10 dakika (varsayılan), 1 saat, 1 gün veya 7 gün. Kalan süre açıkça yazılıyor; önceden 7 gün sonrasının saati, bağlantı hemen bitecekmiş gibi görünüyordu. Kişi 2FA kurulumuna başlayınca bitirmesi için en az 30 dakikası olur.

### Düzeltildi
- **Davetle hesap açarken 2FA kodu hep hatalı çıkabiliyordu.** Telefonda doğrulama uygulamasına geçip dönünce sayfa yenilenirse yeni bir anahtar üretiliyor, uygulamaya eklenen kayıt işe yaramıyordu. Artık aynı anahtarla kaldığı yerden devam ediyor.
- 2FA kurulumunda telefondan açanlar için "Bu telefondaki uygulamaya ekle" düğmesi: kendi ekranındaki QR okutulamaz.
- Kod tutmayınca telefonun saati yanlışsa ne kadar şaştığı yazıyor.

## [1.4.0] - 2026-12-27

### Eklendi
- **Kokpit Mobil (deneme) için sunucu desteği.** Telefon şifre ve 2FA ile bir kez bağlanır, sonra sohbetler internet olmadan da sürer: internetsiz yazılan mesajı, interneti olan herhangi bir Kokpit Mobil kullanıcısının telefonu sunucuya getirir ve cevabı geri götürür. Aradaki telefon içeriği okuyamaz. Uygulama henüz yayımlanmadı; kaynağı `mobile/` klasöründe.
- Ayarlar > Bu cihaz: hesaba bağlı telefonlar ve bağlantıyı kaldırma. Şifre veya 2FA değişince, hesap askıya alınınca ya da oturumlar kapatılınca telefonların bağlantısı da düşer.
- **Kokpit Mobil içinden çalışma alanı, Sistem, Uptime, Dosya Feneri ve Ayarlar.** Panel ekranları uygulamanın içinde yeniden giriş istemeden açılır; yönetici ekranları telefonun ekran kilidini ister. Telefondan terminale, sunucu dosyalarına, firewall'a, deploy'a ve Cloudflare'e ulaşılamaz.
- Görev, paylaşım ve sunucu uyarısı bildirimleri Kokpit Mobil'e de gider.
- **Kokpit Mobil için deprem kayıtları.** Hesaba bağlı telefon varsa sunucu dakikada bir AFAD ve EMSC'ye sorar, 4,5 ve üstü depremleri telefonlara iletir. Yakın olup olmadığını telefon hesaplar; konum sunucuya gelmez. Bağlı telefon yoksa dışarıya istek yapılmaz. Bu bir erken uyarı değildir.
- Sohbette, telefonda internetsiz yazılıp sonradan ulaşan mesajın ne zaman yazıldığı görünür.

## [1.3.2] - 2026-12-26

### Düzeltildi
- Dosya Feneri disk doluluğunu sistem sayfasından ve `df`'ten farklı (yaklaşık %5 fazla) gösteriyordu: ext4'ün root için ayırdığı alanı dolu sayıyordu. Artık aynı hesap kullanılıyor ve yüzde de gösteriliyor.

## [1.3.1] - 2026-12-26

### Düzeltildi
- **Port tarama tespiti diski dolduruyordu.** Engellenen paketler için eklenen log kuralı dakikada 3000 satıra kadar kernel loguna yazıyordu; bu satırlar `syslog`, `kern.log` ve journal'a birlikte düştüğü için sürekli taranan bir sunucuda günde gigabaytlarca yer kaplıyordu. Paketler artık NFLOG ile doğrudan Kokpit'e geliyor ve diske hiç yazılmıyor. Eski kural güncellemeden sonra kendiliğinden kaldırılıyor. NFLOG kullanılamayan sistemlerde log kuralı dakikada 60 satırla sınırlı. Daha önce birikmiş logları temizlemek için REHBER'deki "Disk doluyor" bölümüne bak.

## [1.3.0] - 2026-12-26

### Eklendi
- **Dosya Feneri:** sunucuda ne, nerede, ne kadar yer kaplıyor (sadece yönetici, çalışma alanından bağımsız).
  - Diski paralel tarar; başka disklere ve /proc, /sys gibi sanal dosya sistemlerine geçmez, sabit bağlantıları bir kez sayar, gerçek disk kullanımını ölçer. İlerleme canlı görünür, durdurulabilir.
  - Klasörler: kutu haritası ve boyuta göre liste, tıklayarak içine inme; en büyük 200 dosya; türlere göre dağılım (video, log, arşiv, node_modules, Docker…).
  - Öneriler: sistem günlüğü, apt önbelleği, eski loglar, PM2 logları, kullanılmayan Docker imajları, çökme dökümleri, çöp kutusu. Her biri boyutuyla, tek tıkla güvenli temizlik.
  - Silme sadece Ayarlar'da silme izni verilen klasörlerde; diğer yerler için "Sunucu dosyalarında aç".
  - Taranan toplam ile disk doluluğu çok farklıysa olası nedeni (silinmiş ama açık tutulan dosyalar) gösterir.

## [1.2.0] - 2026-12-26

### Eklendi
- **Telefon uygulaması (PWA):** Kokpit ana ekrana uygulama olarak eklenebilir (Ayarlar > Bu cihaz). Tam ekran açılış, uygulama ikonu ve kısayollar, bağlantı yokken açılan arayüz.
- **Telefon bildirimleri:** sohbet mesajları, bahsetmeler, görev atamaları, paylaşımlar ve (yöneticiye) sunucu uyarıları. Web Push ile, dış servis veya kütüphane olmadan; her sunucu kendi anahtarını üretir, içerik uçtan uca şifrelenir. Bildirim her cihaz için ayrı açılır.
- Uygulama ikonunda okunmamış sohbet sayısı.
- Telefonun paylaş menüsünde Kokpit: dosya ve bağlantıları Dosyalarım'a yükle veya sohbete gönder.
- **Yeni masaüstü arayüzü (umbrelOS benzeri):** kenar çubuğu kalktı, yerine kişisel bir ana ekran geldi.
  - Manzara duvar kağıtları (dağlar, kutup ışığı, gece, sis, kumul, okyanus; kodla üretildi, `web/scripts/duvar-uret.py`) ve kendi fotoğrafını yükleme (sadece sahibi görür, sunucuda yeniden kodlanır). Düğmeler, anahtarlar ve odak halkası duvar kağıdının rengini alır; kendi fotoğrafında renk fotoğraftan bulunur.
  - Ortada logo ve selamlama; altında saydam cam widget'lar (Dosyalar, Depolama, Canlı kullanım, Uyarılar, Görevler, Sohbet; en fazla 6) ve sayfalı uygulama ızgarası.
  - Dock'un üstünde arama (Ctrl+K): uygulamalar ve Sunucu sayfaları.
  - Yeni uygulama simgeleri: her uygulama için derinlikli, elle çizilmiş SVG simgeler (`web/public/ikon`).
  - Altta dock: sabitlenmiş uygulamalar, açık uygulama göstergesi, sohbet rozeti. Bir ikona sağ tıklayıp (telefonda basılı tutup) dock'a eklenir veya çıkarılır.
  - Uygulamalar ana ekranın üstünde bir pencerede açılır; telefonda tam ekran. Sunucu'nun sayfaları sadece Sunucu penceresinin kendi menüsünde.
  - Ana ekranda boş yere sağ tıklayınca duvar kağıdı ve widget menüsü.
  - Duvar kağıdı, dock ve widget düzeni hesaba bağlı (`PUT /api/me/desktop`), her cihazda aynı.
- **Sohbet:**
  - Birebir sohbetler ve gruplar; grup yöneticisi yeniden adlandırabilir, üye ekleyip çıkarabilir, yönetici atayabilir. Son yönetici ayrılınca en eski üye yönetici oluyor
  - WebSocket ile gerçek zamanlı mesajlaşma: yazıyor göstergesi, çevrimiçi durumu, okundu bilgisi ("Görüldü", gruplarda kaç kişinin gördüğü)
  - Bağlantı koparsa uyarı ve kendiliğinden yeniden bağlanma; bağlantı gelince kaçan mesajlar yükleniyor
  - Markdown mesajlar, yanıtlama, düzenleme, silme, @bahsetme (bahsedilen kişiye bildirim), dosya ve resim gönderme, mesajlarda arama
  - Sohbeti sessize alma ve gizleme; okunmamış sayıları uygulama ekranında, menüde ve sekme başlığında; başka sayfadayken yeni mesaj bildirimi
  - Gruptan çıkarılan veya ayrılan kişi eski mesajlara da hemen erişimini kaybediyor. Kimse, yönetici bile, üyesi olmadığı sohbeti okuyamaz
  - Bağlantı önizlemesi sunucudan çekilmiyor (gizlilik); spama karşı hız sınırı
  - Askıya alınan veya Sohbet yetkisi kaldırılan kullanıcının bağlantıları hemen kapanıyor
- **Dosyalarım:** herkese kendi depolama alanı
  - Klasörler, liste ve küçük resimli ızgara görünümü, sıralama, arama, çoklu seçim (telefonda basılı tutarak), taşıma, kopyalama, yeniden adlandırma
  - Büyük dosyalar parça parça yükleniyor; bağlantı koparsa kaldığı yerden devam ediyor. Her sayfada görünen yükleme paneli (ilerleme, iptal, tekrar dene); masaüstünde sürükle bırak, telefondan çoklu dosya seçme
  - Resim, video ve ses önizleme; PDF'yi yeni sekmede açma; klasörü ZIP olarak indirme; videolarda ileri sarma
  - Kullanıcılar arası paylaşım (Görüntüleyebilir / Düzenleyebilir); klasör paylaşımı içindeki her şeye geçerli. Kimse, yönetici bile, başkasının özel dosyasını göremez
  - Çöp kutusu: geri yükleme, kalıcı silme, boşaltma; silinen dosyalar 30 gün sonra kendiliğinden siliniyor
  - Kota: yönetici varsayılan kotayı ve kullanıcı başına kotayı belirleyebiliyor (Ayarlar → Kullanıcılar / Çalışma alanı); kota dolunca yükleme reddediliyor
  - Dosyalar güvenli başlıklarla sunuluyor: sadece resim, video, ses, PDF ve metin sayfada açılıyor; SVG ve HTML asla çalıştırılmıyor. Diskte rastgele adlarla saklandığı için kullanıcının yazdığı bir ad sunucuda bir yola dönüşemiyor
- **Kod:** Dosyalarım'daki metin ve kod dosyalarını düzenleme; klasör ağacı, sekmeler, dosya adına göre renklendirme (onlarca dil), bul ve değiştir, satır kaydırma, Ctrl/⌘+S, başka yerde değişen dosya için çakışma uyarısı
- **Galeri:**
  - Fotoğraf ve videolar çekim tarihine göre aylara gruplanmış zaman çizelgesinde; telefondan çoklu fotoğraf yükleme (Dosyalarım → Fotoğraflar)
  - Tam ekran görüntüleyici: kaydırarak geçiş, iki parmakla ve çift dokunarak yakınlaştırma, aşağı kaydırıp kapatma, bilgi paneli
  - Albümler ve albüm paylaşma; paylaşılan kişi sadece o albümdeki öğeleri görebiliyor, paylaşım kaldırılınca erişim hemen bitiyor
  - Konum bilgisi varsayılan olarak gizli; açılsa bile sadece fotoğrafın sahibine gösteriliyor, albüm paylaşılanlara hiçbir zaman
  - Küçük resimler bir kez üretilip saklanıyor; EXIF'ten çekim tarihi ve yönlendirme okunuyor; çok büyük ("bomba") görüntüler güvenlik için çözülmüyor
- **Medya:**
  - Video ve ses kütüphanesi, arama, "Kaldığın yerden devam et"
  - Video oynatıcı: kaldığın yerden devam, oynatma hızı, tam ekran; sayfanın altında mini müzik çalar ve telefonun kilit ekranından kontrol
  - Çalma listeleri
  - ffmpeg kuruluysa video kapak resmi ve süre; ffmpeg sadece yerel dosyaları ve bilinen medya biçimlerini açacak şekilde kısıtlı çalışıyor
- **Notlar uygulaması:**
  - Markdown editörü: başlık, kalın, italik, liste, yapılacak listesi, bağlantı ve kod için dokunmatik araç çubuğu; telefonda Düzenle / Önizleme, geniş ekranda yan yana önizleme
  - Klasörler (iç içe), etiketler, sabitleme, arşiv ve arama
  - Otomatik kaydetme; aynı not başka yerde değiştirildiyse üzerine yazmak yerine uyarı ("Onların sürümünü yükle" / "Benimkini yine de kaydet")
  - Resim ve dosya ekleme (yapıştırma, sürükle bırak veya seçme)
  - Notu belirli kişilerle görüntüleme veya düzenleme izniyle paylaşma; paylaşılan kişiye bildirim. Kimse, yönetici bile, başkasının özel notunu okuyamaz
- **Görevler uygulaması:**
  - Projeler, Kanban panosu (fareyle, telefonda basılı tutarak ve klavyeyle sürükle bırak) ve liste görünümü
  - Görevlerde Markdown açıklama, öncelik, bitiş tarihi, atananlar, etiketler, yapılacaklar listesi, dosya ekleri ve yorumlar
  - Proje üyeleri ve rolleri (Sahip / Düzenleyen / Görüntüleyen); görüntüleyenler yorum yazabilir ama görevleri değiştiremez
  - Sütun ekleme, sıralama, "tamamlanan sütun" işareti; oraya taşınan görev tamamlanmış sayılır
  - "Bana atananlar": Tümü / Bu hafta / Gecikmiş
  - Bildirimler: projeye eklenince, görev atanınca, göreve yorum yapılınca ve bitiş tarihine 24 saatten az kalınca
  - Aynı görev iki yerde düzenlenirse uyarı (sürüm kontrolü)
- **Dosya ekleri:** sunucunun diskinde, kayıtları çalışma alanı veritabanında; en fazla 20 MB. Resimler güvenli başlıklarla gösteriliyor, diğer dosyalar indiriliyor; not, görev veya proje silinince ekleri de siliniyor
- Çalışma alanı veritabanı Kokpit güncellendikten sonra açılışta kendiliğinden yeni şema sürümüne taşınıyor (ilk kurulum yine yöneticinin onayıyla yapılıyor)
- **Çalışma alanı (temel):** Kokpit artık sunucu panelinin yanında, ekipteki herkesin kullanabileceği bir çalışma alanı sunuyor. Ayarlar'dan tamamen kapatılabiliyor
  - **Uygulama ekranı:** girişten sonra rolüne göre açabildiğin uygulamaların ikonları. Sunucu paneli "Sunucu" uygulamasına taşındı (`/sunucu`)
  - **Kullanıcılar ve roller:** hazır Yönetici ve Üye rolleri; uygulama başına "yok / görüntüle / düzenle / yönet" izni ve Veritabanları'nda hangi bağlantıların görüneceği seçilebilen özel roller
  - **Davet bağlantısı:** tek kullanımlık, 7 gün geçerli; kullanıcı şifresini ve 2FA'sını ilk girişte kendisi kuruyor
  - Kullanıcıyı askıya alma ve silme, kullanıcının oturumlarını görme ve kapatma; son aktif yönetici korunuyor
  - **Profil:** görünen ad, unvan, e-posta, telefon ve profil fotoğrafı (sunucuda küçültülüp meta verisi siliniyor)
  - **Güvenlik:** kendi hesabından şifre ve 2FA değiştirme, açık oturumları tek tek veya toplu kapatma
  - **Kişiler:** ekip rehberi; arama, çevrimiçi durumu, e-posta ve telefon
  - **Çalışma alanı veritabanı:** Veritabanları'ndaki bir MySQL / MariaDB / PostgreSQL bağlantısı seçilip tek tıkla kuruluyor. Kokpit önce yetkileri deniyor, `kokpit_` önekli tablolarını kuruyor ve sürüm sürüm güncelliyor (iki Kokpit aynı anda güncelleyemez). Veritabanına ulaşılamazsa giriş ve sunucu paneli etkilenmiyor
  - **Bildirim zili:** panel içi bildirimler, okunmamış sayısı ve okundu işaretleme
- **Veritabanları uygulaması:** MySQL, MariaDB ve PostgreSQL veritabanlarını tarayıcıdan yönetme. Bu sunucudaki, başka bir sunucudaki veya bir hostingdeki veritabanına bağlanılabiliyor
  - Bağlantı ekleme ve düzenleme; TLS modları (kapalı, tercih edilir, zorunlu, sertifika doğrulamalı). Şifreler veri klasöründe şifreli saklanıyor, tarayıcıya hiç gönderilmiyor; sunucu adresi değişirse kayıtlı şifre yeni adrese gönderilmiyor
  - Kaydetmeden önce bağlantı testi: sürüm, gecikme, kullanıcı ve yetkiler; bağlanamazsa Türkçe ipucu (yanlış şifre, hostingde "Remote MySQL" IP izni, güvenlik duvarı, SSL zorunluluğu, bulunamayan veritabanı)
  - Gezgin: veritabanları (sistem veritabanları gizli), PostgreSQL şemaları, tablolar ve görünümler; tahmini satır sayısı, boyut ve tablo arama
  - Tablo verisi: sayfalı görünüm, sıralama, filtreler, NULL ve binary değerlerin ayrı gösterimi; birincil anahtarı olan tablolarda satır ekleme, düzenleme ve silme
  - Tablo yapısı: sütunlar, indeksler, yabancı anahtarlar ve kopyalanabilir DDL
  - SQL editörü: sözdizimi renklendirme, tablo adı tamamlama, Ctrl/⌘+Enter ile çalıştırma, birden fazla komut ve her biri için ayrı sonuç, hata konumunun işaretlenmesi, 30 sn zaman aşımı ve satır sınırı
  - DROP, TRUNCATE, ALTER, WHERE'siz UPDATE/DELETE, GRANT/REVOKE ve kullanıcı oluşturma için nedenleri gösteren onay
  - Bağlantı bazında **sadece okuma** modu: hem Kokpit'te izin listesiyle hem veritabanında salt okunur işlemle uygulanıyor
  - Sorgu geçmişi (bağlantı başına son 100) ve kayıtlı sorgular
  - Tabloyu veya sorgu sonucunu CSV ya da JSON olarak indirme; mysqldump/pg_dump ile SQL dökümü (araç kurulu değilse kurulum komutu gösteriliyor); `.sql` / `.sql.gz` içe aktarma (100 MB sınırı, onaylı)
  - Bağlantı değişiklikleri, satır yazma, içe ve dışa aktarma ve veriyi değiştiren her sorgu işlem kayıtlarına yazılıyor (şifreler gizlenerek)
  - Bütün ekranlar telefonda kullanılabiliyor
- **Tünelsiz yayın** (yeni site sihirbazı):
  - Cloudflare token'ı varsa A/AAAA kaydı API ile ekleniyor (proxy açık); sunucunun genel IP'si bulunamazsa (NAT) elle ekleme talimatı gösteriliyor
  - Aynı adda çakışan DNS kaydı (örneğin tünelden kalan CNAME) önizlemede engelleyici uyarı olarak gösteriliyor; "Mevcut kaydı değiştir" seçeneğiyle değiştirilebiliyor
  - HTTPS seçeneği: Yok / Let's Encrypt (certbot) / Cloudflare Origin sertifikası
  - Let's Encrypt: certbot yüklü değilse kurulum komutu gösteriliyor; Kokpit kaydı önce proxy kapalı açıyor, sertifika alınınca proxy'yi açıyor. certbot başarısız olursa site HTTP'de kalıyor ve hata gösteriliyor
  - Cloudflare Origin sertifikası: yapıştırılan sertifika ve anahtar doğrulanıyor (alan adını kapsıyor mu, süresi dolmuş mu, anahtar eşleşiyor mu), `/etc/ssl/kokpit/` altına yazılıyor (anahtar 0600); Nginx'e 443 bloğu ve https yönlendirmesi ekleniyor
  - Uptime izleyicisi sonuçtaki duruma göre http veya https ile ekleniyor; site kaldırılınca DNS kayıtları ve sertifikalar da siliniyor
- **PHP siteleri** (yeni site sihirbazı): WordPress, klasik PHP ve Laravel. Kurulu PHP-FPM sürümleri bulunup seçiliyor; yükleme klasörlerinde PHP çalıştırma engelleniyor; Laravel'de klasör `public` ile bitmiyorsa uyarılıyor
- **Nginx varsayılan site kontrolü** (Güvenlik sayfası): sunucuda tanımlı olmayan bir alan adıyla (veya IP ile) gelen istekler 80 ve 443'te başka bir siteyi gösteriyor mu? Hangi sitenin göründüğü yazılıyor
  - Tek tıkla düzeltme: 80'de `return 444`, 443'te `ssl_reject_handshake on` olan varsayılan site. Önce önizleme: ne değişecek, başka bir `default_server` var mı, hangi siteler etkilenecek. Ubuntu'nun `default` sitesi sadece onayla devre dışı bırakılıyor (dosyası silinmiyor). `nginx -t` başarısız olursa geri alınıyor; istenirse kaldırılabiliyor
  - Site sihirbazı, varsayılan site kurulu değilse önizlemede hatırlatıyor
- **Deploy: GitHub'dan klonla:** "Depo adresi" alanı; klasör yoksa veya boşsa depo `git clone` ile indiriliyor, klasörün sahibi çalıştıran kullanıcı oluyor, klonlama çıktısı canlı izleniyor. Sadece `https://` adresleri kabul ediliyor
  - Gizli depolar için erişim token'ı: şifreli saklanıyor, tarayıcıya geri gönderilmiyor, adrese, komut satırına veya loglara yazılmıyor; sonraki `git fetch` işlemlerinde de kullanılıyor
- Siteler sayfasında **yarım kalmış siteler** listesi ve tek tıkla temizleme

### Güvenlik
- Telefon bildirimleri sadece bilinen push servislerine gönderilir; istemciden gelen abonelik adresiyle sunucu keyfi adreslere istek atamaz.
- Cloudflare ve Telegram token'ları ayar dosyasında şifreli saklanıyor (eski düz metin değerler otomatik taşınır).
- Yönetici olmayanlar Veritabanları'nda sadece izin verilen adreslere bağlantı açabilir (Ayarlar > Roller); panel iç ağı yoklamak için kullanılamaz. Çalışma alanı bağlantısı role verilemez ve yönetici dışındakilere görünmez.
- Veritabanı "sadece okuma" modunda yan etkili fonksiyonlar (oturum sonlandırma, dosya okuma, kilit, bekleme) engelleniyor.
- Silinen kullanıcının paylaşım, üyelik ve atamaları temizleniyor.
- **Çalışma alanı verileri artık kullanıcı adıyla değil, değişmez ve tekrar kullanılmayan bir kullanıcı kimliğiyle tutuluyor.** Silinen bir kullanıcının adıyla yeni hesap açılırsa yeni hesap eski kişinin notlarını, dosyalarını, sohbetlerini, paylaşımlarını, proje üyeliklerini ve bildirimlerini göremez. Mevcut veriler açılışta kendiliğinden dönüştürülüyor (şema 6); daha önce silinmiş kullanıcıların kayıtları hiçbir hesapla eşleşmeyecek biçimde işaretleniyor. Oturumlar da hesap kimliğine bağlandı
- **Veritabanları → İçe aktar** artık SQL dosyasındaki istemci komutlarını (kabuk komutu çalıştırma, sunucudaki dosyaları okuma) çalıştırmıyor; dosya sadece veritabanında SQL olarak çalışıyor. Bu açık 0.6'dan beri vardı; içe aktarma yetkisi olan herkesi etkiliyordu. PostgreSQL için güncel `psql` gerekiyor (13.22, 14.19, 15.14, 16.10, 17.6 veya sonrası)
- MySQL/MariaDB çalışma alanında bildirimler kullanıcı adında büyük/küçük harf ayrımıyla eşleşiyor
- Kişi başına açık sohbet bağlantısı sayısı (8) ve "yazıyor" bildirimleri sınırlandı
- Çalma listesine eklerken erişilemeyen dosyalar var olmayan dosyalarla aynı şekilde "bulunamadı" görünüyor; başkalarının dosyaları hakkında bilgi edinilemiyor
- Markdown'da resim olarak sadece panelin kendi ekleri gösteriliyor
- Veritabanı bağlantısının TLS ayarı düşürülürse kayıtlı şifrenin yeniden girilmesi gerekiyor

### Değişti
- Not, görev ve sohbet ekleri yükleyenin depolama kotasına sayılıyor; Dosyalarım'daki ve kullanıcı listesindeki kullanım dosyalar ile eklerin toplamını gösteriyor
- Yeni kullanıcı adları "u_" ile başlayamaz (kullanıcı kimlikleri için ayrıldı)
- Silinmiş kullanıcılar paylaşım, üye ve mesaj listelerinde "Silinmiş kullanıcı" olarak görünüyor
- Web terminalinin WebSocket kodu ortak bir pakete taşındı (boşta kalan bağlantılar kapatılıyor, mesaj boyutu sınırlı)
- Yöneticinin dosya gezgininin adı "Sunucu dosyaları" oldu; düzenleyicisi renklendirmeli kod editörüne geçti (Ctrl+S, satır kaydırma)
- **Bütün sunucu sayfaları ve API'leri** (terminal, canlı akışlar, dosya indirme dahil) artık sadece Yönetici rolüne açık; kontrol API düzeyinde yapılıyor
- 0.7 öncesi kullanıcılar otomatik olarak Yönetici oldu; `kokpit kullanici-ekle` kullanıcıyı her zaman aktif Yönetici yapıyor
- Çalışma alanı kapalıyken sadece yöneticiler giriş yapabiliyor
- Oturum listesi ve "diğer oturumları kapat" artık sadece kendi oturumlarını kapsıyor; diğer kullanıcıların oturumları Ayarlar → Kullanıcılar'dan yönetiliyor
- Ayarlar Kişisel (Profil, Güvenlik) ve Sistem olarak ikiye ayrıldı
- Veritabanları'nda rolün izin vermediği işlemler gizleniyor; görüntüleme yetkisiyle sorgular salt okunur çalışıyor, yönetici olmayanlar sadece kendi sorgu geçmişini görüyor
- Yetkisiz (403) yanıtlar artık oturumu kapatmıyor
- **Yeni site sihirbazı, tünelsiz yayında:**
  - Önizleme artık HTTPS'in kurulmadığını açıkça uyarıyor (`sudo certbot --nginx -d <alan adı>` veya Cloudflare Origin sertifikası); formda da aynı not görünüyor
  - 80/443 portları firewall'da herkese açık değilse (örn. sadece Cloudflare aralıkları) Let's Encrypt doğrulamasının zaman aşımına uğrayacağı uyarılıyor
  - DNS açıklaması A kaydını (sunucunun IP'si) ve aynı adlı CNAME'in önce silinmesi gerektiğini anlatıyor
  - Uptime izleyicisi `http://` ile ekleniyor, `X-Forwarded-Proto` doğru gönderiliyor, "Siteyi aç" http adresini açıyor
- Sihirbazda "Tek sayfa uygulaması" seçeneği varsayılan olarak kapalı; React, Vue veya Angular router kullanan uygulamalarda açılması gerektiği açıklandı
- Sihirbazdan "Deploy projesi ekle" denince klasör olarak derleme çıktısı (dist, build…) yerine projenin kendi klasörü öneriliyor
- Cloudflare panelinden (token ile) yönetilen tünellerde sihirbaz `config.yml`'yi boşuna değiştirmek yerine bunu açıkça söylüyor
- Yol haritası `PLAN.md` dosyasına yazıldı; README, REHBER ve geliştirme rehberi 0.4 özelliklerine göre güncellendi

### Düzeltildi
- Profil fotoğrafı değişince başkaları da hemen yenisini görüyor (önbellek doğrulaması).
- Dosyalarım'da sayfa yenilense de yarım kalan yükleme kaldığı yerden devam ediyor.
- Kod'da kaydedilmemiş değişiklik varken tarayıcının geri tuşu uyarıyor.
- SQL editörü MySQL'de `DELIMITER` satırını tanıyor; prosedürlerin bütün sonuç kümeleri gösteriliyor.
- Dinleyen portlarda iç içe firewall adres aralıkları doğru değerlendiriliyor.
- Site sihirbazı çökse bile oluşturduğu DNS kaydı ve uptime izleyicisi kaldırırken bulunuyor.
- Deploy'da token kullanıcı adı ayarlanabiliyor (Bitbucket gibi sağlayıcılar için).
- Entegrasyon testleri paket başına ayrı veritabanı kullanıyor; paralel çalıştırmada artık çakışmıyor.
- **Veritabanları:** PostgreSQL'de büyük harf içeren sütun adlarına (örneğin EF Core'un ürettiği `"Id"`) sahip tablolarda satırlar açılırken ve düzenlenirken çıkan `column ""Id"" does not exist` hatası giderildi
- **Port taramaları:** süresi dolan veya elle kaldırılan engelin firewall kuralı silinemezse kayıt artık silinmiyor; hata, deneme sayısı ve bir sonraki deneme zamanı gösteriliyor, artan aralıklarla (en fazla saatte bir) yeniden deneniyor ve "Tekrar dene" ile elle denenebiliyor. Böylece UFW'de sahipsiz kural kalmıyor
- **Web saldırıları:** "Nginx gerçek IP'yi kaydetmiyor" kontrolü siteye özel access loglarına da bakıyor ve hangi sitelerin etkilendiğini gösteriyor; `/.github/`, `/.well-known/`, `robots.txt`, sitemap ve uygulamaların `/credentials` gibi sayfaları artık "hassas dosya" sayılmıyor
- **Dinleyen portlar:** UFW kuralları sırasıyla (ilk eşleşen kural geçerli) değerlendiriliyor; ALLOW'dan önce gelen DENY artık görülüyor. IPv4 ve IPv6 ayrı, port aralıkları ve çoklu portlar dahil hesaplanıyor
- **Cloudflare:** 50'den fazla alan adı olan hesaplarda alan adları sayfa sayfa okunuyor
- **Yeni site sihirbazı:** panel oluşturma sırasında kapanırsa yapılan değişiklikler kaybolmuyor (yarım kayıt tutuluyor); bir site oluşturulurken site listesi beklemiyor
- Deploy: dolu ve git deposu olmayan bir klasöre ya da başka bir depoya bağlı bir klasöre klonlama açık bir hata mesajıyla reddediliyor
- **Yeni site sihirbazı:**
  - `config.yml`'de tünel adı yazılıysa CNAME artık doğru tünel kimliğine (UUID) yönleniyor; kimlik bulunamazsa hatalı kayıt açılmıyor
  - Tünel kuralı, onu kapsayan joker kuralın (`*.alanadi.com`) önüne ekleniyor; yeni site joker kurala takılmıyor
  - `originRequest` gibi iç içe alanlar içeren tünel ayarlarında kural silmek dosyayı bozmuyor
  - Statik site klasörü olarak sistem klasörleri, Kokpit veri klasörü ve bunlara giden sembolik bağlantılar seçilemiyor
  - Bağlantı koparsa veya sonuç alınamazsa aynı siteyi ikinci kez oluşturmayı önermiyor; Siteler listesini kontrol etmeni söylüyor
  - Durum sorgusu tünel yeniden başlarken takılı kalmıyor
  - Uptime izleyicisi veya sihirbaz kaydı silinemezse adım başarısız olarak gösteriliyor
- **Cloudflare:** panelden elle silinmiş bir engel Kokpit'ten sorunsuz kaldırılıyor (süresi dolan engeller takılı kalmıyor); aynı IPv6 adresi farklı yazımla iki kez engellenmiyor; alan adı değiştirilince başka alan adının olayları karışmıyor; token hiçbir alan adına erişemiyorsa uyarı çıkıyor
- **Web saldırıları:** "ilk/son görülme" zamanları ve "son saldırılar" listesi döndürülmüş loglarda da doğru; yanıt vermeyen sitelerde sızıntı kontrolü raporu dakikalarca bekletmiyor; Yenile butonu tek istek gönderiyor ve sonraki otomatik yenilemeler logları baştan okumuyor; açıkta kalan dosya uyarısı 7 günlük görünümde doğru süreyi yazıyor
- **Log kuralları:** eşik, süre, işlem veya engel süresi değişince kural yeniden başlatmadan uygulanıyor; 20 kural sınırı ve "kural bulunamadı" hataları gösteriliyor (önceden sessizce kaydedilmiyordu); kaynak değişince eski yol temizleniyor
- **Port taramaları:** saat geri alındığında raporun çökmesi giderildi; ayarlar penceresinde yazılanlar sayfa yenilenince silinmiyor
- Dinleyen portlar kartında yenileme hataları gösteriliyor, liste boşken bilgi mesajı çıkıyor
- Uptime ayrıntıları açılamazsa sonsuza kadar "Yükleniyor" yazmıyor
- Form etiketleri ekran okuyucular için alanlara bağlandı; telefonda pencere butonları ve sekmeler taşmıyor

## [0.4.1] - 2026-11-26

### Eklendi
- Yeni site sihirbazında **"Hangi projeler destekleniyor?"** bilgi kutusu: seçilen türe göre (çalışan uygulama veya statik dosyalar) hangi projelerin nasıl yayınlanacağı (Next.js, NestJS, Laravel Octane, Django/FastAPI, Go, Docker…; Vite, Angular, Hugo…) ve desteklenmeyenler (PHP-FPM ile çalışan siteler, tünelsiz HTTPS)

### Düzeltildi
- Panel aynı Cloudflare Tünel'in arkasındaysa, sihirbazla site oluştururken veya kaldırırken tünel yeniden başlatılınca panelin bağlantısı da kopuyor ve "Unexpected token '<' … is not valid JSON" hatası alınıyordu. Oluşturma ve kaldırma artık arka planda çalışıyor; arayüz bağlantı kopsa da beklemeye devam ediyor ve bağlantı gelince sonucu gösteriyor
- Cloudflare veya ara bir sunucu JSON yerine kendi HTML hata sayfasını döndürdüğünde anlaşılmaz bir hata yerine açık bir mesaj gösteriliyor

## [0.4.0] - 2026-11-26

### Eklendi
- **Port tarama tespiti** (Saldırılar → Port taramaları): Nmap, masscan gibi araçlarla yapılan taramalar firewall'un engellediği bağlantılardan tespit edilir; tarama türü (SYN, FIN, NULL, XMAS, UDP), taranan portlar ve ülke gösterilir
  - **İnternet geneli** tarayıcılar (Shodan, Censys, Shadowserver…) ile **seni hedefleyenler** ayrı listelenir. Ters DNS kaydı ileri yönde de doğrulanır; saldırgan sahte bir kayıtla kendini zararsız gösteremez
  - Gizlenme amaçlı taramalar (FIN/NULL/XMAS) ve SSH'a da giriş deneyen IP'ler her zaman hedefli sayılır
  - UFW'nin kendi logları dakikada birkaç satırla sınırlı olduğu için Kokpit, engellenen paketler için IP başına sınırlı ayrı bir log kuralı ekler (tespit kapatılınca kaldırılır)
  - **Otomatik engelleme** (varsayılan kapalı): hedefli taramaları firewall'da engeller; süre ayarlanabilir (varsayılan 24 saat, kalıcı da seçilebilir), süresi dolan engeller kendiliğinden kalkar. IP'ler elle de engellenip kaldırılabilir
  - Cloudflare adresleri, özel ağlar, panele giriş yapılan IP'ler ve beyaz listedekiler asla engellenmez
  - Yeni bildirim: **hedefli port taraması**
- **Dinleyen portlar** (Firewall sayfası): sunucuda bağlantı bekleyen her program ve internetten erişilebilir olup olmadığı (dışarı açık / sınırlı / firewall engelliyor / sadece sunucu içi)
  - Docker portlarının UFW kurallarını atladığı ayrıca belirtilir
  - Dışarıya açık olmaması gereken servisler (PostgreSQL, Redis, MongoDB, Docker API…) uyarı olarak gösterilir
  - Yeni bildirim: **dışarıya yeni port açıldı**
- **Web saldırıları** (Saldırılar → Web): Nginx access loglarından (döndürülmüş ve sıkıştırılmış eskiler dahil) saldırı istekleri bulunur: hassas dosya arama (.env, .git, yedekler), SQL injection, dizin dolaşma, XSS, komut çalıştırma denemeleri (Log4Shell vb.), WordPress ve yönetim paneli taramaları, saldırı araçları (sqlmap, nikto, nuclei…), çok fazla 404 üreten IP'ler
  - Hassas bir dosya isteğine 200 dönmüşse Kokpit dosyayı kendisi isteyip içeriğe bakar; gerçekten sızıyorsa kritik uyarı ve bildirim verir (tek sayfa uygulamalarının her yola ana sayfayı döndürmesi yanlış alarm üretmez)
  - Saldıran IP'ler Cloudflare'de, sunucu firewall'unda veya ikisinde birden engellenebilir
  - Yeni bildirim: **hassas dosya dışarıdan okunabiliyor**
- **Nginx gerçek IP ayarı:** Cloudflare Tünel/proxy arkasında Nginx'in ziyaretçi IP'si yerine 127.0.0.1 kaydettiği tespit edilir; tek tıkla `CF-Connecting-IP` ayarı eklenir (sadece tünelden ve Cloudflare'den gelen başlığa güvenilir, `nginx -t` başarısız olursa geri alınır)
- **Cloudflare entegrasyonu** (isteğe bağlı, Ayarlar → Cloudflare): API token doğrulanarak kaydedilir ve tarayıcıya hiç gönderilmez
  - IP'leri tüm alan adlarında süreli veya kalıcı engelleme (süresi dolanlar kendiliğinden kalkar)
  - "Under Attack" modunu panelden veya Telegram'dan (`/saldirimodu`, onay butonlu) açıp kapatma; kapatınca önceki güvenlik seviyesine dönülür
  - Cloudflare'in son 24 saatte engellediği isteklerin listesi
- **Log kuralları** (Güvenlik → Log kuralları): uygulama loglarında (dosya, systemd servisi veya PM2 uygulaması) `<IP>` içeren bir kalıba uyan satırlar izlenir; aynı IP belirlenen sürede eşiği aşarsa Cloudflare'de ve/veya firewall'da engellenir ya da sadece bildirilir
  - Kural kaydedilmeden önce mevcut loglarda denenebilir: kaç satırın eşleştiği, hangi IP'lerin eşiği aştığı görünür
  - Yeni bildirim: **log kuralı IP engelledi**
- **OIDC izleme:** Uptime'da "Kimlik sağlayıcı" türü; keşif belgesi, issuer eşleşmesi ve JWKS'te imza anahtarı olduğu kontrol edilir
- **Yeni site sihirbazı** (Siteler → Yeni site): alan adını ve uygulamanın portunu (veya statik site klasörünü) girince tek seferde yayına alır
  - Nginx site dosyası: siteye özel access/error logları, WebSocket desteği, `.env`/`.git` gibi gizli dosyalara erişim engeli; statik sitelerde tek sayfa uygulaması seçeneği. `nginx -t` ile doğrulanıp yeniden yüklenir
  - Cloudflare Tünel kuralı (yerel olarak yönetilen tünellerde): `config.yml` yedeklenir, `cloudflared ingress validate` ile doğrulanır, tünel yeniden başlatılır; tünel ayağa kalkmazsa eski dosyaya dönülür
  - DNS kaydı: Cloudflare token varsa API ile, yoksa `cloudflared` sertifikası varsa onunla eklenir; ikisi de yoksa eklenecek kayıt gösterilir
  - İsteğe bağlı uptime izleyicisi; ardından tek tıkla deploy projesi ekleme
  - Her değişiklik uygulanmadan önce önizlenir; bir adım başarısız olursa önceki adımlar geri alınır. Sihirbazla oluşturulan siteler sonradan aynı yerden kaldırılabilir (uygulamanın dosyalarına dokunulmaz)
  - Sınırlar: tünel kullanılmıyorsa Nginx'te sadece 80 portu ayarlanır, HTTPS certbot veya Cloudflare Origin sertifikasıyla ayrıca eklenmelidir. PHP-FPM ile çalışan siteler (WordPress, klasik Laravel) desteklenmez
- Saldırılar sayfası üç sekme oldu: SSH, Web, Port taramaları

### Değişti
- Örnek metinler ve testlerdeki alan adları tarafsız hale getirildi (example.com)

### Düzeltildi
- Bir deploy bittikten hemen sonra yenisi başlatılınca nadiren "zaten bir deploy sürüyor" hatası alınması

## [0.3.0] - 2026-11-25

### Eklendi
- **Uptime izleme:** Sitelere düzenli aralıklarla (30 sn – 30 dk) istek atılır; durum kodu ve isteğe bağlı "sayfada şu metin geçmeli" kontrolü. Son 24 saat saatlik şerit, 24 saat / 7 gün / 30 gün erişilebilirlik, yanıt süresi grafiği ve kesinti geçmişi. Nginx'teki siteler tek tıkla eklenebiliyor
- Yeni bildirimler: **site çöktü** (art arda 2 başarısız kontrol), **site düzeldi** (kesinti süresiyle), **SSL sertifikası bitiyor** (14 gün kala)
- **Firewall sayfası:** UFW kurallarını listeleme, ekleme (izin ver / engelle / sınırla, port veya aralık, kaynak IP/ağ, açıklama) ve silme; firewall'u açma / kapatma
  - Açarken SSH portuna izin veren bir kural yoksa engellenir
  - **Otomatik geri alma:** Firewall açıldıktan sonra seçilen süre (2/5/10 dk) içinde "her şey çalışıyor" onayı gelmezse kendiliğinden kapanır; yanlış kural yüzünden sunucuya erişimin kesilmesini önler
  - SSH kuralları silinirken ayrıca uyarılır; silme sırasında kural numarası değişmişse işlem reddedilir
- **Saldırı haritası:** Başarısız SSH denemelerinin ülkelere göre dünya haritası, ülke listesi, saatlik/günlük grafik ve en çok deneyen IP'ler (fail2ban'ın banladıkları işaretli). Ülke bilgisi sunucuya indirilen DB-IP Lite veritabanından bulunur, IP'ler dışarı gönderilmez
- Genel bakışta izlenen sitelerin durumu ve erişilemeyen siteler
- **Dosyalar:** İzin verdiğin klasörlerde dosya gezgini. Gezinme, klasör/dosya oluşturma, yeniden adlandırma, taşıma, silme, metin dosyalarını düzenleme (Ctrl+S, başkası değiştirdiyse üzerine yazmaz), resim/video/ses önizleme, dosya ve klasörleri (zip olarak) indirme
  - **Erişim izinleri:** "Klasöre erişim ver" ile sunucunun klasör ağacında gezip (sadece klasör adları görünür) bir klasör seçilir; okuma her zaman, **yazma** ve **silme** ayrı ayrı verilir. İzinler sonradan düzenlenebilir veya kaldırılabilir. Hassas konumlarda (/root, /home, /etc altı…) uyarı gösterilir
  - Varsayılan olarak `/srv/kokpit-depo` erişime açık gelir (panel root değilse, örn. kendi bilgisayarında, veri klasöründeki `depo`)
  - Sürükle bırak ile yükleme; büyük dosyalar 50 MB'lık parçalarla gönderilir (Cloudflare'in 100 MB sınırına takılmaz), bağlantı koparsa kaldığı yerden devam eder. Aynı adlı dosyanın üzerine yazmak silme izni ister
  - Klasörün dışına `..` veya sembolik bağlantı ile çıkılamaz; `/`, `/etc`, `/usr` gibi sistem klasörlerinin tamamına izin verilemez
  - Yeni dosyalar bulunduğu klasörün sahibine ait olur; düzenlenen dosyanın izinleri korunur
- **Web terminali:** Panelden sunucuda kabuk (xterm, tam renk, Türkçe karakter). 15 dakika işlem yapılmazsa kapanır, panel oturumu bitince kapanır, aynı anda en fazla 5 terminal. Ayarlar'dan kapatılabilir
- Yeni bildirim: **web terminali açıldı** (kim, hangi IP'den)
- Tüm dosya işlemleri ve terminal oturumları işlem kayıtlarına yazılır
- **Deploy:** Projeleri tek tıkla güncelleme. Sırasıyla: git'ten dalın en yeni sürümünü çeker, tanımlı adımları (npm ci, build, migrate…) çalıştırır, PM2 uygulamasını yeniden başlatır ve isteğe bağlı olarak siteye istek atıp yanıt verdiğini kontrol eder
  - Çıktı canlı izlenir, istenirse durdurulabilir; her projenin son 30 deploy'u ve çıktıları saklanır
  - **Otomatik geri alma:** bir adım veya sağlık kontrolü başarısız olursa önceki sürüme dönülüp adımlar yeniden çalıştırılır. Geçmişten istenen herhangi bir sürüme de elle dönülebilir
  - Sunucudaki klasörde commit edilmemiş değişiklik veya uzakta olmayan commit varsa üzerine yazmamak için deploy durur
  - Komutlar klasörün sahibi olan kullanıcıyla çalışır (isteğe bağlı başka kullanıcı seçilebilir); nvm ile kurulmuş Node otomatik bulunur
  - Node.js, pnpm, Laravel ve Go için hazır adım şablonları
  - Yeni bildirimler: **deploy tamamlandı**, **deploy başarısız**
- **Telegram komutları** (isteğe bağlı, varsayılan kapalı): `/durum`, `/servisler`, `/siteler`, `/deploy`, `/yenidenbaslat`
  - Sadece ayarlardaki Chat ID'den gelen mesajlara yanıt verilir; diğerleri sessizce yok sayılır
  - Deploy ve yeniden başlatma önce onay butonu ister; onay tek kullanımlık ve 2 dakika geçerli. Sadece "Telegram'dan deploy edilebilir" işaretli projeler listelenir; serbest komut çalıştırılamaz
  - Deploy'un hangi adımda olduğu ve sonucu aynı mesajda güncellenir

## [0.2.0] - 2026-11-24

### Eklendi
- **Ayarlar sayfası:** Telegram bağlantısı, uyarı eşikleri, izlenen servisler, oturum ve güncelleme ayarları artık panelden yapılıyor; terminale gerek yok
- **Mesaj şablonları:** 16 bildirim türünün her biri ayrı ayrı açılıp kapatılabiliyor, bekleme süresi ve mesaj şablonu düzenlenebiliyor. Değişkenler (`{{servis}}`, `{{ip}}`…), kalın/italik biçim ve Telegram görünümünde canlı önizleme
- **Hesap:** Şifre değiştirme ve 2FA'yı yeniden kurma (QR panelde görünür)
- **Kullanıcılar:** Panelden kullanıcı ekleme ve silme
- Açık / koyu / sistem teması
- Kenar çubuğu daraltılabiliyor (sol üstteki düğme veya Ctrl+B); tercih hatırlanıyor

### Değişti
- Arayüz shadcn/ui tarzında yeniden tasarlandı (dashboard-01 düzeni: inset kenar çubuğu, bölüm kartları, etkileşimli kaynak grafiği); yazı tipi Geist
- Bildirim şablonu düzenleyicisi Command penceresi düzeninde; küçük ekranlarda kaydırılabiliyor
- `config.env`'deki Telegram, eşik ve servis ayarları ilk açılışta panele aktarılır, sonrasında panelden yönetilir

## [0.1.2] - 2026-11-24

### Düzeltildi
- Güvenlik kontrolleri hem "kurulu" hem "kurulu değil" gibi çelişkili görünüyordu: başlıklar artık sadece neyin kontrol edildiğini, yanındaki metin gerçek durumu gösteriyor
- Fail2ban artık sadece kurulu olup olmadığına değil, servisin gerçekten çalışıp çalışmadığına da bakılarak kontrol ediliyor

## [0.1.1] - 2026-11-24

### Düzeltildi
- Panel açılırken SSH geçmişini taradığı için büyük log'lu sunucularda HTTP sunucusu geç başlıyordu; tarama artık arka planda
- Kurulum scripti panelin açılmasını 30 saniyeye kadar bekliyor
- Çok sayıda SSH saldırısı alan sunucularda bellek kullanımı 200 MB'a çıkıyordu: SSH log'ları artık satır satır okunuyor ve `journalctl --grep` ile önceden süzülüyor
- Go bellek sınırı 64 MB olarak ayarlandı

## [0.1.0] - 2026-11-24

İlk sürüm.

### Eklendi
- Sistem: CPU, RAM, swap, disk, ağ, load, sıcaklık; canlı ve 7 günlük grafikler; süreç listesi
- Projeler: PM2, Docker ve systemd yönetimi (başlat, durdur, yeniden başlat) ve canlı log
- Siteler: Nginx domainleri, SSL bitiş tarihleri, yanıt süresi kontrolü, `nginx -t` ve reload
- Güvenlik: 0–100 skor, SSH saldırı analizi, açık portlar, UFW durumu, fail2ban ile IP engelleme
- Telegram bildirimleri (servis çökmesi, disk, CPU/RAM, yeni IP'den SSH girişi, hatalı panel girişi)
- İşlem kayıtları ve oturum yönetimi
- Şifre + TOTP 2FA, giriş deneme sınırı, IP'ye bağlı oturumlar
- GitHub Releases üzerinden sürüm kontrolü ve panelden / terminalden güncelleme
- `install.sh` ile tek komutla kurulum, `sertlestir.sh` ile sunucu sertleştirme

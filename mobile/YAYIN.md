# Google Play'de yayınlama

Play Console'daki menü adları zamanla değişebilir. Sıra: anahtar, dosya, iç test, formlar, kapalı test, herkese açma.

## 1. İmza anahtarı (bir kez)

```bash
bash imza-olustur.sh
```

Anahtar `~/kokpit-anahtar/yukleme.jks` olarak oluşur. Dosyayı ve şifreyi yedekle. Kaybolursa Play Console'dan yükleme anahtarı sıfırlanabilir, ama çalınırsa başkası senin adına yükleme deneyebilir.

## 2. Yüklenecek dosya

```bash
flutter analyze && flutter test
flutter build appbundle --release --target-platform android-arm,android-arm64
```

Çıktı: `build/app/outputs/bundle/release/app-release.aab`

**Her yüklemede** `pubspec.yaml` içindeki sürümün `+` sonrasını artır (`0.9.0+1`, `0.9.0+2`…); Play aynı numarayı ikinci kez kabul etmez.

## 3. Uygulamayı oluştur

Play Console > Uygulama oluştur: ad **Kokpit: İnternetsiz Haberleşme**, dil Türkçe, uygulama, ücretsiz.

- Paket adı `com.ocbstd.kokpit` ilk yüklemeyle kalıcı olur.
- İmzalama: Google'ın oluşturduğu anahtar (varsayılan) kalsın.
- **Otomatik koruma (Automatic protection) KAPALI kalsın.** Açılırsa telefondan telefona verilen kopya kullanıcıyı Play'e yönlendirir ve internetsiz çalışmaz.

## 4. İç test

1. Test etme > Dahili test: e-posta listesi oluştur, aile telefonlarındaki Google hesaplarını ekle.
2. Sürüm oluştur, `.aab` dosyasını yükle, yayınla.
3. Katılım bağlantısını o telefonlara gönder. Bağlantıyı açıp kabul eden, uygulamayı Play'den kurar.

Telefonda USB ile kurduğun sürüm varsa **önce onu kaldır**: imzası farklıdır, Play üstüne kuramaz. Kaldırınca telefondaki sohbetler ve kişiler silinir.

Test listeleri `PLAN.md` içinde, A'dan F'ye.

## 5. Mağaza sayfası

| Alan | Metin |
|---|---|
| Ad | Kokpit: İnternetsiz Haberleşme |
| Kısa açıklama | İnternet yokken yakındaki telefonlarla mesajlaş, acil durumda haber ver. |
| Kategori | Haberleşme (Sosyal seçme: başka kurallar gelir) |
| E-posta | destek@ocbstd.com |
| Gizlilik politikası | https://github.com/OsmanxCan/kokpit/blob/main/mobile/GIZLILIK.md |
| Simge, tanıtım görseli | `magaza/ikon-512.png`, `magaza/tanitim-1024x500.png` |
| Ekran görüntüsü | En az 2, 4 olsun: Yankı listesi, acil durum, bina yoklaması, arama haritası. Gerçek ad ve adres görünmesin |

Tam açıklama:

> Kokpit, internet ve hat yokken yakındaki telefonları birbirine bağlar. Mesajın Bluetooth ile telefondan telefona geçerek yakınlarına ulaşır.
>
> İNTERNETSİZ SOHBET
> • Hesap, telefon numarası ve internet gerekmez
> • Özel sohbetler ve gruplar uçtan uca şifrelidir; mesajı taşıyan telefon okuyamaz
> • Alıcı uzaktaysa mesaj, yanından geçen telefonlarla yol alır
>
> ACİL DURUM
> • "İyiyim" veya "Yardım lazım": seçtiğin kişilere konumunla birlikte haber verir
> • Cevap veremezsen telefonun arayanlara işaret verir
> • Bina yoklaması: komşulardan kimden haber alınamadığı tek ekranda
> • Arama haritası: yardım işaretinin duyulduğu yerler, internet olmadan
>
> KOKPİT SUNUCUSU (isteğe bağlı)
> • Kendi Kokpit sunucun varsa sohbet, dosya, not ve görevlerin aynı uygulamada
> • Yönetici için sunucu durumu ve site izleme
>
> Reklam yok, izleme yok, kaynak kodu açık.
>
> ÖNEMLİ: Kokpit 112'nin yerini tutmaz ve deprem erken uyarı sistemi değildir. Hattın varsa önce 112'yi ara. Mesajın ulaşması, yakında uygulamayı kullanan telefon olmasına bağlıdır.

## 6. Uygulama içeriği formları

Cevaplar uygulamanın bugünkü haline göredir; özellik değişince formu da güncelle. Doğruluğundan geliştirici sorumludur.

**Reklam:** yok. **Reklam kimliği:** kullanılmıyor. **Haber, finans, kamu uygulaması:** hayır. **Sağlık:** listede acil durum / ilk yardım seçeneği varsa onu, yoksa "hiçbiri".

**Hedef kitle:** 18 yaş ve üstü. Küçük yaş seçilirse aile kuralları devreye girer.

**İçerik derecelendirme:** iletişim uygulaması. Kullanıcılar mesajlaşır: evet. Konum paylaşılır: evet. Şiddet, cinsellik, kumar: hayır. Engelleme ve bildirme var: evet.

**Uygulama erişimi:** "Bazı özellikler kısıtlı" seç ve şunu yaz:

> The main features (offline chat over Bluetooth, emergency mode) need no account: enter any name and tap "Sunucusuz devam et". They need a second phone nearby with the app. "Kokpit sunucum var" connects to a self-hosted server of the user; the developer runs no public server. The server software is open source: https://github.com/OsmanxCan/kokpit

**Veri güvenliği:**

| Soru | Cevap |
|---|---|
| Veri topluyor veya paylaşıyor mu? | Evet (Google telefondan çıkan her şeyi "toplama" sayar) |
| Aktarımda tamamı şifreli mi? | **Hayır**: açık oda ve yabancılara giden yardım çağrısı şifresizdir |
| Hesap oluşturma | Uygulamada hesap açılmaz; sunucu hesabını o sunucunun yöneticisi açar |
| Silme isteği | Evet, destek@ocbstd.com |

Toplananlar; hepsi isteğe bağlı, amacı "uygulama işlevi":

- Konum: yaklaşık ve kesin (yardım çağrısı, yardım işaretinin yeri)
- Kişisel bilgiler: ad, kullanıcı kimlikleri; sunucuya bağlananlar için e-posta ve telefon (Kişiler)
- Mesajlar: diğer uygulama içi mesajlar (açık oda, Kokpit sohbetleri)
- Fotoğraf ve video, ses, dosya ve belgeler (sadece Kokpit sunucusuna yüklenenler)

Paylaşılan veri: yok. Yardım çağrısı ve mesajlar kullanıcının kendi eylemi veya açık izniyle gider.

**Ön plan hizmeti izinleri** (kısa ekran videosu ister; YouTube'a liste dışı yüklenebilir):

| Tür | Kullanım | Açıklama | Videoda |
|---|---|---|---|
| connectedDevice | Harici cihaza sürekli veri aktarımı | Keeps Bluetooth LE connections to nearby phones to exchange and relay messages without internet while the screen is off. The user turns it on with a switch and sees an ongoing notification. | Yankı anahtarını aç, ikinci telefonun bağlandığını ve mesajın geldiğini göster |
| location | Kullanıcının başlattığı konum paylaşımı | When the user calls for help, their position is attached and updated for the people they chose. | "Depreme hazırlık"ta konum açıklamasını ve iznini, sonra "Yardım lazım"a basmayı göster |

**Tam konum izni (ACCESS_FINE_LOCATION):** "Yakındaki cihazlar", "Otomatik konum etiketleme" ve "Diğer" seç. Neden:

> Kokpit is an offline emergency messaging app. Phones exchange messages over Bluetooth when there is no internet or mobile network, for example after an earthquake.
>
> 1) Call for help (Other). When the user taps "Yardım lazım" (I need help), or does not answer the loud question after an earthquake and has allowed automatic reporting beforehand, the phone's position is attached to the message for the people the user chose. Rescuers and relatives must find one building, or one side of a collapsed building. The app stops measuring once the accuracy is 15 metres or better. Approximate location covers an area of several square kilometres and would be useless for finding a person.
>
> 2) Search map (Automatic geotagging). When the phone of a volunteer hears the Bluetooth distress signal of someone else, it notes where the signal was heard and how strong it was. Combining a few such points shows where to search. Bluetooth reaches only some tens of metres, so approximate location cannot be used here. The points do not contain the volunteer's name or ID, and the feature can be turned off.
>
> 3) Nearby devices. On Android 11 and earlier, the system requires ACCESS_FINE_LOCATION for Bluetooth LE scanning, which is how the app finds phones nearby. On Android 12 and later we use BLUETOOTH_SCAN instead.
>
> Why the location button is not enough: a person who is trapped or unconscious cannot press a button. The position must be available when the automatic call for help is sent, and it is updated while the call is active. The search map collects points while the volunteer is walking with the screen off.
>
> Location is optional. Before the system prompt the app explains what it is used for, and the rest of the app works without it. The app does not request ACCESS_BACKGROUND_LOCATION; it uses a foreground service with a visible notification. No location is sent to the developer, and it is not used for ads or analytics.

**Tacirlik (satıcı) durumu:** uygulama ücretsiz ve gelirsiz olduğu sürece bu uygulama için geçerli değil. Gelir gelirse güncelle.

**Tam ekran bildirim:** temel işlev alarm mı diye sorarsa dürüst cevap ver: çalar saat veya arama uygulaması değil, deprem sonrası yüksek sesli alarm sorusu. Google otomatik izni vermezse uygulama bunu "Depreme hazırlık" ekranında kullanıcıdan ister; başka bir şey bozulmaz.

**Pil kısıtlaması izni** sorulursa: internet olmadan çalıştığı için FCM kullanılamaz; ekran kapalıyken Bluetooth ile mesaj almak ve acil durum uygulamanın temel işlevidir. Reddedilirse izni kaldırıp kullanıcıyı pil ayarlarına yönlendirmek gerekir.

## 7. Kapalı test ve herkese açma

Yeni açılmış kişisel hesapta herkese açmadan önce kapalı testte **en az 12 kişi, 14 gün kesintisiz** katılımcı kalmalı. İç test buna sayılmaz; 12 yerine 15-20 kişi bul, ayrılan olursa süre yanmasın. Süre dolunca Play Console'dan üretim erişimi istenir ve test hakkında sorular cevaplanır.

## 8. GitHub'da APK

Play'in imzaladığı tek parça APK'yi Play Console'dan indir (Sürümler ve paketler > sürüm > İndirilenler > imzalı, evrensel APK). İmza aynı olduğu için GitHub'dan kuran da sonradan Play'den güncelleyebilir. `flutter build apk` çıktısını yayınlama: imzası farklıdır.

```bash
gh release create mobil-v0.9.0 Kokpit.apk --title "Kokpit Mobil 0.9.0" --notes "Deneme sürümü" --latest=false
```

- Etiket `mobil-` ile başlasın; `v` ile başlarsa panel sürümü derlenir.
- **`--latest=false` şart:** panel, güncellemeyi GitHub'daki son sürümden okur. Unutulursa kurulu paneller güncellenemez.

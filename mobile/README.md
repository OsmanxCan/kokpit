# Kokpit Mobil

Kokpit'in telefon uygulaması. Şu an **A, B, C, D, E ve F aşamaları**: Bluetooth ile internetsiz mesajlaşma (Yankı), Kokpit sunucusuyla eşitleme, acil durum, çalışma alanı ve yönetici ekranları, arama haritası, bina yoklaması ve uygulamayı internetsiz verme. Yol haritası [PLAN.md](../PLAN.md) içinde, "2.0".

> Deneme sürümü. Özel sohbetler ve gruplar uçtan uca şifrelidir, **açık oda şifreli değildir**. Gerçek telefonlarda yeterince denenmedi ve bağımsız güvenlik incelemesinden geçmedi; gerçek acil durumda tek başına güvenme. Deprem erken uyarısı değildir ve 112'nin yerini tutmaz.

## Çalıştırma

Flutter 3.38 veya üstü gerekir.

```bash
cd mobile
flutter pub get
flutter run --release          # USB ile bağlı telefona kurar
flutter build apk --release    # kendi telefonun için: build/app/outputs/flutter-apk/app-release.apk
```

Emülatörde Bluetooth olmadığı için gerçek telefon gerekir.

## Kontrol

```bash
flutter analyze && flutter test
cd android && ./gradlew :app:testDebugUnitTest   # ağ çekirdeğinin testleri
```

`gradlew`, ilk `flutter run` veya `flutter build` sırasında oluşur.

## Yapı

| Yer | Ne |
|---|---|
| `lib/` | Ekranlar (Flutter): `kokpit/` sunucu, `yanki/` internetsiz sohbet ve acil durum |
| `android/.../PanelActivity.kt` | Panelin ekranlarını uygulamanın içinde açar; web tarafı `web/src/lib/app.ts` |
| `android/.../yanki/MeshCore.kt` | Mesajların yayılma kuralları; Android'den bağımsız, testli |
| `android/.../yanki/Crypto.kt`, `ChatCore.kt` | Şifreleme, imza; kişiler, gruplar, ulaştı bilgisi. Android'den bağımsız, testli |
| `android/.../yanki/BleTransport.kt` | Bluetooth: yayın, tarama, bağlantı |
| `android/.../yanki/YankiService.kt` | Arka planda çalışan servis, bildirimler |
| `vektorler.json` | Bağımsız bir sürümle üretilmiş örnek paketler; her platform bunları açabilmeli |
| `android/.../yanki/ServerCore.kt`, `ServerApi.kt`, `ServerLink.kt` | Kokpit hesabı: sohbetler, eşitleme, köprü |
| `android/.../yanki/Emergency.kt` | Acil durum kuralları, sarsıntı ve vuruş tanıma. Android'den bağımsız, testli |
| `android/.../yanki/EmergencyControl.kt`, `Device.kt` | Acil durumun telefona bağlanması: sensör, konum, ses, yardım işareti |
| `android/.../yanki/Search.kt`, `QrCode.kt`, `FileServer.kt` | Arama haritasının hesabı, yoklama listesi, karekod, dosya sunucusu. Android'den bağımsız, testli |
| `android/.../ShareApp.kt` | Uygulamayı paylaşma ve Wi-Fi ağı |
| `YAYIN.md`, `imza-olustur.sh`, `magaza/` | Google Play'de yayınlama: adımlar, form cevapları, imza anahtarı, görseller |
| `GIZLILIK.md`, `KULLANIM.md` | Gizlilik metni ve kullanım koşulları; uygulama buraya bağlantı verir |
| `PROTOKOL.md` | Telefonlar arası veri biçimi (iPhone sürümü de buna uyacak) |

## Mesaj gelmiyorsa

Sağ üstteki **Tanılama** ekranını aç, **Kopyala** ile günlüğü al ve sorunu bununla birlikte bildir.

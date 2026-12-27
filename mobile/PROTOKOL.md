# Yankı protokolü (sürüm 1)

Telefonların Bluetooth Low Energy üzerinden konuştuğu dil. Bütün platformlar buna birebir uymalı.

Sayılar büyük uçlu (big-endian), metinler UTF-8.

## Bulma

| | |
|---|---|
| Servis | `6b6f6b70-6974-4d79-8a6e-6b6900000001` |
| RX (yazma, yanıtlı) | `6b6f6b70-6974-4d79-8a6e-6b6900000002` |
| TX (bildirim) | `6b6f6b70-6974-4d79-8a6e-6b6900000003` |

- Yayın paketinde servis kimliği, tarama yanıtında servis verisi olarak 8 baytlık **düğüm kimliği** bulunur. Düğüm kimliği her başlatmada rastgele üretilir; yardım işareti sürerken yeniden başlayan telefon eskisini korur.
- **Yardım işareti:** sahibinin yardıma ihtiyacı varsa servis verisine 2 bayt eklenir: bayraklar (1; bit 0 = yardım) ve pil yüzdesi (1; 255 bilinmiyor). Okuyan, 8 bayttan uzun veriyi kabul etmek zorundadır.
- iPhone servis verisi yayınlayamaz; bu durumda kimlik bağlandıktan sonra `HELLO` ile öğrenilir.
- Kimliği büyük olan hemen bağlanır, küçük olan 20 saniye bekler. İki bağlantı oluşursa kimliği büyük olanın açtığı kalır.
- Bağlanan taraf TX bildirimlerini açınca bağlantı hazırdır. Bağlanan RX'e yazar, diğeri TX ile bildirir.

## Çerçeve

Veri, bağlantının izin verdiği boyda (en az 20, en çok 512 bayt) parçalar halinde sırayla gider. Parça sınırlarının anlamı yoktur.

`tür (1) | uzunluk (2) | içerik (en çok 4096)`

| Tür | Ad | İçerik |
|---|---|---|
| 1 | HELLO | protokol sürümü (1) = 1, düğüm kimliği (8). İlk çerçeve olmak zorunda |
| 2 | HAVE | elimdeki paketlerin kimlikleri, 16'şar bayt |
| 3 | HAVE_END | liste bitti; karşı taraf eksikleri gönderebilir |
| 4 | MESSAGE | bir paket |
| 5 | SHAKE | boş. "Bu telefon şu an sarsılıyor." Sadece komşuya söylenir, iletilmez |

Bilinmeyen tür atlanır. Bozuk çerçevede bağlantı kapatılır.

## Paket

`sürüm (1) = 1 | sekme (1) | kimlik (16) | yazılma zamanı, ms (8) | tür (1) | öncelik (1) | yük (1-4068)`

- **Başlık** (`H`): sekme dışındaki alanlar, aynı sırayla (27 bayt). İmza ve şifreleme bunu korur; `sekme` korunmaz, sadece bilgidir.
- **Tür:** 0 açık, 1 özel, 2 grup. **Öncelik:** 0 sohbet, 1 iyiyim, 2 yardım.

## Kimlik

Her telefonun iki P-256 anahtar çifti vardır: imza ve anlaşma. Açık anahtarlar sıkıştırılmış biçimde 33 bayttır. Eğri üzerinde olmayan nokta reddedilir.

- `anahtarlar = imza (33) | anlaşma (33)`
- Kişi kimliği: `SHA-256(anahtarlar)` ilk 16 bayt.
- Paylaşılan kod: `kokpit:` + anahtarların küçük harfli onaltılık yazımı.
- Güvenlik kodu: iki kişi kimliğe göre sıralanır, `h = SHA-256("yanki1 safety" | anahtarlar₁ | anahtarlar₂)`. 5'er baytlık ilk 6 parçanın 100000'e kalanı, 5 hane.

## İmzalı blok

`anahtarlar (66) | imza uzunluğu (1) | imza | içerik`

İmza: ECDSA P-256 / SHA-256, DER biçimi, şunun üzerine: `"yanki1 sign" | H | muhatap (16) | anahtarlar | içerik`

Muhatap: açıkta 16 sıfır, özelde alıcının kişi kimliği, grupta grup kimliği. Böylece mesaj başka birine veya gruba taşınamaz.

## Yük

AES-256-GCM, 12 baytlık sıfır nonce (her anahtar tek mesajlıktır), ek veri `H`. HKDF-SHA256, 32 bayt, tuz = paket kimliği.

| Tür | Yük |
|---|---|
| Açık | imzalı blok |
| Özel | `E (33) \| GCM(k, imzalı blok)`; `E` tek kullanımlık açık anahtar, `k = HKDF(ECDH(E, alıcının anlaşma anahtarı), bilgi = "yanki1 direct" \| E \| alıcının anlaşma anahtarı)` |
| Grup | `GCM(k, imzalı blok)`; `k = HKDF(grup anahtarı, bilgi = "yanki1 group")` |

## İçerik

`ad` ve `başlık`: uzunluk (1) + 1-60 bayt; denetim ve yön değiştirme karakteri içeremez.

| Tür (1) | İçerik |
|---|---|
| 1 mesaj | ad, metin uzunluğu (2), metin (1-2000) |
| 2 ulaştı | adet (1, en çok 50), paket kimlikleri. Sadece özel |
| 3 grup daveti | grup kimliği (16), grup anahtarı (32), başlık, üye sayısı (1, en çok 25), her üye için anahtarlar (66) ve ad. Sadece özel |
| 4 seni ekledim | ad. Sadece özel |
| 5 iletilen | kullanıcı kimliği (ad gibi), ad, metin uzunluğu (2), metin. Sadece Kokpit sohbetinde ve sadece sunucunun imzasıyla geçerli |
| 6 durum | hal (1: 0 iyi, 1 yardım, 2 cevap vermedi), pil (1; 255 bilinmiyor), kişi sayısı (1; 0 söylenmedi), konum var mı (1), varsa konum (18), düğüm kimliği (8), ad, not uzunluğu (1), not (0-200) |
| 7 düdük çal | boş. Sadece özel; sadece yardım işareti veren telefon uyar |
| 8 duyuldu | düğüm kimliği (8), konum (18), sinyal gücü dBm (1, işaretli). Sadece açık; paketi **her seferinde yeni üretilen** bir anahtar imzalar, duyanın kimliği yazmaz |
| 9 daire | ad, kat ve daire (uzunluk 1 + metin), kişi sayısı (1), not uzunluğu (1), not. Sadece grup |
| 10 yoklama | ad. Sadece grup: "herkes iyi mi?" |
| 11 üye hakkında | ad, üyenin kimliği (16), hal (1: 1 iyi, 0 yardım lazım). Sadece grup |

Konum: enlem × 10⁶ (4, işaretli), boylam × 10⁶ (4, işaretli), doğruluk metre (2), ölçüm zamanı ms (8).

## Kurallar

- Bir kimlik bir telefonda bir kez kabul edilir. Sekme sınırı yoktur; döngüyü bu kural durdurur.
- Yeni paket, gönderen dışındaki bütün bağlı telefonlara iletilir. Karşılaşmada önce yüksek öncelikli, sonra yeni olanlar gider.
- Durum "iyi" ise paketin önceliği 1, diğer hallerde 2 olmalıdır. "Duyuldu" paketinin önceliği 1'dir. Açık odada önceliği 0'dan büyük olan ama bu iki türden birini doğru öncelikle taşımayan paket iletilmez.
- İmzası geçersiz açık paket iletilmez. Şifreli paketi taşıyan telefon doğrulayamaz, olduğu gibi iletir.
- Yazılmasından 72 saat geçen paket iletilmez ve kabul edilmez. 24 saatten fazla ileri tarihli olan kabul edilmez.
- Bir bağlantıdan 10 dakikada 1500'den fazla paket gelirse bağlantı kapatılır.
- "Ulaştı" sadece kişilere gönderilir ve sadece mesajın alıcısından gelirse sayılır.
- Grup daveti, kişilerimizden birinden veya zaten üye olan birinden gelirse kabul edilir. Grup mesajı, yazan üyeyse gösterilir.

## Kokpit sohbetleri

Kokpit sohbeti, anahtarı sunucudan gelen bir gruptur. Sunucunun da bir kimliği vardır (telefon kaydedilirken verilir).

- Telefonda yazılan mesaj: tür 1, telefonun imzasıyla. Alıcı, imza anahtarını sunucunun verdiği listeden kullanıcıya çevirir ve üyeliğe bakar; paketteki ada güvenmez.
- Web'de yazılan mesaj: tür 5, sunucunun imzasıyla. Paket kimliği `SHA-256("yanki1 relay" | sunucunun anahtarları | mesaj numarası)` ilk 16 bayt; her köprü aynı kimliği üretir.
- Eşitleme: `POST /api/mobile/sync` (bkz. `internal/server/mobile_api.go`).

Örnek paketler ve anahtarlar: [vektorler.json](vektorler.json)

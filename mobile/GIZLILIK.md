# Kokpit Mobil Gizlilik Metni

Son güncelleme: 27 Aralık 2026
Geliştirici: Osman Can Bozoğlu. İletişim: destek@ocbstd.com

*An English summary is at the end of this page.*

Kokpit Mobil, internet olmadan yakındaki telefonlarla mesajlaşma, acil durumda haber verme ve isteğe bağlı olarak kendi Kokpit sunucuna bağlanma uygulamasıdır. Reklam, izleme veya istatistik aracı içermez. **Geliştiriciye hiçbir veri gönderilmez.** Kaynak kodu açıktır: https://github.com/OsmanxCan/kokpit

## Telefonunda kalanlar

Adın, kişilerin, grupların, sohbetlerin, ayarların ve şifreleme anahtarların telefonunda durur. Uygulamayı kaldırınca silinir. Telefonun yedeğine alınmaz.

## Yakındaki telefonlara gidenler (Bluetooth)

Yakındaki telefonlar mesajları birbirine taşır. Taşınan bir mesaj en çok 72 saat saklanır.

| Ne | Kim okuyabilir |
|---|---|
| Özel sohbetler ve gruplar: adın, mesajın, varsa daire bilgin | Sadece alıcılar. Uçtan uca şifrelidir; taşıyan telefon okuyamaz |
| Açık oda: adın ve mesajın | Yakındaki Kokpit Mobil kullanan herkes. **Şifresizdir.** Kapalı gelir, sen açarsın |
| Yardım çağrısı: adın, konumun, pilin, kişi sayısı ve notun | Seçtiğin kişiler. "Yakındaki yabancılar da görsün" açıksa yakındaki herkes, **şifresiz** |
| Yardım işareti duyulan yer: konum ve sinyal gücü | Yakındaki herkes. Adın veya kimliğin yazmaz. Sadece depreme hazırlığı açtıysan ve yakında yardım isteyen varsa gönderilir; ayarlardan kapatılır |
| Bluetooth yayını: her açılışta değişen rastgele bir numara; yardım isterken bunun işareti ve pilin | Yakındaki cihazlar |

Bir telefona ulaşmış mesaj geri alınamaz.

## Konum

Konum izni isteğe bağlıdır (Android 11 ve öncesinde Bluetooth taraması için gerekir). Konumun **uygulama kapalıyken veya kullanılmıyorken de** şu işler için kullanılır:

- yardım istediğinde veya önceden izin verdiysen deprem sorusuna cevap vermediğinde haberine eklenir,
- yakınında deprem olup olmadığı telefonda hesaplanır; bunun için hiçbir yere gönderilmez,
- yukarıdaki tabloda yazan yardım işareti yeri için kullanılır.

## Kokpit sunucusu (isteğe bağlı)

Bir Kokpit sunucusuna bağlanırsan kullanıcı adın, telefonunun modeli, Kokpit sohbetlerin, acil durum haberin ve o sunucuda açtığın dosya, fotoğraf, not ve görevler internet üzerinden (HTTPS) **o sunucuya** gider. Sunucuyu geliştirici değil, sana hesap açan kişi veya kurum işletir; oradaki verinin saklanması ve silinmesi için ona başvur. Şifren telefonda saklanmaz.

Deprem kayıtlarını AFAD ve EMSC'den sunucu alır; bu sırada konumun sorulmaz.

## Diğer izinler

- **Yakındaki cihazlar / Bluetooth:** telefonları bulmak ve mesaj taşımak.
- **Bildirim, tam ekran bildirim, alarm sesi, titreşim:** mesajlar ve deprem sonrası soru.
- **Hareket sensörü:** sarsıntı ve vuruş tanıma. Ölçümler kaydedilmez ve gönderilmez.
- **Wi-Fi:** uygulamayı yanındakine verirken kısa süreli yerel ağ açmak.
- **Pil kısıtlamasının kaldırılması:** ekran kapalıyken de mesaj almak.

## Silme

- Sohbetleri tek tek silebilir, sunucu bağlantısını kaldırabilir veya uygulamayı kaldırıp telefondaki her şeyi silebilirsin.
- Sunucudaki veriler için sunucuyu işletene, diğer sorular için destek@ocbstd.com adresine yaz.

## Bildirim (şikâyet)

"Bildir" düğmesi e-posta uygulamanı açar; e-postayı sen gönderirsen içindekiler (kişinin adı, uygulama kimliği, mesajı) ve e-posta adresin geliştiriciye ulaşır ve sadece şikâyeti incelemek için kullanılır.

## Çocuklar

Uygulama çocuklara yönelik değildir.

## Değişiklikler

Bu metin değişirse tarih güncellenir; eski sürümler GitHub geçmişinde görülür.

---

## English summary

Kokpit Mobil lets phones exchange messages over Bluetooth without internet, report how you are after an earthquake, and optionally connect to a Kokpit server run by you or your organisation. There are no ads, analytics or trackers, and **nothing is sent to the developer**.

- Private chats and groups are end-to-end encrypted. The open room (off by default) and calls for help shared with strangers nearby are **not** encrypted.
- Location is optional and is used **even when the app is closed or not in use**: it is attached to a call for help, compared on the device with recent earthquakes, and, anonymously, shared with phones nearby when your phone hears someone else's distress signal.
- If you connect to a Kokpit server, your account name, phone model, server chats and the files you open there are sent to that server over HTTPS. Its operator is responsible for that data.
- Uninstalling the app deletes everything stored on the phone. Contact: destek@ocbstd.com

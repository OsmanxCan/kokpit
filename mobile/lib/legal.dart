import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'yanki/common.dart';

/// Contact for users, reports and the store page.
const supportEmail = 'destek@ocbstd.com';

const _docs = 'https://github.com/OsmanxCan/kokpit/blob/main/mobile';
const termsUrl = '$_docs/KULLANIM.md';
const privacyUrl = '$_docs/GIZLILIK.md';

const _channel = MethodChannel('kokpit/yanki');

Future<void> openUrl(String url) => _channel.invokeMethod('openUrl', url);

/// Opens the mail app with a report. Nothing is sent before the user sends it:
/// there is no server that could see the messages of phones.
Future<void> report({required String who, String message = ''}) =>
    _channel.invokeMethod('mail', {
      'to': supportEmail,
      'subject': 'Kokpit Mobil: şikâyet',
      'body': 'Kişi: $who\n'
          '${message.isEmpty ? '' : 'Mesaj: $message\n'}'
          '\nNe oldu?\n',
    });

/// What may not be written where strangers read it.
const rules = 'Hakaret, tehdit, taciz, nefret, cinsel içerik, çocukların '
    'istismarı, yasa dışı işler ve yalan afet ihbarı yasaktır. Rahatsız eden '
    'birini mesajına basılı tutarak engelleyebilir ve bildirebilirsin.';

/// Shown where someone starts to use the app; going on accepts it.
class LegalLine extends StatelessWidget {
  const LegalLine({super.key});

  @override
  Widget build(BuildContext context) => Column(
        children: [
          Text(
            'Devam ederek kullanım koşullarını ve gizlilik metnini kabul '
            'edersin.',
            textAlign: TextAlign.center,
            style: Theme.of(context).textTheme.bodySmall,
          ),
          const LegalLinks(),
        ],
      );
}

class LegalLinks extends StatelessWidget {
  const LegalLinks({super.key});

  @override
  Widget build(BuildContext context) => Wrap(
        alignment: WrapAlignment.center,
        children: [
          TextButton(
            onPressed: () => attempt(context, () => openUrl(termsUrl)),
            child: const Text('Kullanım koşulları'),
          ),
          TextButton(
            onPressed: () => attempt(context, () => openUrl(privacyUrl)),
            child: const Text('Gizlilik'),
          ),
        ],
      );
}

/// Must come before Android's own question: what the position is used for,
/// also while the app is closed.
/// [forScan]: old Android versions also need it to find phones nearby.
Future<bool> explainLocation(BuildContext context, {bool forScan = false}) =>
    confirm(
      context,
      title: 'Konumun nerede kullanılır?',
      text: '${forScan ? 'Bu Android sürümünde yakındaki telefonları '
              'Bluetooth ile bulmak için konum izni gerekiyor. ' : ''}'
          'Kokpit, uygulama kapalıyken veya kullanılmıyorken de konumunu '
          'kullanır:\n\n'
          '• Yardım istediğinde veya depremden sonra cevap vermediğinde '
          'konumunu, seçtiğin kişilere ve ayarda açıksa yakındaki Kokpit '
          'Mobil kullananlara gönderir.\n'
          '• Yakınında deprem olup olmadığını telefonda hesaplar.\n'
          '• Yardım işareti veren bir telefonu duyarsa, duyduğu yeri adsız '
          'olarak yakındakilere bildirir (ayarlardan kapatılır).\n\n'
          'Bunların dışında konumun telefondan çıkmaz; reklam için '
          'kullanılmaz.',
      button: 'Devam et',
    );

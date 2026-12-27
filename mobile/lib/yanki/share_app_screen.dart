import 'dart:async';

import 'package:flutter/material.dart';

import 'common.dart';
import 'qr_view.dart';
import 'search_api.dart';

/// Gives this app to a phone nearby, without internet.
class ShareAppScreen extends StatefulWidget {
  const ShareAppScreen({super.key, required this.api});

  final SearchApi api;

  @override
  State<ShareAppScreen> createState() => _ShareAppScreenState();
}

class _ShareAppScreenState extends State<ShareAppScreen> {
  Timer? _timer;
  Hotspot? _hotspot;
  int _finished = 0;
  bool _busy = false;

  @override
  void dispose() {
    _timer?.cancel();
    if (_hotspot != null) unawaited(widget.api.stopHotspot());
    super.dispose();
  }

  Future<void> _start() async {
    setState(() => _busy = true);
    await attempt(context, () async {
      final hotspot = await widget.api.startHotspot();
      if (!mounted) {
        await widget.api.stopHotspot();
        return;
      }
      setState(() {
        _hotspot = hotspot;
        _finished = 0;
      });
      _timer = Timer.periodic(const Duration(seconds: 2), (_) => _check());
    });
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _check() async {
    final state = await widget.api.hotspot();
    if (!mounted || _hotspot == null) return;
    if (state.open) {
      if (state.finished != _finished) {
        setState(() => _finished = state.finished);
      }
    } else {
      // Android or the time limit closed it.
      _timer?.cancel();
      setState(() => _hotspot = null);
    }
  }

  Future<void> _stop() async {
    _timer?.cancel();
    await widget.api.stopHotspot();
    if (mounted) setState(() => _hotspot = null);
  }

  @override
  Widget build(BuildContext context) {
    final hotspot = _hotspot;
    final title = Theme.of(context).textTheme.titleMedium;
    return Scaffold(
      appBar: AppBar(title: const Text('Uygulamayı yakındakine ver')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            const Text(
              'Karşıdaki telefonda Kokpit yoksa buradan internetsiz '
              'verebilirsin. Sadece Android telefonlar kurabilir.',
            ),
            const SizedBox(height: 24),
            Text('Paylaş', style: title),
            const SizedBox(height: 4),
            const Text(
              'Android\'in kendi paylaşımı. "Quick Share" veya "Bluetooth" '
              'seç. En kolayı budur.',
            ),
            const SizedBox(height: 8),
            FilledButton.icon(
              icon: const Icon(Icons.share_outlined),
              label: const Text('Paylaş'),
              onPressed: () => attempt(context, widget.api.shareApp),
            ),
            const SizedBox(height: 32),
            Text('Karekodla', style: title),
            const SizedBox(height: 4),
            const Text(
              'Paylaşım çalışmazsa: telefonun kendi Wi-Fi ağını açar, '
              'karşıdaki kamerasıyla bağlanıp indirir.',
            ),
            const SizedBox(height: 8),
            if (hotspot == null)
              FilledButton.tonalIcon(
                icon: const Icon(Icons.qr_code_2),
                label: Text(_busy ? 'Açılıyor…' : 'Wi-Fi ağını aç'),
                onPressed: _busy ? null : _start,
              )
            else ...[
              const SizedBox(height: 8),
              Text('1. Bu ağa bağlansın', style: title),
              const SizedBox(height: 8),
              Center(
                child: QrView(
                  api: widget.api,
                  text: hotspot.join,
                  label: 'Wi-Fi ağına bağlanma karekodu',
                ),
              ),
              const SizedBox(height: 8),
              SelectableText(
                'Ağ: ${hotspot.ssid}\nŞifre: ${hotspot.password}',
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 8),
              const Text(
                'Telefon "internet yok" derse bağlı kalmayı seçsin; '
                'olmazsa mobil veriyi kapatsın.',
              ),
              const SizedBox(height: 24),
              Text('2. Bu sayfayı açıp indirsin', style: title),
              const SizedBox(height: 8),
              Center(
                child: QrView(
                  api: widget.api,
                  text: hotspot.url,
                  label: 'İndirme sayfası karekodu',
                ),
              ),
              const SizedBox(height: 8),
              SelectableText(hotspot.url, textAlign: TextAlign.center),
              const SizedBox(height: 16),
              if (_finished > 0)
                Text('$_finished telefon indirdi', textAlign: TextAlign.center),
              OutlinedButton(
                onPressed: _stop,
                child: const Text('Bitti, ağı kapat'),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

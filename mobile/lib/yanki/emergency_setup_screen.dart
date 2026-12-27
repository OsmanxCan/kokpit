import 'dart:async';

import 'package:flutter/material.dart';

import '../legal.dart';
import 'common.dart';
import 'emergency_api.dart';
import 'yanki_api.dart';

/// Prepares the phone for an earthquake: permissions, consent, who is told.
class EmergencySetupScreen extends StatefulWidget {
  const EmergencySetupScreen({
    super.key,
    required this.api,
    required this.emergency,
  });

  final YankiApi api;
  final EmergencyApi emergency;

  @override
  State<EmergencySetupScreen> createState() => _EmergencySetupScreenState();
}

class _EmergencySetupScreenState extends State<EmergencySetupScreen>
    with WidgetsBindingObserver {
  Emergency? _state;
  YankiStatus? _status;
  List<Chat> _chats = const [];

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(_load());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) unawaited(_load());
  }

  Future<void> _load() async {
    final state = await widget.emergency.state();
    final status = await widget.api.status();
    final chats = await widget.api.chats();
    if (mounted) {
      setState(() {
        _state = state;
        _status = status;
        _chats = [
          for (final c in chats)
            if (c.kind != ChatKind.open && c.kind != ChatKind.request) c,
        ];
      });
    }
  }

  Future<void> _do(Future<void> Function() action) async {
    await attempt(context, action);
    await _load();
  }

  Future<void> _location() async {
    if (!await explainLocation(context) || !mounted) return;
    if (await widget.emergency.requestLocation()) {
      await _load();
    } else if (mounted) {
      // Android asks only twice; afterwards only its settings help.
      await attempt(context, widget.api.openAppSettings);
    }
  }

  Future<void> _tell(Chat chat, bool on) {
    final untold = {..._state!.untold};
    if (on) {
      untold.remove(chat.id);
    } else {
      untold.add(chat.id);
    }
    return _do(() => widget.emergency.set(untold: untold.toList()));
  }

  @override
  Widget build(BuildContext context) {
    final state = _state;
    final status = _status;
    if (state == null || status == null) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    final title = Theme.of(context).textTheme.titleMedium;
    return Scaffold(
      appBar: AppBar(title: const Text('Depreme hazırlık')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.only(bottom: 32),
          children: [
            SwitchListTile(
              title: const Text('Depremden sonra bana sor'),
              subtitle: const Text(
                'Yakınında deprem kaydedilince veya çevredeki üç telefon aynı '
                'anda sarsılınca telefon yüksek sesle "İyi misin?" diye sorar. '
                'Sarsıntıyı sadece şarjdayken dinler.',
              ),
              value: state.ready,
              onChanged: (on) => _do(() => widget.emergency.set(ready: on)),
            ),
            SwitchListTile(
              title: const Text('Cevap vermezsem haber ver'),
              subtitle: const Text(
                'Üç dakika içinde cevap vermezsen aşağıda seçtiklerine '
                'son konumunla birlikte cevap vermediğin bildirilir.',
              ),
              value: state.ready && state.autoReport,
              onChanged: state.ready
                  ? (on) => _do(() => widget.emergency.set(autoReport: on))
                  : null,
            ),
            SwitchListTile(
              title: const Text('Yakındaki yabancılar da görsün'),
              subtitle: const Text(
                'Yardım çağrın, adın ve konumun çevredeki Kokpit Mobil '
                'kullanan herkese şifresiz gider. Enkazda ilk ulaşan çoğu '
                'zaman tanımadığın biridir.',
              ),
              value: state.tellNearby,
              onChanged: (on) =>
                  _do(() => widget.emergency.set(tellNearby: on)),
            ),
            SwitchListTile(
              title: const Text('Arama haritasına yardım et'),
              subtitle: const Text(
                'Yardım işareti veren bir telefonun yanından geçersen '
                'telefonun, işareti duyduğu yeri çevredekilere adsız olarak '
                'bildirir. Arayanlar böylece nereye bakacağını bilir. '
                'Yakında yardım isteyen yoksa hiçbir şey gönderilmez.',
              ),
              value: state.ready && state.mapping,
              onChanged: state.ready
                  ? (on) => _do(() => widget.emergency.set(mapping: on))
                  : null,
            ),
            const Divider(),
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
              child: Text('Telefonun durumu', style: title),
            ),
            _Check(
              ok: status.running,
              text: 'Yankı açık',
              fix: 'Ana ekrandaki anahtarla aç',
            ),
            _Check(
              ok: state.location,
              text: 'Konum izni',
              fix: 'Yardım çağrında ve arama haritasında kullanılır; deprem uzaklığı '
                  'telefonda hesaplanır, sunucuya konum gitmez',
              onTap: _location,
            ),
            _Check(
              ok: state.fullScreen,
              text: 'Kilit ekranının üstünde açılma',
              fix: 'İzin ver',
              onTap: () => _do(widget.emergency.openFullScreenSettings),
            ),
            _Check(
              ok: status.batteryIgnored,
              text: 'Ekran kapalıyken çalışma',
              fix: 'Pil kısıtlamasını kaldır',
              onTap: () => _do(widget.api.ignoreBattery),
            ),
            _Check(
              ok: status.account != null,
              text: 'Deprem kayıtları (AFAD)',
              fix: 'Kokpit sunucusu bağlı değil. Sadece çevredeki telefonların '
                  'sarsıntısı ve elle bildirme çalışır',
            ),
            const Divider(),
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
              child: Text('Kime haber verilsin?', style: title),
            ),
            if (_chats.isEmpty)
              const Padding(
                padding: EdgeInsets.all(16),
                child: Text(
                  'Henüz kişi yok. Kişiler ekranından yakınlarını ekle; yeni '
                  'eklenenler kendiliğinden seçili gelir.',
                ),
              ),
            for (final chat in _chats)
              CheckboxListTile(
                title: Text(chat.title),
                subtitle: Text(switch (chat.kind) {
                  ChatKind.server => 'Kokpit sohbeti',
                  ChatKind.group => 'Grup',
                  _ => 'Kişi',
                }),
                value: !state.untold.contains(chat.id),
                onChanged: (on) => _tell(chat, on ?? false),
              ),
          ],
        ),
      ),
    );
  }
}

class _Check extends StatelessWidget {
  const _Check({
    required this.ok,
    required this.text,
    required this.fix,
    this.onTap,
  });

  final bool ok;
  final String text;
  final String fix;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) => ListTile(
        leading: Icon(
          ok ? Icons.check_circle_outline : Icons.error_outline,
          color: ok ? null : Theme.of(context).colorScheme.error,
        ),
        title: Text(text),
        subtitle: ok ? null : Text(fix),
        onTap: ok ? null : onTap,
      );
}

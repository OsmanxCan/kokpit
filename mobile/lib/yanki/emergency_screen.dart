import 'dart:async';

import 'package:flutter/material.dart';

import 'common.dart';
import 'emergency_api.dart';
import 'emergency_setup_screen.dart';
import 'finder_screen.dart';
import 'roll_call_screen.dart';
import 'search_api.dart';
import 'search_map_screen.dart';
import 'yanki_api.dart';

/// "I'm fine" and "I need help", the question after an earthquake, and how the
/// others are.
class EmergencyScreen extends StatefulWidget {
  const EmergencyScreen({
    super.key,
    required this.api,
    required this.emergency,
    required this.events,
    this.locked = false,
    this.search,
  });

  final YankiApi api;
  final EmergencyApi emergency;
  final Stream<String> events;

  final SearchApi? search;

  /// Shown over the lock screen: only what belongs to the emergency.
  final bool locked;

  @override
  State<EmergencyScreen> createState() => _EmergencyScreenState();
}

class _EmergencyScreenState extends State<EmergencyScreen> {
  StreamSubscription<String>? _subscription;
  Timer? _clock;
  Emergency? _state;
  List<PersonReport> _reports = const [];
  late final SearchApi _search = widget.search ?? SearchApi();

  @override
  void initState() {
    super.initState();
    _subscription = widget.events.listen((event) {
      if (event == 'emergency') unawaited(_load());
    });
    // For the countdown and the times in the list.
    _clock = Timer.periodic(const Duration(seconds: 1), (timer) {
      if (!mounted) return;
      if (_state?.state == EmergencyState.asking) setState(() {});
      if (timer.tick % 10 == 0) unawaited(_load());
    });
    unawaited(_load());
  }

  @override
  void dispose() {
    _clock?.cancel();
    unawaited(_subscription?.cancel());
    super.dispose();
  }

  Future<void> _load() async {
    final state = await widget.emergency.state();
    final reports = await widget.emergency.reports();
    // Those who need help first.
    reports.sort((a, b) {
      final urgent = (b.condition != Condition.ok ? 1 : 0) -
          (a.condition != Condition.ok ? 1 : 0);
      return urgent != 0 ? urgent : b.at.compareTo(a.at);
    });
    if (mounted) {
      setState(() {
        _state = state;
        _reports = reports;
      });
    }
  }

  Future<void> _do(Future<void> Function() action) async {
    await attempt(context, action);
    await _load();
  }

  /// Outside an emergency a wrong tap must not alarm everybody.
  Future<void> _report({required bool help}) async {
    final answer = await showDialog<({int people, String note})>(
      context: context,
      builder: (_) => _ReportDialog(help: help),
    );
    if (answer == null || !mounted) return;
    await _do(
      () => help
          ? widget.emergency.help(people: answer.people, note: answer.note)
          : widget.emergency.fine(people: answer.people, note: answer.note),
    );
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Gönderildi, yolda')),
      );
    }
  }

  Future<void> _open(Widget screen) async {
    await Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => screen));
    await _load();
  }

  Future<void> _drill() async {
    final go = await confirm(
      context,
      title: 'Tatbikat',
      text: 'Telefon gerçek bir depremde yapacağını yapar: yüksek sesle çalar '
          've iyi misin diye sorar. Kimseye haber gitmez.',
      button: 'Başlat',
    );
    if (go) await _do(widget.emergency.drill);
  }

  @override
  Widget build(BuildContext context) {
    final state = _state;
    if (state == null) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (state.state == EmergencyState.asking) return _question(state);
    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: !widget.locked,
        title: Text(state.drill ? 'Acil durum (tatbikat)' : 'Acil durum'),
        actions: [
          if (!widget.locked)
            IconButton(
              tooltip: 'Acil durum ayarları',
              icon: const Icon(Icons.tune),
              onPressed: () => _open(
                EmergencySetupScreen(
                  api: widget.api,
                  emergency: widget.emergency,
                ),
              ),
            ),
        ],
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
          children: [
            if (state.active) _signalling(state) else ..._idle(state),
            const SizedBox(height: 16),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                FilledButton.tonalIcon(
                  icon: const Icon(Icons.call),
                  label: const Text("112'yi ara"),
                  onPressed: () => _do(widget.emergency.dial),
                ),
                OutlinedButton.icon(
                  icon: const Icon(Icons.campaign_outlined),
                  label: const Text('Düdük çal'),
                  onPressed: () =>
                      _do(() => widget.emergency.whistle(on: true)),
                ),
                OutlinedButton.icon(
                  icon: const Icon(Icons.volume_off_outlined),
                  label: const Text('Sustur'),
                  onPressed: () =>
                      _do(() => widget.emergency.whistle(on: false)),
                ),
                if (!widget.locked && !state.active) ...[
                  OutlinedButton.icon(
                    icon: const Icon(Icons.radar),
                    label: const Text('Çevreyi tara'),
                    onPressed: () =>
                        _open(FinderScreen(emergency: widget.emergency)),
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.travel_explore),
                    label: const Text('Arama haritası'),
                    onPressed: () => _open(
                      SearchMapScreen(
                        api: _search,
                        emergency: widget.emergency,
                      ),
                    ),
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.apartment),
                    label: const Text('Bina yoklaması'),
                    onPressed: () => _open(
                      RollCallsScreen(
                        yanki: widget.api,
                        api: _search,
                        events: widget.events,
                      ),
                    ),
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.school_outlined),
                    label: const Text('Tatbikat'),
                    onPressed: _drill,
                  ),
                ],
              ],
            ),
            if (!widget.locked) ..._people(),
          ],
        ),
      ),
    );
  }

  /// Full screen, with buttons that shaking hands can hit.
  Widget _question(Emergency state) {
    final left = state.left(DateTime.now());
    final seconds = (left.inSeconds % 60).toString().padLeft(2, '0');
    final time = '${left.inMinutes}:$seconds';
    final after = state.drill
        ? 'Tatbikat $time sonra kendiliğinden biter.'
        : state.autoReport
            ? 'Cevap vermezsen $time sonra yakınlarına cevap vermediğin haber '
                'verilecek.'
            : 'Cevap vermezsen $time sonra telefon arayanlar için işaret '
                'vermeye başlayacak.';
    return PopScope(
      canPop: false,
      // Very large text would push the buttons off a small screen.
      child: MediaQuery.withClampedTextScaling(
        maxScaleFactor: 1.3,
        child: Scaffold(
          body: SafeArea(
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    'İyi misin?',
                    textAlign: TextAlign.center,
                    style: Theme.of(context).textTheme.displaySmall,
                  ),
                  const SizedBox(height: 8),
                  Text(state.reason, textAlign: TextAlign.center),
                  const SizedBox(height: 16),
                  Expanded(
                    child: _BigButton(
                      text: 'İyiyim',
                      icon: Icons.check_circle_outline,
                      color: _green,
                      onPressed: () => _do(widget.emergency.fine),
                    ),
                  ),
                  const SizedBox(height: 16),
                  Expanded(
                    child: _BigButton(
                      text: 'Yardım lazım',
                      icon: Icons.sos,
                      color: _red,
                      onPressed: () => _do(widget.emergency.help),
                    ),
                  ),
                  const SizedBox(height: 16),
                  Text(after, textAlign: TextAlign.center),
                  const SizedBox(height: 4),
                  const Text(
                    'Ekrana uzanamıyorsan telefona veya yanına üç kez vur, '
                    'bekle, üç kez daha vur.',
                    textAlign: TextAlign.center,
                  ),
                  TextButton(
                    onPressed: () => _do(widget.emergency.dismiss),
                    child: const Text('Yanlış alarm, kimseye haber verme'),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  List<Widget> _idle(Emergency state) => [
        Row(
          children: [
            Expanded(
              child: SizedBox(
                height: 120,
                child: _BigButton(
                  text: 'İyiyim',
                  icon: Icons.check_circle_outline,
                  color: _green,
                  onPressed: () => _report(help: false),
                ),
              ),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: SizedBox(
                height: 120,
                child: _BigButton(
                  text: 'Yardım lazım',
                  icon: Icons.sos,
                  color: _red,
                  onPressed: () => _report(help: true),
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 12),
        const Text(
          "Yakınlarına konumunla birlikte haber verir. Hattın varsa önce 112'yi "
          "ara: bu uygulama 112'nin yerini tutmaz ve deprem erken uyarısı "
          'değildir.',
        ),
        if (!state.ready) ...[
          const SizedBox(height: 12),
          Card(
            margin: EdgeInsets.zero,
            child: ListTile(
              leading: const Icon(Icons.shield_outlined),
              title: const Text('Depreme hazırla'),
              subtitle: const Text(
                'Telefon depremden sonra iyi misin diye kendisi sorsun',
              ),
              onTap: () => _open(
                EmergencySetupScreen(
                  api: widget.api,
                  emergency: widget.emergency,
                ),
              ),
            ),
          ),
        ],
      ];

  Widget _signalling(Emergency state) => Card(
        margin: EdgeInsets.zero,
        color: Theme.of(context).colorScheme.errorContainer,
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                state.drill
                    ? 'Tatbikat: şimdi yardım işareti gönderilirdi'
                    : 'Yardım işareti gönderiliyor',
                style: Theme.of(context).textTheme.titleLarge,
              ),
              const SizedBox(height: 8),
              Text(
                state.placeAt == null
                    ? 'Konumun bilinmiyor; arayanlar Bluetooth sinyalinden '
                        'yaklaşabilir.'
                    : 'Konumun ±${state.accuracyM} m doğrulukla biliniyor.',
              ),
              const SizedBox(height: 8),
              const Text(
                'Pilini koru: ekranı kapat, uygulama arka planda sürer. '
                'Bağırarak yorulma; ses duyunca düdük çal veya sert bir şeye '
                'vur. Ağzını bir bezle ört.',
              ),
              const SizedBox(height: 16),
              FilledButton(
                style: FilledButton.styleFrom(
                  backgroundColor: _green,
                  foregroundColor: Colors.white,
                  minimumSize: const Size.fromHeight(56),
                ),
                onPressed: () => _do(widget.emergency.fine),
                child: const Text('Artık iyiyim'),
              ),
              const SizedBox(height: 8),
              OutlinedButton(
                onPressed: () => _report(help: true),
                child: const Text('Kaç kişiyiz, ne lazım: ekle'),
              ),
            ],
          ),
        ),
      );

  List<Widget> _people() => [
        const SizedBox(height: 24),
        Text('Kim nasıl?', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 4),
        if (_reports.isEmpty)
          const Text('Son 72 saatte haber veren olmadı.')
        else
          for (final r in _reports)
            _ReportTile(
              report: r,
              onTap: () => _open(
                FinderScreen(emergency: widget.emergency, person: r),
              ),
            ),
      ];
}

const _green = Color(0xFF1B7A43);
const _red = Color(0xFFB3261E);

class _BigButton extends StatelessWidget {
  const _BigButton({
    required this.text,
    required this.icon,
    required this.color,
    required this.onPressed,
  });

  final String text;
  final IconData icon;
  final Color color;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) => FilledButton(
        style: FilledButton.styleFrom(
          backgroundColor: color,
          foregroundColor: Colors.white,
          padding: const EdgeInsets.all(8),
          shape:
              RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
        ),
        onPressed: onPressed,
        child: FittedBox(
          fit: BoxFit.scaleDown,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(icon, size: 44),
              const SizedBox(height: 6),
              Text(text, style: const TextStyle(fontSize: 22)),
            ],
          ),
        ),
      );
}

class _ReportTile extends StatelessWidget {
  const _ReportTile({required this.report, required this.onTap});

  final PersonReport report;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final r = report;
    final urgent = r.condition != Condition.ok;
    return ListTile(
      contentPadding: EdgeInsets.zero,
      leading: Icon(
        urgent ? Icons.sos : Icons.check_circle_outline,
        color: urgent ? Theme.of(context).colorScheme.error : _green,
      ),
      title: Text(r.known ? r.name : '${r.name} #${r.shortCode}'),
      subtitle: Text(
        [
          '${r.condition.text}, ${r.details(DateTime.now())}',
          if (r.note.isNotEmpty) r.note,
          if (r.where.isNotEmpty) r.where,
        ].join('\n'),
      ),
      trailing: r.near
          ? const Tooltip(
              message: 'Telefonu yakında',
              child: Icon(Icons.bluetooth_searching),
            )
          : const Icon(Icons.chevron_right),
      onTap: onTap,
    );
  }
}

class _ReportDialog extends StatefulWidget {
  const _ReportDialog({required this.help});

  final bool help;

  @override
  State<_ReportDialog> createState() => _ReportDialogState();
}

class _ReportDialogState extends State<_ReportDialog> {
  final _note = TextEditingController();
  int _people = 1;

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        scrollable: true,
        title: Text(widget.help ? 'Yardım lazım' : 'İyiyim'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                const Expanded(child: Text('Kaç kişisiniz?')),
                IconButton(
                  tooltip: 'Azalt',
                  icon: const Icon(Icons.remove),
                  onPressed:
                      _people > 1 ? () => setState(() => _people--) : null,
                ),
                Text('$_people'),
                IconButton(
                  tooltip: 'Artır',
                  icon: const Icon(Icons.add),
                  onPressed:
                      _people < 200 ? () => setState(() => _people++) : null,
                ),
              ],
            ),
            TextField(
              controller: _note,
              maxLength: 90,
              decoration: InputDecoration(
                labelText: 'Not (isteğe bağlı)',
                hintText: widget.help ? '3. kat, bacağım sıkıştı' : null,
              ),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Vazgeç'),
          ),
          FilledButton(
            style: widget.help
                ? FilledButton.styleFrom(
                    backgroundColor: _red,
                    foregroundColor: Colors.white,
                  )
                : null,
            onPressed: () => Navigator.of(context)
                .pop((people: _people, note: _note.text.trim())),
            child: const Text('Haber ver'),
          ),
        ],
      );
}

import 'dart:async';

import 'package:flutter/material.dart';

import 'common.dart';
import 'emergency_api.dart';
import 'yanki_api.dart';

/// Searching by Bluetooth: how strongly a phone is heard. With [person] only
/// their phone, otherwise everyone who signals for help.
class FinderScreen extends StatefulWidget {
  const FinderScreen({super.key, required this.emergency, this.person});

  final EmergencyApi emergency;
  final PersonReport? person;

  @override
  State<FinderScreen> createState() => _FinderScreenState();
}

class _FinderScreenState extends State<FinderScreen> {
  Timer? _timer;
  List<Signal> _signals = const [];
  Map<String, PersonReport> _owners = const {};
  bool _busy = false;

  /// Strength a few seconds ago, for "closer" and "farther".
  final _history = <double>[];

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(const Duration(seconds: 1), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    if (_busy) return;
    _busy = true;
    final signals = await widget.emergency.signals();
    final reports = await widget.emergency.reports();
    _busy = false;
    if (!mounted) return;
    setState(() {
      _signals = signals..sort((a, b) => b.rssi.compareTo(a.rssi));
      _owners = {for (final r in reports) r.beacon: r};
      final s = _target;
      if (s == null) {
        _history.clear();
      } else {
        _history.add(s.strength);
        if (_history.length > 6) _history.removeAt(0);
      }
    });
  }

  /// The latest report counts: after a restart their phone has a new id.
  PersonReport? get _person {
    final id = widget.person?.id;
    if (id == null) return null;
    for (final r in _owners.values) {
      if (r.id == id) return r;
    }
    return widget.person;
  }

  Signal? get _target {
    final beacon = _person?.beacon;
    for (final s in _signals) {
      if (s.node == beacon && s.age < const Duration(seconds: 15)) return s;
    }
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final person = _person;
    return Scaffold(
      appBar: AppBar(title: Text(person?.name ?? 'Çevreyi tara')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: person == null ? _everyone() : _one(person),
        ),
      ),
    );
  }

  List<Widget> _everyone() {
    final calling = [for (final s in _signals) if (s.help) s];
    return [
      const Text(
        'Yakında yardım işareti veren telefonlar. Yavaş yürü ve her birkaç '
        'adımda bir dur; beton ve metal sinyali zayıflatır.',
      ),
      const SizedBox(height: 16),
      if (calling.isEmpty)
        const Text('Şu an yardım işareti duyulmuyor. Taranıyor…')
      else
        for (final s in calling)
          Padding(
            padding: const EdgeInsets.only(bottom: 16),
            child: _SignalBar(
              title: _owners[s.node]?.name ?? 'Bilinmeyen telefon',
              signal: s,
            ),
          ),
    ];
  }

  List<Widget> _one(PersonReport r) {
    final signal = _target;
    final where = r.where;
    return [
      Text(
        r.condition.text,
        style: Theme.of(context).textTheme.titleLarge,
      ),
      Text(r.details(DateTime.now())),
      if (r.note.isNotEmpty) ...[
        const SizedBox(height: 8),
        Text(r.note, style: Theme.of(context).textTheme.bodyLarge),
      ],
      const SizedBox(height: 16),
      if (where.isNotEmpty) Text(where),
      if (r.latitude != null) ...[
        if (r.placeAt != null)
          Text(
            'Konum ${YankiMessage.duration(DateTime.now().difference(r.placeAt!))} '
            'önce ölçüldü',
          ),
        const SizedBox(height: 8),
        OutlinedButton.icon(
          icon: const Icon(Icons.map_outlined),
          label: const Text('Haritada aç'),
          onPressed: () => attempt(
            context,
            () => widget.emergency.openMap(r.latitude!, r.longitude!),
          ),
        ),
      ] else
        const Text('Konumu bilinmiyor'),
      const SizedBox(height: 24),
      if (signal == null)
        const Text(
          'Telefonunun sinyali duyulmuyor. Bluetooth açık alanda 30-100 m, '
          'enkaz altında birkaç metre çeker. Taranıyor…',
        )
      else ...[
        _SignalBar(title: _trend(), signal: signal),
        const SizedBox(height: 8),
        const Text(
          'Yavaş yürü, birkaç adımda bir dur. Sinyalin en güçlü olduğu yer en '
          'yakın yerdir; yön göstermez.',
        ),
      ],
      const SizedBox(height: 16),
      if (r.condition != Condition.ok)
        FilledButton.icon(
          icon: const Icon(Icons.campaign_outlined),
          label: const Text('Telefonuna düdük çaldır'),
          onPressed: () async {
            final sent = await attempt(
              context,
              () => widget.emergency.ring(r.id),
            );
            if (sent && mounted) {
              ScaffoldMessenger.of(context).showSnackBar(
                const SnackBar(
                  content: Text('İstendi. Telefona ulaşırsa 10 saniye çalar.'),
                ),
              );
            }
          },
        ),
      TextButton(
        onPressed: () async {
          final navigator = Navigator.of(context);
          if (await attempt(context, () => widget.emergency.forget(r.id))) {
            navigator.pop();
          }
        },
        child: const Text('Listeden kaldır'),
      ),
    ];
  }

  String _trend() {
    if (_history.length < 6) return 'Sinyal var';
    final change = (_history[5] + _history[4]) - (_history[0] + _history[1]);
    if (change > 0.16) return 'Yaklaşıyorsun';
    if (change < -0.16) return 'Uzaklaşıyorsun';
    return 'Sinyal var';
  }
}

class _SignalBar extends StatelessWidget {
  const _SignalBar({required this.title, required this.signal});

  final String title;
  final Signal signal;

  @override
  Widget build(BuildContext context) => Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(title, style: Theme.of(context).textTheme.titleMedium),
          const SizedBox(height: 6),
          ClipRRect(
            borderRadius: BorderRadius.circular(8),
            child: LinearProgressIndicator(
              value: signal.strength,
              minHeight: 20,
            ),
          ),
          const SizedBox(height: 4),
          Text(
            [
              '${signal.rssi} dBm',
              if (signal.battery != null) 'pil yaklaşık %${signal.battery}',
              if (signal.age.inSeconds > 4)
                '${signal.age.inSeconds} sn önce duyuldu',
            ].join(', '),
          ),
        ],
      );
}

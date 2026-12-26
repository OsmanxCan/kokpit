import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'yanki_api.dart';

/// What the radio is doing, with a log that can be copied into a bug report.
class DiagnosticsScreen extends StatefulWidget {
  const DiagnosticsScreen({super.key, required this.api});

  final YankiApi api;

  @override
  State<DiagnosticsScreen> createState() => _DiagnosticsScreenState();
}

class _DiagnosticsScreenState extends State<DiagnosticsScreen> {
  Timer? _timer;
  YankiStatus? _status;
  List<String> _log = const [];

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(const Duration(seconds: 2), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    final status = await widget.api.status();
    final log = await widget.api.log();
    if (mounted) {
      setState(() {
        _status = status;
        _log = log;
      });
    }
  }

  String _summary(YankiStatus s) => [
        s.device,
        'Çalışıyor: ${_yes(s.running)}, Bluetooth: ${_yes(s.bluetoothOn)}, '
            'izinler: ${_yes(s.permissions)}',
        'Yayın: ${_yes(s.advertising)}, tarama: ${_yes(s.scanning)}, '
            'pil kısıtlaması kalktı: ${_yes(s.batteryIgnored)}',
        'Bağlı: ${s.connected.isEmpty ? 'yok' : s.connected.map(_short).join(', ')}',
        'Yakında: ${s.nearby.isEmpty ? 'yok' : s.nearby.map((p) => '${_short(p.node)} (${p.rssi} dBm)').join(', ')}',
      ].join('\n');

  static String _yes(bool value) => value ? 'evet' : 'hayır';
  static String _short(String node) => node.substring(0, 4);

  Future<void> _copy(YankiStatus status) async {
    await Clipboard.setData(
      ClipboardData(text: '${_summary(status)}\n\n${_log.join('\n')}'),
    );
    if (mounted) {
      ScaffoldMessenger.of(context)
          .showSnackBar(const SnackBar(content: Text('Kopyalandı')));
    }
  }

  @override
  Widget build(BuildContext context) {
    final status = _status;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Tanılama'),
        actions: [
          IconButton(
            tooltip: 'Kopyala',
            icon: const Icon(Icons.copy),
            onPressed: status == null ? null : () => _copy(status),
          ),
        ],
      ),
      body: status == null
          ? const Center(child: CircularProgressIndicator())
          : SafeArea(
              child: ListView(
                padding: const EdgeInsets.all(16),
                children: [
                  SelectableText(_summary(status)),
                  const SizedBox(height: 12),
                  Wrap(
                    spacing: 8,
                    children: [
                      OutlinedButton(
                        onPressed: widget.api.openAppSettings,
                        child: const Text('Uygulama ayarları'),
                      ),
                    ],
                  ),
                  const Divider(height: 32),
                  for (final line in _log.reversed)
                    Text(
                      line,
                      style: Theme.of(context)
                          .textTheme
                          .bodySmall
                          ?.copyWith(fontFamily: 'monospace'),
                    ),
                ],
              ),
            ),
    );
  }
}

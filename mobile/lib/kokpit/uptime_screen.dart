import 'package:flutter/material.dart';

import '../yanki/common.dart';
import 'format.dart';
import 'kokpit_api.dart';
import 'line_chart.dart';
import 'live.dart';

/// The watched sites and whether they answer.
class UptimeScreen extends StatefulWidget {
  const UptimeScreen({super.key, required this.api});

  final KokpitApi api;

  @override
  State<UptimeScreen> createState() => _UptimeScreenState();
}

class _UptimeScreenState extends State<UptimeScreen> {
  /// A new one loads the list again.
  Key _list = UniqueKey();

  Future<void> _edit([Monitor? monitor]) async {
    final saved = await showDialog<bool>(
      context: context,
      builder: (_) => _MonitorDialog(api: widget.api, monitor: monitor),
    );
    if ((saved ?? false) && mounted) setState(() => _list = UniqueKey());
  }

  Future<void> _open(Monitor monitor) async {
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => _MonitorScreen(api: widget.api, id: monitor.id),
      ),
    );
    if (mounted) setState(() => _list = UniqueKey());
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Uptime')),
        floatingActionButton: FloatingActionButton.extended(
          icon: const Icon(Icons.add),
          label: const Text('Site izle'),
          onPressed: _edit,
        ),
        body: SafeArea(
          child: Live<List<Monitor>>(
            key: _list,
            load: widget.api.monitors,
            every: const Duration(seconds: 20),
            builder: (context, monitors, _) {
              // Problems first.
              final sorted = [...monitors]..sort((a, b) {
                  int rank(Monitor m) =>
                      m.status == MonitorStatus.down ? 0 : 1;
                  final d = rank(a) - rank(b);
                  return d != 0 ? d : a.name.compareTo(b.name);
                });
              return ListView(
                padding: const EdgeInsets.only(bottom: 96),
                children: [
                  if (sorted.isEmpty)
                    const Padding(
                      padding: EdgeInsets.all(24),
                      child: Text(
                        'Henüz izlenen site yok. Eklersen Kokpit düzenli '
                        'olarak kontrol eder ve çökünce haber verir.',
                        textAlign: TextAlign.center,
                      ),
                    ),
                  for (final m in sorted)
                    ListTile(
                      leading: _StatusIcon(m.status),
                      title: Text(m.name),
                      subtitle: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            m.status == MonitorStatus.down &&
                                    m.lastError.isNotEmpty
                                ? '${m.status.text}: ${m.lastError}'
                                : m.status.text,
                          ),
                          const SizedBox(height: 6),
                          _Strip(m.bars),
                        ],
                      ),
                      trailing: Text(percent(m.uptime24, digits: 1)),
                      onTap: () => _open(m),
                    ),
                ],
              );
            },
          ),
        ),
      );
}

class _StatusIcon extends StatelessWidget {
  const _StatusIcon(this.status);

  final MonitorStatus status;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return switch (status) {
      MonitorStatus.up =>
        const Icon(Icons.check_circle_outline, color: _good),
      MonitorStatus.down => Icon(Icons.error_outline, color: scheme.error),
      MonitorStatus.pending =>
        Icon(Icons.hourglass_empty, color: scheme.outline),
      MonitorStatus.paused =>
        Icon(Icons.pause_circle_outline, color: scheme.outline),
    };
  }
}

const _good = Color(0xFF2E9E5B);

/// One bar for each of the last 24 hours.
class _Strip extends StatelessWidget {
  const _Strip(this.bars);

  final List<double> bars;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Semantics(
      label: 'Son 24 saatin durumu',
      child: Row(
        children: [
          for (final v in bars)
            Expanded(
              child: Container(
                height: 14,
                margin: const EdgeInsets.only(right: 2),
                decoration: BoxDecoration(
                  color: v < 0
                      ? scheme.surfaceContainerHighest
                      : v >= 99.9
                          ? _good
                          : v >= 95
                              ? Colors.orange
                              : scheme.error,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _MonitorScreen extends StatefulWidget {
  const _MonitorScreen({required this.api, required this.id});

  final KokpitApi api;
  final String id;

  @override
  State<_MonitorScreen> createState() => _MonitorScreenState();
}

class _MonitorScreenState extends State<_MonitorScreen> {
  Future<void> _check(Monitor m, Future<void> Function() reload) =>
      attempt(context, () async {
        final messenger = ScaffoldMessenger.of(context);
        final problem = await widget.api.check(m.id);
        messenger.showSnackBar(
          SnackBar(content: Text(problem ?? '${m.name} çalışıyor')),
        );
        await reload();
      });

  Future<void> _edit(Monitor m, Future<void> Function() reload) async {
    await showDialog<bool>(
      context: context,
      builder: (_) => _MonitorDialog(api: widget.api, monitor: m),
    );
    await reload();
  }

  Future<void> _delete(Monitor m) async {
    final go = await confirm(
      context,
      title: '${m.name} silinsin mi?',
      text: 'Geçmişi de silinir.',
      button: 'Sil',
    );
    if (!go || !mounted) return;
    if (await attempt(context, () => widget.api.deleteMonitor(m.id)) &&
        mounted) {
      Navigator.of(context).pop();
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Site')),
        body: SafeArea(
          child: Live<MonitorDetail>(
            load: () => widget.api.monitor(widget.id),
            every: const Duration(seconds: 20),
            builder: (context, d, reload) {
              final m = d.monitor;
              return ListView(
                padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
                children: [
                  Row(
                    children: [
                      _StatusIcon(m.status),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Text(
                          m.name,
                          style: Theme.of(context).textTheme.titleLarge,
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 4),
                  Text(m.url),
                  if (m.lastError.isNotEmpty && m.status == MonitorStatus.down)
                    Text(
                      m.lastError,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                      ),
                    ),
                  const SizedBox(height: 16),
                  Text(
                    'Erişilebilirlik: 24 saat ${percent(m.uptime24, digits: 2)}, '
                    '7 gün ${percent(d.uptime7, digits: 2)}, '
                    '30 gün ${percent(d.uptime30, digits: 2)}',
                  ),
                  if (m.certExpires != null)
                    Text('SSL sertifikası ${moment(m.certExpires!)} bitiyor'),
                  const SizedBox(height: 16),
                  Text('Yanıt süresi, son 24 saat (son ${m.lastMs} ms)'),
                  const SizedBox(height: 8),
                  LineChart(
                    label: 'Yanıt süresi',
                    lines: [
                      (
                        color: Theme.of(context).colorScheme.primary,
                        values: d.times,
                      ),
                    ],
                  ),
                  const SizedBox(height: 16),
                  Wrap(
                    spacing: 8,
                    runSpacing: 8,
                    children: [
                      FilledButton.tonal(
                        onPressed: () => _check(m, reload),
                        child: const Text('Şimdi kontrol et'),
                      ),
                      OutlinedButton(
                        onPressed: () => attempt(context, () async {
                          await widget.api
                              .changeMonitor(m, enabled: !m.enabled);
                          await reload();
                        }),
                        child: Text(m.enabled ? 'Duraklat' : 'Devam ettir'),
                      ),
                      OutlinedButton(
                        onPressed: () => _edit(m, reload),
                        child: const Text('Düzenle'),
                      ),
                      TextButton(
                        onPressed: () => _delete(m),
                        child: const Text('Sil'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 24),
                  Text(
                    'Kesintiler',
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  if (d.incidents.isEmpty)
                    const Text('Kayıtlı kesinti yok.')
                  else
                    for (final i in d.incidents)
                      ListTile(
                        contentPadding: EdgeInsets.zero,
                        dense: true,
                        title: Text(moment(i.start)),
                        subtitle: Text(i.reason),
                        trailing: Text(
                          i.length == null ? 'sürüyor' : length(i.length!),
                        ),
                      ),
                ],
              );
            },
          ),
        ),
      );
}

class _MonitorDialog extends StatefulWidget {
  const _MonitorDialog({required this.api, this.monitor});

  final KokpitApi api;

  /// Null for a new one.
  final Monitor? monitor;

  @override
  State<_MonitorDialog> createState() => _MonitorDialogState();
}

class _MonitorDialogState extends State<_MonitorDialog> {
  static const _intervals = [30, 60, 120, 300, 600, 1800];

  late final _name = TextEditingController(text: widget.monitor?.name);
  late final _url =
      TextEditingController(text: widget.monitor?.url ?? 'https://');
  late int _interval = widget.monitor?.interval ?? 60;
  bool _busy = false;

  @override
  void dispose() {
    _name.dispose();
    _url.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() => _busy = true);
    final name = _name.text.trim();
    final url = _url.text.trim();
    final m = widget.monitor;
    final saved = await attempt(
      context,
      () => m == null
          ? widget.api.addMonitor(name, url, _interval)
          : widget.api
              .changeMonitor(m, name: name, url: url, interval: _interval),
    );
    if (!mounted) return;
    setState(() => _busy = false);
    if (saved) Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        scrollable: true,
        title: Text(widget.monitor == null ? 'Site izle' : 'Düzenle'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: _url,
              keyboardType: TextInputType.url,
              autocorrect: false,
              decoration: const InputDecoration(labelText: 'Adres'),
            ),
            TextField(
              controller: _name,
              maxLength: 60,
              decoration: const InputDecoration(
                labelText: 'Ad',
                helperText: 'Boş bırakırsan alan adı kullanılır',
              ),
            ),
            DropdownButtonFormField<int>(
              initialValue: _interval,
              decoration: const InputDecoration(labelText: 'Kontrol aralığı'),
              items: [
                for (final s in {..._intervals, _interval})
                  DropdownMenuItem(
                    value: s,
                    child: Text(length(Duration(seconds: s))),
                  ),
              ],
              onChanged: (v) => _interval = v ?? _interval,
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Vazgeç'),
          ),
          FilledButton(
            onPressed: _busy ? null : _save,
            child: const Text('Kaydet'),
          ),
        ],
      );
}

import 'package:flutter/material.dart';

import 'format.dart';
import 'kokpit_api.dart';
import 'line_chart.dart';
import 'live.dart';

/// How the server is doing: load, memory, disks, network, processes.
class SystemScreen extends StatefulWidget {
  const SystemScreen({super.key, required this.api});

  final KokpitApi api;

  @override
  State<SystemScreen> createState() => _SystemScreenState();
}

class _SystemScreenState extends State<SystemScreen> {
  static const _ranges = {
    '1h': '1 saat',
    '6h': '6 saat',
    '24h': '24 saat',
    '7d': '7 gün',
  };

  String _range = '1h';

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Sistem')),
        body: SafeArea(
          child: Live<Snapshot>(
            load: widget.api.system,
            every: const Duration(seconds: 5),
            builder: (context, s, _) => ListView(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
              children: [
                Text(
                  '${s.hostname}, ${length(s.uptime)} açık',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
                const SizedBox(height: 16),
                _Meter(
                  title: 'İşlemci',
                  value: s.cpu,
                  detail: 'yük ${s.load.map((v) => v.toStringAsFixed(2)).join(' / ')}'
                      ', ${s.cores} çekirdek',
                ),
                _Meter(
                  title: 'Bellek',
                  value: s.memoryPercent,
                  detail: '${bytes(s.memoryUsed)} / ${bytes(s.memoryTotal)}'
                      '${s.swapUsed > 0 ? ', swap ${bytes(s.swapUsed)}' : ''}',
                ),
                for (final d in s.disks)
                  _Meter(
                    title: 'Disk ${d.mount}',
                    value: d.percent,
                    detail: '${bytes(d.used)} / ${bytes(d.total)}',
                  ),
                Text(
                  'Ağ: ↓ ${bytes(s.received)}/sn  ↑ ${bytes(s.sent)}/sn',
                ),
                if (s.temperatures.isNotEmpty)
                  Text(
                    'Sıcaklık: ${s.temperatures.map((t) => '${t.name} ${t.celsius.round()}°C').join(', ')}',
                  ),
                const SizedBox(height: 24),
                SegmentedButton<String>(
                  showSelectedIcon: false,
                  segments: [
                    for (final e in _ranges.entries)
                      ButtonSegment(value: e.key, label: Text(e.value)),
                  ],
                  selected: {_range},
                  onSelectionChanged: (v) => setState(() => _range = v.first),
                ),
                const SizedBox(height: 16),
                SizedBox(
                  height: 300,
                  child: Live<List<MetricPoint>>(
                    // Another range is another question.
                    key: ValueKey(_range),
                    load: () => widget.api.history(_range),
                    every: const Duration(minutes: 1),
                    builder: (context, points, _) => _History(points),
                  ),
                ),
                const SizedBox(height: 16),
                Text(
                  'En çok kaynak kullananlar',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
                for (final p in s.processes)
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    dense: true,
                    title: Text(p.name),
                    subtitle: Text(p.user),
                    trailing: Text(
                      '${percent(p.cpu, digits: 1)}  ${bytes(p.memory)}',
                    ),
                  ),
              ],
            ),
          ),
        ),
      );
}

class _Meter extends StatelessWidget {
  const _Meter({
    required this.title,
    required this.value,
    required this.detail,
  });

  final String title;
  final double value;
  final String detail;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(child: Text(title)),
              Text(
                percent(value),
                style: Theme.of(context).textTheme.titleMedium,
              ),
            ],
          ),
          const SizedBox(height: 4),
          ClipRRect(
            borderRadius: BorderRadius.circular(6),
            child: LinearProgressIndicator(
              value: (value / 100).clamp(0, 1),
              minHeight: 10,
              color: value >= 90 ? scheme.error : scheme.primary,
            ),
          ),
          const SizedBox(height: 4),
          Text(detail, style: Theme.of(context).textTheme.bodySmall),
        ],
      ),
    );
  }
}

class _History extends StatelessWidget {
  const _History(this.points);

  final List<MetricPoint> points;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return ListView(
      physics: const NeverScrollableScrollPhysics(),
      children: [
        _Legend([(scheme.primary, 'İşlemci'), (scheme.tertiary, 'Bellek')]),
        LineChart(
          label: 'İşlemci ve bellek geçmişi',
          max: 100,
          lines: [
            (color: scheme.primary, values: [for (final p in points) p.cpu]),
            (color: scheme.tertiary, values: [for (final p in points) p.memory]),
          ],
        ),
        const SizedBox(height: 16),
        _Legend([(scheme.primary, 'Gelen'), (scheme.tertiary, 'Giden')]),
        LineChart(
          label: 'Ağ geçmişi',
          lines: [
            (
              color: scheme.primary,
              values: [for (final p in points) p.received],
            ),
            (color: scheme.tertiary, values: [for (final p in points) p.sent]),
          ],
        ),
      ],
    );
  }
}

class _Legend extends StatelessWidget {
  const _Legend(this.items);

  final List<(Color, String)> items;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Wrap(
          spacing: 16,
          children: [
            for (final (color, text) in items)
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(width: 12, height: 3, color: color),
                  const SizedBox(width: 6),
                  Text(text, style: Theme.of(context).textTheme.bodySmall),
                ],
              ),
          ],
        ),
      );
}

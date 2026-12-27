import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';

import 'common.dart';
import 'emergency_api.dart';
import 'search_api.dart';
import 'yanki_api.dart';

/// Where people who need help may be: their own reports, and what passing
/// phones heard. Drawn without map tiles, so it works without internet.
class SearchMapScreen extends StatefulWidget {
  const SearchMapScreen({
    super.key,
    required this.api,
    required this.emergency,
  });

  final SearchApi api;
  final EmergencyApi emergency;

  @override
  State<SearchMapScreen> createState() => _SearchMapScreenState();
}

class _SearchMapScreenState extends State<SearchMapScreen> {
  Timer? _timer;
  SearchMap? _map;
  List<PersonReport> _reports = const [];

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(const Duration(seconds: 5), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    final map = await widget.api.map();
    final reports = await widget.emergency.reports();
    if (!mounted) return;
    setState(() {
      _map = map;
      _reports = [
        for (final r in reports)
          if (r.condition != Condition.ok && r.latitude != null) r,
      ];
    });
  }

  /// Everything to go to, nearest first.
  List<_Spot> _spots(SearchMap map) {
    final now = DateTime.now();
    final spots = [
      for (final r in _reports)
        _Spot(
          title: r.name,
          detail: 'kendi bildirdi, ${r.details(now)}',
          latitude: r.latitude!,
          longitude: r.longitude!,
          radius: r.accuracyM ?? 50,
        ),
      for (final t in map.targets)
        if (!t.solved)
          _Spot(
            title: t.name ?? 'Bilinmeyen telefon',
            detail: 'yardım işareti ${t.count} yerden duyuldu, son '
                '${YankiMessage.duration(now.difference(t.lastAt))} önce',
            latitude: t.latitude,
            longitude: t.longitude,
            radius: t.radiusM,
          ),
    ];
    final lat = map.latitude;
    final lon = map.longitude;
    if (lat != null && lon != null) {
      for (final s in spots) {
        final m = metres(lat, lon, s.latitude, s.longitude);
        s.distance = math.sqrt(m.x * m.x + m.y * m.y);
      }
      spots.sort((a, b) => a.distance!.compareTo(b.distance!));
    }
    return spots;
  }

  @override
  Widget build(BuildContext context) {
    final map = _map;
    final spots = map == null ? const <_Spot>[] : _spots(map);
    return Scaffold(
      appBar: AppBar(title: const Text('Arama haritası')),
      body: SafeArea(
        child: map == null
            ? const Center(child: CircularProgressIndicator())
            : ListView(
                padding: const EdgeInsets.only(bottom: 32),
                children: [
                  AspectRatio(
                    aspectRatio: 1,
                    child: ColoredBox(
                      color: Theme.of(context)
                          .colorScheme
                          .surfaceContainerHighest,
                      child: ClipRect(
                        child: InteractiveViewer(
                          maxScale: 20,
                          child: Semantics(
                            label: '${spots.length} arama noktası',
                            child: CustomPaint(
                              size: Size.infinite,
                              painter: _MapPainter(
                                map: map,
                                spots: spots,
                                scheme: Theme.of(context).colorScheme,
                                direction: Directionality.of(context),
                              ),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                  const Padding(
                    padding: EdgeInsets.fromLTRB(16, 8, 16, 8),
                    child: Text(
                      'Yukarısı kuzey. Mavi nokta sen, kırmızı daireler '
                      'aranacak yer, küçük noktalar yardım işaretinin '
                      'duyulduğu yerler. İki parmakla yakınlaştır.',
                    ),
                  ),
                  if (map.latitude == null)
                    const Padding(
                      padding: EdgeInsets.fromLTRB(16, 0, 16, 8),
                      child: Text(
                        'Konumun bilinmiyor: konumu aç ve gökyüzünü gören bir '
                        'yere çık.',
                      ),
                    ),
                  if (spots.isEmpty)
                    const Padding(
                      padding: EdgeInsets.all(16),
                      child: Text('Şu an bilinen bir yardım çağrısı yok.'),
                    ),
                  for (final (i, s) in spots.indexed)
                    ListTile(
                      leading: CircleAvatar(
                        backgroundColor: Theme.of(context).colorScheme.error,
                        foregroundColor: Theme.of(context).colorScheme.onError,
                        child: Text('${i + 1}'),
                      ),
                      title: Text(s.title),
                      subtitle: Text(
                        [
                          if (s.distance != null) _far(s.distance!),
                          '±${s.radius} m',
                          s.detail,
                        ].join(', '),
                      ),
                      trailing: const Icon(Icons.map_outlined),
                      onTap: () => attempt(
                        context,
                        () => widget.api.openMap(s.latitude, s.longitude),
                      ),
                    ),
                ],
              ),
      ),
    );
  }

  static String _far(double m) => m < 1000
      ? '${m.round()} m uzakta'
      : '${(m / 1000).toStringAsFixed(1).replaceAll('.', ',')} km uzakta';
}

class _Spot {
  _Spot({
    required this.title,
    required this.detail,
    required this.latitude,
    required this.longitude,
    required this.radius,
  });

  final String title;
  final String detail;
  final double latitude;
  final double longitude;
  final int radius;
  double? distance;
}

class _MapPainter extends CustomPainter {
  _MapPainter({
    required this.map,
    required this.spots,
    required this.scheme,
    required this.direction,
  });

  final SearchMap map;
  final List<_Spot> spots;
  final ColorScheme scheme;
  final TextDirection direction;

  /// Farther things are listed below, but would make the map useless.
  static const _maxRange = 3000.0;

  @override
  void paint(Canvas canvas, Size size) {
    final lat = map.latitude ?? (spots.isEmpty ? null : spots.first.latitude);
    final lon = map.longitude ?? (spots.isEmpty ? null : spots.first.longitude);
    if (lat == null || lon == null) return;
    var range = 40.0;
    for (final s in spots) {
      final m = metres(lat, lon, s.latitude, s.longitude);
      final far = math.max(m.x.abs(), m.y.abs()) + s.radius;
      if (far < _maxRange && far > range) range = far;
    }
    final centre = size.center(Offset.zero);
    final scale = size.shortestSide / 2 / (range * 1.1);
    Offset place(double latitude, double longitude) {
      final m = metres(lat, lon, latitude, longitude);
      return centre + Offset(m.x, -m.y) * scale;
    }

    // Rings with a round number of metres.
    final step = _round(range / 3);
    final ring = Paint()
      ..style = PaintingStyle.stroke
      ..color = scheme.outlineVariant;
    for (var r = step; r <= range * 1.1; r += step) {
      canvas.drawCircle(centre, r * scale, ring);
      _text(
        canvas,
        '${r.round()} m',
        centre + Offset(4, -r * scale),
        scheme.outline,
      );
    }
    _text(canvas, 'K', Offset(centre.dx - 4, 4), scheme.outline);

    for (final s in map.sightings) {
      // Stronger signals are more opaque.
      final strength = ((s.rssi + 100) / 60).clamp(0.15, 1.0);
      canvas.drawCircle(
        place(s.latitude, s.longitude),
        3,
        Paint()..color = scheme.error.withValues(alpha: strength),
      );
    }
    for (final (i, s) in spots.indexed) {
      final at = place(s.latitude, s.longitude);
      final radius = math.max(s.radius * scale, 8.0);
      canvas
        ..drawCircle(
          at,
          radius,
          Paint()..color = scheme.error.withValues(alpha: 0.2),
        )
        ..drawCircle(
          at,
          radius,
          Paint()
            ..style = PaintingStyle.stroke
            ..strokeWidth = 2
            ..color = scheme.error,
        );
      _text(canvas, '${i + 1}', at + const Offset(-4, -8), scheme.onSurface);
    }
    if (map.latitude != null) {
      canvas
        ..drawCircle(centre, 8, Paint()..color = Colors.white)
        ..drawCircle(centre, 6, Paint()..color = const Color(0xFF1E6FE0));
    }
  }

  static double _round(double v) {
    for (final n in const [10, 20, 50, 100, 200, 500, 1000, 2000]) {
      if (v <= n) return n.toDouble();
    }
    return 2000;
  }

  void _text(Canvas canvas, String text, Offset at, Color color) {
    final painter = TextPainter(
      text: TextSpan(
        text: text,
        style: TextStyle(color: color, fontSize: 12),
      ),
      textDirection: direction,
    )..layout();
    painter
      ..paint(canvas, at)
      ..dispose();
  }

  @override
  bool shouldRepaint(_MapPainter old) =>
      old.map != map || old.spots != spots || old.scheme != scheme;
}

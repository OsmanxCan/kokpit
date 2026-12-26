import 'package:flutter/material.dart';

/// Lines over time without axes; the numbers stand next to it.
class LineChart extends StatelessWidget {
  const LineChart({
    super.key,
    required this.lines,
    required this.label,
    this.max,
    this.height = 96,
  });

  final List<({Color color, List<double> values})> lines;

  /// Read aloud by screen readers.
  final String label;

  /// Top of the chart; the largest value when null.
  final double? max;
  final double height;

  @override
  Widget build(BuildContext context) => Semantics(
        label: label,
        child: SizedBox(
          height: height,
          width: double.infinity,
          child: CustomPaint(
            painter: _Painter(
              lines,
              max,
              Theme.of(context).colorScheme.outlineVariant,
            ),
          ),
        ),
      );
}

class _Painter extends CustomPainter {
  _Painter(this.lines, this.max, this.grid);

  final List<({Color color, List<double> values})> lines;
  final double? max;
  final Color grid;

  @override
  void paint(Canvas canvas, Size size) {
    final thin = Paint()
      ..color = grid
      ..strokeWidth = 1;
    for (final part in const [0.0, 0.5, 1.0]) {
      final y = size.height * part;
      canvas.drawLine(Offset(0, y), Offset(size.width, y), thin);
    }
    var top = max ?? 0;
    if (max == null) {
      for (final line in lines) {
        for (final v in line.values) {
          if (v > top) top = v;
        }
      }
    }
    if (top <= 0) return;
    for (final line in lines) {
      final n = line.values.length;
      if (n < 2) continue;
      final path = Path();
      for (var i = 0; i < n; i++) {
        final x = size.width * i / (n - 1);
        final y = size.height * (1 - (line.values[i] / top).clamp(0, 1));
        i == 0 ? path.moveTo(x, y) : path.lineTo(x, y);
      }
      canvas.drawPath(
        path,
        Paint()
          ..color = line.color
          ..strokeWidth = 2
          ..style = PaintingStyle.stroke
          ..strokeJoin = StrokeJoin.round,
      );
    }
  }

  @override
  bool shouldRepaint(_Painter old) => old.lines != lines || old.grid != grid;
}

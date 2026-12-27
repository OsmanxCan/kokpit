import 'dart:async';

import 'package:flutter/material.dart';

import 'search_api.dart';

/// A QR code, always dark on white so that every camera reads it.
class QrView extends StatefulWidget {
  const QrView({
    super.key,
    required this.api,
    required this.text,
    required this.label,
    this.size = 260,
  });

  final SearchApi api;
  final String text;

  /// Read aloud by screen readers.
  final String label;
  final double size;

  @override
  State<QrView> createState() => _QrViewState();
}

class _QrViewState extends State<QrView> {
  List<String>? _rows;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void didUpdateWidget(QrView old) {
    super.didUpdateWidget(old);
    if (old.text != widget.text) unawaited(_load());
  }

  Future<void> _load() async {
    final rows = await widget.api.qr(widget.text);
    if (mounted) setState(() => _rows = rows);
  }

  @override
  Widget build(BuildContext context) => Semantics(
        label: widget.label,
        image: true,
        child: Container(
          width: widget.size,
          height: widget.size,
          color: Colors.white,
          child: _rows == null
              ? null
              : CustomPaint(painter: _Painter(_rows!)),
        ),
      );
}

class _Painter extends CustomPainter {
  _Painter(this.rows);

  final List<String> rows;

  /// Empty border the standard asks for, in modules.
  static const _margin = 4;

  @override
  void paint(Canvas canvas, Size size) {
    // Whole pixels, otherwise hairlines appear between the modules.
    final step = (size.width / (rows.length + 2 * _margin)).floorToDouble();
    final start = (size.width - step * rows.length) / 2;
    final paint = Paint()
      ..color = Colors.black
      ..isAntiAlias = false;
    for (var y = 0; y < rows.length; y++) {
      for (var x = 0; x < rows.length; x++) {
        if (rows[y][x] == '1') {
          canvas.drawRect(
            Rect.fromLTWH(start + x * step, start + y * step, step, step),
            paint,
          );
        }
      }
    }
  }

  @override
  bool shouldRepaint(_Painter old) => old.rows != rows;
}

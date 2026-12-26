import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// Loads something from the server again and again while its screen is visible.
/// The last answer stays on screen when a later request fails.
class Live<T> extends StatefulWidget {
  const Live({
    super.key,
    required this.load,
    required this.every,
    required this.builder,
  });

  final Future<T> Function() load;
  final Duration every;

  /// [reload] asks right now.
  final Widget Function(
    BuildContext context,
    T data,
    Future<void> Function() reload,
  ) builder;

  @override
  State<Live<T>> createState() => _LiveState<T>();
}

class _LiveState<T> extends State<Live<T>> with WidgetsBindingObserver {
  Timer? _timer;
  T? _data;
  String? _problem;
  bool _busy = false;
  bool _visible = true;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(_load());
    _timer = Timer.periodic(widget.every, (_) {
      if (_visible) unawaited(_load());
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _timer?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final before = _visible;
    _visible = state == AppLifecycleState.resumed;
    if (_visible && !before) unawaited(_load());
  }

  Future<void> _load() async {
    if (_busy) return;
    _busy = true;
    try {
      final data = await widget.load();
      if (mounted) {
        setState(() {
          _data = data;
          _problem = null;
        });
      }
    } on PlatformException catch (e) {
      if (!mounted) return;
      if (e.code == 'locked') {
        // Away for too long: the phone's lock is asked again at the entrance.
        Navigator.of(context).popUntil((route) => route.isFirst);
      } else {
        setState(() => _problem = e.message ?? 'Sunucuya ulaşılamadı');
      }
    } finally {
      _busy = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    final problem = _problem;
    if (data == null) {
      return Center(
        child: problem == null
            ? const CircularProgressIndicator()
            : Padding(
                padding: const EdgeInsets.all(24),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(problem, textAlign: TextAlign.center),
                    const SizedBox(height: 16),
                    FilledButton.tonal(
                      onPressed: _load,
                      child: const Text('Yeniden dene'),
                    ),
                  ],
                ),
              ),
      );
    }
    return Column(
      children: [
        if (problem != null)
          Container(
            width: double.infinity,
            color: Theme.of(context).colorScheme.errorContainer,
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
            child: Text('Güncellenemiyor: $problem'),
          ),
        Expanded(
          child: RefreshIndicator(
            onRefresh: _load,
            child: widget.builder(context, data, _load),
          ),
        ),
      ],
    );
  }
}

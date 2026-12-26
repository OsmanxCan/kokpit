import 'dart:convert';

import 'package:flutter/services.dart';

/// Requests to the connected Kokpit server. The native side adds the phone's
/// key; it never reaches Dart.
class KokpitApi {
  static const _channel = MethodChannel('kokpit/yanki');

  Future<Object?> _call(String method, String path, [Object? body]) async {
    final text = await _channel.invokeMethod<String>('api', {
      'method': method,
      'path': path,
      'body': body == null ? null : jsonEncode(body),
    });
    return jsonDecode(text!);
  }

  Future<Me> me() async =>
      Me.fromMap(await _call('GET', '/api/auth/me') as Map<String, Object?>);

  Future<Snapshot> system() async {
    final m =
        await _call('GET', '/api/system?ring=0') as Map<String, Object?>;
    return Snapshot.fromMap(m['latest']! as Map<String, Object?>);
  }

  /// [range]: 1h, 6h, 24h or 7d.
  Future<List<MetricPoint>> history(String range) async => [
        for (final m
            in await _call('GET', '/api/system/history?range=$range') as List? ??
                const [])
          MetricPoint.fromMap(m as Map<String, Object?>),
      ];

  Future<List<Monitor>> monitors() async => [
        for (final m in await _call('GET', '/api/uptime') as List? ?? const [])
          Monitor.fromMap(m as Map<String, Object?>),
      ];

  Future<MonitorDetail> monitor(String id) async => MonitorDetail.fromMap(
      await _call('GET', '/api/uptime/$id') as Map<String, Object?>);

  /// Checks now. Null when it is up, otherwise the reason.
  Future<String?> check(String id) async {
    final m =
        await _call('POST', '/api/uptime/$id/check') as Map<String, Object?>;
    return m['ok'] == true ? null : m['error'] as String? ?? 'Erişilemiyor';
  }

  Future<void> addMonitor(String name, String url, int interval) =>
      _call('POST', '/api/uptime', {
        'name': name,
        'url': url,
        'interval': interval,
        'timeout': 10,
        'expect': 0,
        'keyword': '',
        'enabled': true,
        'kind': 'http',
        'issuer': '',
      });

  /// Keeps the settings this app doesn't show.
  Future<void> changeMonitor(
    Monitor monitor, {
    String? name,
    String? url,
    int? interval,
    bool? enabled,
  }) =>
      _call('PUT', '/api/uptime/${monitor.id}', {
        for (final key in Monitor.settings)
          if (monitor.raw[key] != null) key: monitor.raw[key],
        'name': ?name,
        'url': ?url,
        'interval': ?interval,
        'enabled': ?enabled,
      });

  Future<void> deleteMonitor(String id) => _call('DELETE', '/api/uptime/$id');

  /// The phone's own lock. False when the user cancelled.
  Future<bool> unlock() async =>
      await _channel.invokeMethod<bool>('unlock') ?? false;

  /// Opens a page of the panel inside the app. [admin] needs [unlock] first.
  Future<void> openPanel(String path, {bool admin = false}) =>
      _channel.invokeMethod('openPanel', {'path': path, 'admin': admin});

  /// The page behind a tapped notification, once.
  Future<String?> takeLink() => _channel.invokeMethod<String>('takeLink');
}

double _number(Object? v) => (v as num? ?? 0).toDouble();
int _whole(Object? v) => (v as num? ?? 0).toInt();

class Me {
  Me.fromMap(Map<String, Object?> m)
      : name = (m['displayName'] as String? ?? '').isEmpty
            ? m['username']! as String
            : m['displayName']! as String,
        admin = (m['role'] as Map?)?['admin'] == true,
        workspaceReady = (m['workspace'] as Map?)?['ready'] == true,
        _permissions = (m['permissions'] as Map?) ?? const {};

  final String name;
  final bool admin;
  final bool workspaceReady;
  final Map<Object?, Object?> _permissions;

  bool can(String app) {
    final level = _permissions[app];
    return admin || level != null && level != '' && level != 'none';
  }
}

class Disk {
  Disk.fromMap(Map<String, Object?> m)
      : mount = m['mount'] as String? ?? '',
        percent = _number(m['percent']),
        used = _whole(m['used']),
        total = _whole(m['total']);

  final String mount;
  final double percent;
  final int used;
  final int total;
}

class Process {
  Process.fromMap(Map<String, Object?> m)
      : name = m['name'] as String? ?? '',
        user = m['user'] as String? ?? '',
        cpu = _number(m['cpu']),
        memory = _whole(m['mem']);

  final String name;
  final String user;
  final double cpu;
  final int memory;
}

class Snapshot {
  Snapshot.fromMap(Map<String, Object?> m)
      : hostname = m['hostname'] as String? ?? '',
        cpu = _number(m['cpu']),
        cores = _whole(m['cores']),
        memoryPercent = _number(m['memPct']),
        memoryUsed = _whole(m['memUsed']),
        memoryTotal = _whole(m['memTotal']),
        swapUsed = _whole(m['swapUsed']),
        load = [_number(m['load1']), _number(m['load5']), _number(m['load15'])],
        uptime = Duration(seconds: _whole(m['uptime'])),
        received = _number(m['rx']),
        sent = _number(m['tx']),
        disks = [
          for (final d in m['disks'] as List? ?? const [])
            Disk.fromMap(d as Map<String, Object?>),
        ],
        temperatures = [
          for (final t in m['temps'] as List? ?? const [])
            (name: (t as Map)['name'] as String? ?? '', celsius: _number(t['c'])),
        ],
        processes = [
          for (final p in m['procs'] as List? ?? const [])
            Process.fromMap(p as Map<String, Object?>),
        ];

  final String hostname;
  final double cpu;
  final int cores;
  final double memoryPercent;
  final int memoryUsed;
  final int memoryTotal;
  final int swapUsed;
  final List<double> load;
  final Duration uptime;

  /// Bytes per second.
  final double received;
  final double sent;
  final List<Disk> disks;
  final List<({String name, double celsius})> temperatures;
  final List<Process> processes;
}

class MetricPoint {
  MetricPoint.fromMap(Map<String, Object?> m)
      : cpu = _number(m['cpu']),
        memory = _number(m['mem']),
        received = _number(m['rx']),
        sent = _number(m['tx']);

  final double cpu;
  final double memory;
  final double received;
  final double sent;
}

enum MonitorStatus {
  up('Çalışıyor'),
  down('Erişilemiyor'),
  pending('Bekleniyor'),
  paused('Duraklatıldı');

  const MonitorStatus(this.text);
  final String text;
}

class Monitor {
  Monitor.fromMap(this.raw)
      : id = raw['id']! as String,
        name = raw['name'] as String? ?? '',
        url = raw['url'] as String? ?? '',
        interval = _whole(raw['interval']),
        enabled = raw['enabled'] == true,
        status = MonitorStatus.values.asNameMap()[raw['status']] ??
            MonitorStatus.pending,
        lastError = raw['lastError'] as String? ?? '',
        lastMs = _whole(raw['lastMs']),
        uptime24 = _number(raw['uptime24']),
        certExpires = _whole(raw['certExp']) == 0
            ? null
            : DateTime.fromMillisecondsSinceEpoch(
                _whole(raw['certExp']) * 1000,
              ),
        bars = [
          for (final b in raw['bars'] as List? ?? const [])
            _number((b as Map)['uptime']),
        ];

  /// What the server accepts back when a monitor is changed.
  static const settings = [
    'name', 'url', 'interval', 'timeout', 'expect', //
    'keyword', 'enabled', 'kind', 'issuer',
  ];

  final Map<String, Object?> raw;
  final String id;
  final String name;
  final String url;
  final int interval;
  final bool enabled;
  final MonitorStatus status;
  final String lastError;
  final int lastMs;

  /// Percent, negative without data.
  final double uptime24;
  final DateTime? certExpires;

  /// Percent for each of the last 24 hours, negative without data.
  final List<double> bars;
}

class MonitorDetail {
  MonitorDetail.fromMap(Map<String, Object?> m)
      : monitor = Monitor.fromMap(m),
        uptime7 = _number(m['uptime7']),
        uptime30 = _number(m['uptime30']),
        times = [
          for (final c in m['checks'] as List? ?? const [])
            if ((c as Map)['ok'] == true) _number(c['ms']),
        ],
        incidents = [
          for (final i in m['incidents'] as List? ?? const [])
            (
              start: DateTime.fromMillisecondsSinceEpoch(
                _whole((i as Map)['start']) * 1000,
              ),
              length: _whole(i['end']) == 0
                  ? null
                  : Duration(seconds: _whole(i['end']) - _whole(i['start'])),
              reason: i['reason'] as String? ?? '',
            ),
        ];

  final Monitor monitor;
  final double uptime7;
  final double uptime30;

  /// Answer times of the last 24 hours in milliseconds.
  final List<double> times;

  /// [length] is null while it is still down.
  final List<({DateTime start, Duration? length, String reason})> incidents;
}

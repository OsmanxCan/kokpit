import 'dart:math' as math;

import 'package:flutter/services.dart';

/// Searching together, roll calls, and handing the app on. See [YankiApi].
class SearchApi {
  static const _channel = MethodChannel('kokpit/yanki');

  Future<SearchMap> map() async => SearchMap.fromMap(
      (await _channel.invokeMapMethod<String, Object?>('searchMap'))!);
  Future<void> openMap(double latitude, double longitude) => _channel
      .invokeMethod('openMap', {'latitude': latitude, 'longitude': longitude});

  Future<List<RollCallSummary>> rollCalls() async {
    final list = await _channel.invokeListMethod<Object?>('rollCalls');
    return [
      for (final m in list ?? const <Object?>[])
        RollCallSummary.fromMap((m! as Map).cast<String, Object?>()),
    ];
  }

  /// Null when the group is gone.
  Future<RollCall?> rollCall(String group) async {
    final m =
        await _channel.invokeMapMethod<String, Object?>('rollCall', group);
    return m == null ? null : RollCall.fromMap(m);
  }

  Future<void> setHousehold(
    String group, {
    required String flat,
    required int people,
    required String note,
  }) =>
      _channel.invokeMethod('setHousehold', {
        'group': group,
        'flat': flat,
        'people': people,
        'note': note,
      });

  /// Asks every member how they are.
  Future<void> startRollCall(String group) =>
      _channel.invokeMethod('startRollCall', group);

  /// Tells the group about a member whose phone is silent.
  Future<void> mark(String group, String person, {required bool fine}) =>
      _channel.invokeMethod(
        'mark',
        {'group': group, 'person': person, 'fine': fine},
      );

  /// Rows of a QR code, '1' is dark.
  Future<List<String>> qr(String text) async =>
      (await _channel.invokeListMethod<String>('qr', text))!;

  /// Android's own share sheet with this app as a file.
  Future<void> shareApp() => _channel.invokeMethod('shareApp');

  /// Opens a Wi-Fi network of this phone that offers the app.
  Future<Hotspot> startHotspot() async => Hotspot.fromMap(
      (await _channel.invokeMapMethod<String, Object?>('startHotspot'))!);
  Future<void> stopHotspot() => _channel.invokeMethod('stopHotspot');

  /// Whether it is still open, and how many phones have the whole file.
  Future<({bool open, int finished})> hotspot() async {
    final m = (await _channel.invokeMapMethod<String, Object?>('hotspot'))!;
    return (open: m['open']! as bool, finished: m['finished']! as int);
  }
}

DateTime? _time(Object? ms) =>
    ms == null ? null : DateTime.fromMillisecondsSinceEpoch(ms as int);

class SearchMap {
  SearchMap.fromMap(Map<String, Object?> m)
      : latitude = m['latitude'] as double?,
        longitude = m['longitude'] as double?,
        accuracyM = m['accuracyM'] as int?,
        at = _time(m['at']),
        targets = [
          for (final t in m['targets']! as List)
            SearchTarget.fromMap((t as Map).cast<String, Object?>()),
        ],
        sightings = [
          for (final s in m['sightings']! as List)
            (
              latitude: (s as Map)['latitude'] as double,
              longitude: s['longitude'] as double,
              rssi: s['rssi'] as int,
            ),
        ];

  /// This phone, null when unknown.
  final double? latitude;
  final double? longitude;
  final int? accuracyM;
  final DateTime? at;
  final List<SearchTarget> targets;

  /// Places where a call for help was heard.
  final List<({double latitude, double longitude, int rssi})> sightings;
}

/// A calling phone, placed by what others heard while passing.
class SearchTarget {
  SearchTarget.fromMap(Map<String, Object?> m)
      : beacon = m['beacon']! as String,
        latitude = m['latitude']! as double,
        longitude = m['longitude']! as double,
        radiusM = m['radiusM']! as int,
        count = m['count']! as int,
        lastAt = _time(m['lastAt'])!,
        name = m['name'] as String?,
        solved = m['solved']! as bool;

  final String beacon;
  final double latitude;
  final double longitude;
  final int radiusM;
  final int count;
  final DateTime lastAt;

  /// Known when their own message arrived too.
  final String? name;

  /// They said since that they are fine.
  final bool solved;
}

/// Metres east and north of [fromLatitude], [fromLongitude]. Good enough for a
/// few kilometres.
({double x, double y}) metres(
  double fromLatitude,
  double fromLongitude,
  double latitude,
  double longitude,
) =>
    (
      x: (longitude - fromLongitude) *
          111320 *
          math.cos(fromLatitude * math.pi / 180),
      y: (latitude - fromLatitude) * 111320,
    );

class RollCallSummary {
  RollCallSummary.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        title = m['title']! as String,
        members = m['members']! as int,
        ok = m['ok']! as int,
        help = m['help']! as int,
        ready = m['ready']! as bool;

  final String id;
  final String title;
  final int members;
  final int ok;
  final int help;

  /// We told the group where we live.
  final bool ready;
}

class RollCall {
  RollCall.fromMap(Map<String, Object?> m)
      : title = m['title']! as String,
        calledAt = _time(m['calledAt']),
        calledBy = m['calledBy'] as String?,
        rows = [
          for (final r in m['rows']! as List)
            RollCallRow.fromMap((r as Map).cast<String, Object?>()),
        ];

  final String title;
  final DateTime? calledAt;
  final String? calledBy;

  /// Those who need attention first.
  final List<RollCallRow> rows;

  RollCallRow? get mine {
    for (final r in rows) {
      if (r.me) return r;
    }
    return null;
  }

  /// People in homes nobody has heard from.
  int get peopleMissing => rows
      .where((r) => r.state == RollCallState.unknown)
      .fold(0, (sum, r) => sum + (r.people ?? 1));
}

enum RollCallState {
  help('Yardım lazım'),
  noanswer('Cevap vermiyor'),
  unknown('Haber yok'),
  ok('İyi');

  const RollCallState(this.text);
  final String text;
}

class RollCallRow {
  RollCallRow.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        name = m['name']! as String,
        me = m['me']! as bool,
        state = RollCallState.values.byName(m['state']! as String),
        at = _time(m['at']),
        by = m['by'] as String?,
        said = m['said']! as String,
        flat = m['flat'] as String?,
        people = m['people'] as int?,
        note = m['note'] as String?;

  final String id;
  final String name;
  final bool me;
  final RollCallState state;
  final DateTime? at;

  /// The member who reported this for them.
  final String? by;

  /// Their own words in the emergency.
  final String said;

  /// What they told before: home, people living there, note.
  final String? flat;
  final int? people;
  final String? note;
}

class Hotspot {
  Hotspot.fromMap(Map<String, Object?> m)
      : ssid = m['ssid']! as String,
        password = m['password']! as String,
        url = m['url']! as String,
        join = m['join']! as String;

  final String ssid;
  final String password;
  final String url;

  /// Text of the QR code that joins the network.
  final String join;
}

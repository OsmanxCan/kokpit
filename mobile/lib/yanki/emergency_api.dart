import 'package:flutter/services.dart';

import 'yanki_api.dart';

/// The commands and data of emergency mode, see [YankiApi].
class EmergencyApi {
  static const _channel = MethodChannel('kokpit/yanki');

  Future<Emergency> state() async => Emergency.fromMap(
      (await _channel.invokeMapMethod<String, Object?>('emergency'))!);

  /// Changes only what is given.
  Future<void> set({
    bool? ready,
    bool? autoReport,
    bool? tellNearby,
    bool? mapping,
    List<String>? untold,
  }) =>
      _channel.invokeMethod('setEmergency', {
        'ready': ?ready,
        'autoReport': ?autoReport,
        'tellNearby': ?tellNearby,
        'mapping': ?mapping,
        'untold': ?untold,
      });

  /// Tells the others. [people]: how many are together, 0 when not said.
  Future<void> fine({int people = 0, String note = ''}) =>
      _channel.invokeMethod('fine', {'people': people, 'note': note});
  Future<void> help({int people = 0, String note = ''}) =>
      _channel.invokeMethod('help', {'people': people, 'note': note});

  /// Ends without telling anyone.
  Future<void> dismiss() => _channel.invokeMethod('dismiss');
  Future<void> drill() => _channel.invokeMethod('drill');
  Future<void> whistle({required bool on}) =>
      _channel.invokeMethod('whistle', on);

  Future<List<Map<String, Object?>>> _list(String method) async {
    final list = await _channel.invokeListMethod<Object?>(method);
    return [
      for (final item in list ?? const <Object?>[])
        (item! as Map).cast<String, Object?>(),
    ];
  }

  /// The latest word from each person of the last 72 hours, newest first.
  Future<List<PersonReport>> reports() async =>
      [for (final m in await _list('statuses')) PersonReport.fromMap(m)];
  Future<void> forget(String personId) =>
      _channel.invokeMethod('forgetStatus', personId);

  /// Phones heard right now. While this is called regularly the phone listens
  /// without pauses, which costs battery.
  Future<List<Signal>> signals() async =>
      [for (final m in await _list('signals')) Signal.fromMap(m)];

  /// Asks the phone of someone who needs help to make a sound.
  Future<void> ring(String personId) => _channel.invokeMethod('ring', personId);

  Future<bool> requestLocation() async =>
      await _channel.invokeMethod<bool>('requestLocation') ?? false;
  Future<void> openFullScreenSettings() =>
      _channel.invokeMethod('openFullScreenSettings');

  /// Opens the phone app with 112; the user presses the call button.
  Future<void> dial() => _channel.invokeMethod('dial');
  Future<void> openMap(double latitude, double longitude) => _channel
      .invokeMethod('openMap', {'latitude': latitude, 'longitude': longitude});
}

enum EmergencyState { idle, asking, silent, help }

class Emergency {
  Emergency.fromMap(Map<String, Object?> m)
      : state = EmergencyState.values.byName(m['state']! as String),
        reason = m['reason']! as String,
        since = DateTime.fromMillisecondsSinceEpoch(m['since']! as int),
        drill = m['drill']! as bool,
        wanted = m['wanted']! as bool,
        locked = m['locked']! as bool,
        ready = m['ready']! as bool,
        autoReport = m['autoReport']! as bool,
        tellNearby = m['tellNearby']! as bool,
        mapping = m['mapping'] as bool? ?? true,
        untold = (m['untold']! as List).cast<String>(),
        location = m['location']! as bool,
        placeAt = _time(m['placeAt']),
        accuracyM = m['accuracyM'] as int?,
        fullScreen = m['fullScreen']! as bool,
        answerTime = Duration(milliseconds: m['answerMs']! as int);

  final EmergencyState state;
  final String reason;
  final DateTime since;
  final bool drill;

  /// The user tapped an emergency notification.
  final bool wanted;

  /// The phone is locked: show nothing but the emergency.
  final bool locked;
  final bool ready;
  final bool autoReport;
  final bool tellNearby;

  /// While passing someone who calls for help, tells others where.
  final bool mapping;
  final List<String> untold;

  /// The location permission.
  final bool location;
  final DateTime? placeAt;
  final int? accuracyM;

  /// Android lets the question light up the screen.
  final bool fullScreen;
  final Duration answerTime;

  bool get active => state != EmergencyState.idle;

  /// Time left to answer, never negative.
  Duration left(DateTime now) {
    final d = answerTime - now.difference(since);
    return d.isNegative ? Duration.zero : d;
  }
}

DateTime? _time(Object? ms) =>
    ms == null ? null : DateTime.fromMillisecondsSinceEpoch(ms as int);

enum Condition {
  ok('İyi'),
  help('Yardım istiyor'),
  noanswer('Cevap vermiyor');

  const Condition(this.text);
  final String text;
}

class PersonReport {
  PersonReport.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        name = m['name']! as String,
        known = m['known']! as bool,
        condition = Condition.values
            .byName((m['condition']! as String).replaceAll('_', '')),
        battery = m['battery'] as int?,
        people = m['people']! as int,
        note = m['note']! as String,
        at = _time(m['at'])!,
        beacon = m['beacon']! as String,
        near = m['near']! as bool,
        latitude = m['latitude'] as double?,
        longitude = m['longitude'] as double?,
        accuracyM = m['accuracyM'] as int?,
        placeAt = _time(m['placeAt']),
        distanceKm = m['distanceKm'] as double?,
        direction = m['direction'] as String?;

  final String id;
  final String name;

  /// In our contacts. Anyone can pick any name.
  final bool known;
  final Condition condition;
  final int? battery;
  final int people;
  final String note;
  final DateTime at;

  /// The id their phone advertises over Bluetooth.
  final String beacon;

  /// Their phone is heard right now.
  final bool near;
  final double? latitude;
  final double? longitude;
  final int? accuracyM;
  final DateTime? placeAt;
  final double? distanceKm;
  final String? direction;

  String get shortCode => id.substring(0, 4).toUpperCase();

  /// For example "340 m kuzeydoğuda (±12 m)". Empty when unknown.
  String get where {
    final km = distanceKm;
    if (km == null) return '';
    final far = km < 1
        ? '${(km * 1000).round()} m'
        : '${km.toStringAsFixed(km < 10 ? 1 : 0).replaceAll('.', ',')} km';
    return '$far $direction yönünde (±$accuracyM m)';
  }

  /// For example "14:05, 3 kişi, pil %40".
  String details(DateTime now) => [
        '${YankiMessage.duration(now.difference(at))} önce',
        if (people > 1) '$people kişi',
        if (battery != null) 'pil %$battery',
      ].join(', ');
}

class Signal {
  Signal.fromMap(Map<String, Object?> m)
      : node = m['node']! as String,
        rssi = m['rssi']! as int,
        age = Duration(milliseconds: m['ageMs']! as int),
        help = m['help']! as bool,
        battery = m['battery'] as int?;

  final String node;

  /// About -40 next to the phone, about -100 at the limit.
  final int rssi;
  final Duration age;
  final bool help;
  final int? battery;

  /// 0 (barely heard) to 1 (right here).
  double get strength => ((rssi + 100) / 60).clamp(0, 1).toDouble();
}

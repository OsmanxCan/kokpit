import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:kokpit/home_screen.dart';
import 'package:kokpit/kokpit/format.dart';
import 'package:kokpit/kokpit/kokpit_api.dart';
import 'package:kokpit/yanki/emergency_api.dart';
import 'package:kokpit/yanki/yanki_api.dart';

class _FakeYanki extends YankiApi {
  _FakeYanki({this.account = true});

  bool account;
  final added = <String>[];

  @override
  Future<String> addByCode(String code) async {
    added.add(code);
    return 'id';
  }
  final controller = StreamController<String>.broadcast();

  @override
  Stream<String> get events => controller.stream;
  @override
  Future<YankiStatus> status() async => YankiStatus.fromMap({
        'name': 'Ayşe',
        'running': true,
        'supported': true,
        'bluetoothOn': true,
        'locationNeeded': false,
        'permissions': true,
        'batteryIgnored': true,
        'advertising': true,
        'scanning': true,
        'connected': <String>[],
        'nearby': <Object?>[],
        'account': account
            ? {
                'url': 'https://kokpit.ornek.com',
                'username': 'ayse',
                'displayName': 'Ayşe',
                'problem': null,
              }
            : null,
        'device': 'Test',
      });
  @override
  Future<List<Chat>> chats() async => const [];
}

class _FakeEmergency extends EmergencyApi {
  bool locked = false;

  @override
  Future<Emergency> state() async => Emergency.fromMap({
        'state': locked ? 'help' : 'idle',
        'reason': '',
        'since': 0,
        'drill': false,
        'wanted': false,
        'locked': locked,
        'ready': true,
        'autoReport': false,
        'tellNearby': true,
        'untold': <String>[],
        'location': true,
        'placeAt': null,
        'accuracyM': null,
        'fullScreen': true,
        'answerMs': 180000,
      });
  @override
  Future<List<PersonReport>> reports() async => const [];
}

class _FakeKokpit extends KokpitApi {
  _FakeKokpit({this.admin = true, this.lockOpens = true});

  final bool admin;
  final bool lockOpens;
  String? link;
  final opened = <String>[];
  final changed = <String>[];
  int unlocks = 0;

  @override
  Future<Me> me() async => Me.fromMap({
        'username': 'ayse',
        'displayName': 'Ayşe Yılmaz',
        'role': {'admin': admin},
        'permissions': {'notes': 'edit', 'media': 'none'},
        'workspace': {'enabled': true, 'ready': true},
      });
  @override
  Future<bool> unlock() async {
    unlocks++;
    return lockOpens;
  }

  @override
  Future<void> openPanel(String path, {bool admin = false}) async =>
      opened.add('$path $admin');
  @override
  Future<String?> takeLink() async {
    final l = link;
    link = null;
    return l;
  }

  @override
  Future<Snapshot> system() async => Snapshot.fromMap({
        'hostname': 'sunucu',
        'cpu': 12.5,
        'cores': 4,
        'memPct': 91,
        'memUsed': 3221225472,
        'memTotal': 4294967296,
        'uptime': 90061,
        'disks': [
          {'mount': '/', 'percent': 47, 'used': 1, 'total': 2},
        ],
        'procs': null,
      });
  @override
  Future<List<MetricPoint>> history(String range) async => [
        MetricPoint.fromMap({'cpu': 1, 'mem': 2, 'rx': 3, 'tx': 4}),
        MetricPoint.fromMap({'cpu': 5, 'mem': 6, 'rx': 7, 'tx': 8}),
      ];
  @override
  Future<List<Monitor>> monitors() async => [_monitor];
  @override
  Future<MonitorDetail> monitor(String id) async =>
      MonitorDetail.fromMap(_monitor.raw);
  @override
  Future<void> changeMonitor(
    Monitor monitor, {
    String? name,
    String? url,
    int? interval,
    bool? enabled,
  }) async =>
      changed.add('${monitor.id} $enabled');
}

final _monitor = Monitor.fromMap({
  'id': 'a1',
  'name': 'Sitem',
  'url': 'https://ornek.com',
  'interval': 60,
  'enabled': true,
  'status': 'down',
  'lastError': 'zaman aşımı',
  'uptime24': 98.5,
  'bars': [
    {'uptime': 100},
    {'uptime': -1},
  ],
  'incidents': [
    {'start': 1800000000, 'end': 0, 'reason': 'zaman aşımı'},
  ],
});

Future<void> _show(
  WidgetTester tester,
  _FakeKokpit kokpit, {
  _FakeYanki? yanki,
  _FakeEmergency? emergency,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: HomeScreen(
        yanki: yanki ?? _FakeYanki(),
        emergency: emergency ?? _FakeEmergency(),
        kokpit: kokpit,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  test('numbers', () {
    expect(percent(99.5, digits: 1), '%99,5');
    expect(percent(-1), '—');
    expect(bytes(1536), '1,5 KB');
    expect(bytes(3221225472), '3,0 GB');
    expect(length(const Duration(seconds: 90061)), '1 gün 1 sa');
  });

  testWidgets('shows only what the role allows', (tester) async {
    final kokpit = _FakeKokpit(admin: false);
    await _show(tester, kokpit);
    expect(find.text('Merhaba, Ayşe'), findsOneWidget);
    expect(find.text('Medya'), findsNothing);
    expect(find.text('Sistem'), findsNothing);
    await tester.tap(find.text('Notlar'));
    await tester.tap(find.text('Ayarlar'));
    await tester.pumpAndSettle();
    expect(kokpit.opened, ['/notlar false', '/ayarlar false']);
    expect(kokpit.unlocks, 0);
  });

  testWidgets('server screens need the lock', (tester) async {
    final closed = _FakeKokpit(lockOpens: false);
    await _show(tester, closed);
    await tester.tap(find.text('Dosya Feneri'));
    await tester.pumpAndSettle();
    expect(closed.unlocks, 1);
    expect(closed.opened, isEmpty);
  });

  testWidgets('system and uptime', (tester) async {
    final kokpit = _FakeKokpit();
    await _show(tester, kokpit);
    await tester.tap(find.text('Sistem'));
    await tester.pumpAndSettle();
    expect(find.text('sunucu, 1 gün 1 sa açık'), findsOneWidget);
    expect(find.text('%91'), findsOneWidget);
    await tester.pageBack();
    await tester.pumpAndSettle();
    await tester.tap(find.text('Uptime'));
    await tester.pumpAndSettle();
    expect(find.text('Erişilemiyor: zaman aşımı'), findsOneWidget);
    await tester.tap(find.text('Sitem'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Duraklat'));
    await tester.pumpAndSettle();
    expect(kokpit.changed, ['a1 false']);
  });

  testWidgets('a tapped notification opens its page', (tester) async {
    final kokpit = _FakeKokpit()..link = '/gorevler?gorev=3';
    await _show(tester, kokpit);
    expect(kokpit.opened, ['/gorevler?gorev=3 false']);
  });

  testWidgets('says which conversations the web shows', (tester) async {
    final kokpit = _FakeKokpit();
    await _show(tester, kokpit);
    await tester.tap(find.text('Yankı ve acil durum'));
    await tester.pumpAndSettle();
    expect(find.text("Web'de de görünür"), findsOneWidget);
    await tester.tap(find.text('Yeni sohbet'));
    await tester.pumpAndSettle();
    expect(kokpit.opened, ['/sohbet false']);
  });

  testWidgets('a QR code asks before adding', (tester) async {
    final yanki = _FakeYanki(account: false);
    await _show(tester, _FakeKokpit()..link = 'kokpit:0a1b', yanki: yanki);
    expect(yanki.added, isEmpty);
    await tester.tap(find.text('Ekle'));
    await tester.pumpAndSettle();
    expect(yanki.added, ['kokpit:0a1b']);
  });

  testWidgets('without an account there is only Yankı', (tester) async {
    await _show(tester, _FakeKokpit(), yanki: _FakeYanki(account: false));
    expect(find.byType(NavigationBar), findsNothing);
    expect(find.text('Kokpit sunucusu yok'), findsOneWidget);
  });

  testWidgets('over the lock screen only the emergency shows', (tester) async {
    final yanki = _FakeYanki();
    final emergency = _FakeEmergency();
    await _show(tester, _FakeKokpit(), yanki: yanki, emergency: emergency);
    expect(find.byType(NavigationBar), findsOneWidget);
    emergency.locked = true;
    yanki.controller.add('emergency');
    await tester.pumpAndSettle();
    expect(find.byType(NavigationBar), findsNothing);
    expect(find.text('Merhaba, Ayşe'), findsNothing);
    expect(find.text('Yardım işareti gönderiliyor'), findsOneWidget);
  });

  testWidgets('a problem can be tried again', (tester) async {
    final kokpit = _Broken();
    await _show(tester, kokpit);
    expect(find.text('Sunucuya ulaşılamadı: test'), findsOneWidget);
    kokpit.broken = false;
    await tester.tap(find.text('Yeniden dene'));
    await tester.pumpAndSettle();
    expect(find.text('Merhaba, Ayşe'), findsOneWidget);
  });
}

class _Broken extends _FakeKokpit {
  bool broken = true;

  @override
  Future<Me> me() => broken
      ? throw PlatformException(
          code: 'server',
          message: 'Sunucuya ulaşılamadı: test',
        )
      : super.me();
}

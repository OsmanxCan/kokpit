import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:kokpit/yanki/emergency_api.dart';
import 'package:kokpit/yanki/roll_call_screen.dart';
import 'package:kokpit/yanki/search_api.dart';
import 'package:kokpit/yanki/search_map_screen.dart';
import 'package:kokpit/yanki/share_app_screen.dart';

class _FakeEmergency extends EmergencyApi {
  @override
  Future<List<PersonReport>> reports() async => const [];
}

class _FakeSearch extends SearchApi {
  final done = <String>[];
  bool open = false;
  String? flat;

  @override
  Future<SearchMap> map() async => SearchMap.fromMap({
        'latitude': 37.2,
        'longitude': 37.0,
        'accuracyM': 8,
        'at': 1800000000000,
        'targets': [
          _target('aa', 37.2009, null, solved: false),
          _target('bb', 37.2018, 'Mehmet', solved: false),
          _target('cc', 37.2001, 'Kurtulan', solved: true),
        ],
        'sightings': [
          {'latitude': 37.2008, 'longitude': 37.0, 'rssi': -80},
        ],
      });

  Map<String, Object?> _target(
    String beacon,
    double latitude,
    String? name, {
    required bool solved,
  }) =>
      {
        'beacon': beacon,
        'latitude': latitude,
        'longitude': 37.0,
        'radiusM': 20,
        'count': 4,
        'lastAt': DateTime.now().millisecondsSinceEpoch,
        'name': name,
        'solved': solved,
      };

  @override
  Future<RollCall?> rollCall(String group) async => RollCall.fromMap({
        'title': 'Çınar Apt',
        'calledAt': null,
        'calledBy': null,
        'rows': [
          _row('c', 'Ece', 'unknown', '2. kat 4', 3),
          {..._row('a', 'Sen', 'ok', flat, flat == null ? null : 2), 'me': true},
        ],
      });

  Map<String, Object?> _row(
    String id,
    String name,
    String state,
    String? flat,
    int? people,
  ) =>
      {
        'id': id,
        'name': name,
        'me': false,
        'state': state,
        'at': null,
        'by': null,
        'said': '',
        'flat': flat,
        'people': people,
        'note': flat == null ? null : '',
      };

  @override
  Future<void> setHousehold(
    String group, {
    required String flat,
    required int people,
    required String note,
  }) async {
    this.flat = flat;
    done.add('home $flat $people');
  }

  @override
  Future<void> startRollCall(String group) async => done.add('ask');
  @override
  Future<void> mark(String group, String person, {required bool fine}) async =>
      done.add('mark $person $fine');
  @override
  Future<List<String>> qr(String text) async => ['101', '010', '101'];
  @override
  Future<void> openMap(double latitude, double longitude) async =>
      done.add('map $latitude');
  @override
  Future<Hotspot> startHotspot() async {
    open = true;
    return Hotspot.fromMap({
      'ssid': 'AndroidShare_1',
      'password': 'gizli123',
      'url': 'http://192.168.43.1:4000/',
      'join': 'WIFI:T:WPA;S:AndroidShare_1;P:gizli123;;',
    });
  }

  @override
  Future<void> stopHotspot() async => open = false;
  @override
  Future<({bool open, int finished})> hotspot() async =>
      (open: open, finished: 1);
}

void main() {
  test('metres', () {
    final m = metres(37, 37, 37.001, 37.001);
    expect(m.y, closeTo(111.3, 0.1));
    expect(m.x, closeTo(88.9, 0.1));
  });

  testWidgets('search map lists the nearest first', (tester) async {
    final api = _FakeSearch();
    await tester.pumpWidget(
      MaterialApp(
        home: SearchMapScreen(api: api, emergency: _FakeEmergency()),
      ),
    );
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(find.text('Mehmet'), 200);
    await tester.pumpAndSettle();
    expect(find.text('Kurtulan'), findsNothing);
    expect(find.textContaining('200 m uzakta, ±20 m'), findsOneWidget);
    await tester.tap(find.text('Mehmet'));
    await tester.pumpAndSettle();
    expect(api.done, ['map 37.2018']);
  });

  testWidgets('roll call', (tester) async {
    final api = _FakeSearch();
    await tester.pumpWidget(
      MaterialApp(
        home: RollCallScreen(
          api: api,
          events: const Stream.empty(),
          group: 'g',
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('1 / 2 iyi'), findsOneWidget);
    expect(find.text('3 kişiden haber yok'), findsOneWidget);
    await tester.tap(find.text('Daireni yaz'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField).first, '1. kat 2');
    await tester.tap(find.byTooltip('Artır'));
    await tester.tap(find.text('Kaydet'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('2. kat 4, Ece'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Gördüm, iyi'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yoklama başlat'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Başlat'));
    await tester.pumpAndSettle();
    expect(api.done, ['home 1. kat 2 2', 'mark c true', 'ask']);
  });

  testWidgets('hands the app on and closes the network', (tester) async {
    final api = _FakeSearch();
    await tester.pumpWidget(MaterialApp(home: ShareAppScreen(api: api)));
    await tester.tap(find.text('Wi-Fi ağını aç'));
    await tester.pumpAndSettle();
    expect(find.textContaining('AndroidShare_1'), findsOneWidget);
    expect(api.open, isTrue);
    await tester.pumpWidget(const SizedBox());
    expect(api.open, isFalse);
  });
}

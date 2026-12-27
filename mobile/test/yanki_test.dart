import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:kokpit/yanki/emergency_api.dart';
import 'package:kokpit/yanki/yanki_api.dart';
import 'package:kokpit/yanki/yanki_screen.dart';

Map<String, Object?> _status(String name) => {
      'name': name,
      'running': true,
      'supported': true,
      'bluetoothOn': true,
      'locationNeeded': false,
      'permissions': true,
      'batteryIgnored': true,
      'advertising': true,
      'scanning': true,
      'connected': <String>['0011223344556677'],
      'nearby': <Object?>[],
      'device': 'Test',
    };

YankiMessage _message({
  int hops = 1,
  int delayMs = 0,
  bool own = false,
  bool delivered = false,
}) =>
    YankiMessage.fromMap({
      'id': 'x$hops',
      'senderId': 'beef0011',
      'senderName': 'Mehmet',
      'known': false,
      'body': 'selam',
      'createdAt': 1800000000000,
      'receivedAt': 1800000000000 + delayMs,
      'hops': hops,
      'own': own,
      'delivered': delivered,
    });

Map<String, Object?> _chat(String id, String title, String kind) => {
      'id': id,
      'title': title,
      'kind': kind,
      'unread': 2,
      'lastBody': 'son mesaj',
      'lastOwn': false,
      'lastAt': 1800000000000,
      'verified': false,
    };

class _FakeApi extends YankiApi {
  _FakeApi({this.name = 'Ayşe'});

  String name;
  final sent = <String>[];
  final opened = <String?>[];
  final accepted = <String>[];
  String? signedIn;
  bool room = false;

  @override
  Future<void> setOpenRoom({required bool on}) async => room = on;

  @override
  Future<void> signIn({
    required String url,
    required String username,
    required String password,
    required String code,
  }) async =>
      signedIn = '$url $username $password $code';

  @override
  Stream<String> get events => const Stream.empty();
  @override
  Future<YankiStatus> status() async => YankiStatus.fromMap(_status(name));
  @override
  Future<List<Chat>> chats() async => [
        Chat.fromMap(_chat('u:beef0011', 'Mehmet', 'request')),
        if (room) Chat.fromMap(_chat('open', 'Açık oda', 'open')),
      ];
  @override
  Future<List<YankiMessage>> messages(String chat) async => [_message()];
  @override
  Future<Person?> person(String id) async => Person.fromMap({
        'id': id,
        'name': 'Mehmet',
        'shownName': 'Mehmet',
        'alias': '',
        'trust': accepted.contains(id) ? 'contact' : 'request',
        'verified': false,
        'safetyCode': '12345 67890',
      });
  @override
  Future<void> setName(String name) async => this.name = name;
  @override
  Future<void> send(String chat, String body) async => sent.add('$chat $body');
  @override
  Future<void> openChat(String? chat) async => opened.add(chat);
  @override
  Future<void> addContact(String id) async => accepted.add(id);
}

class _FakeEmergency extends EmergencyApi {
  _FakeEmergency({this.now = 'idle', this.locked = false});

  String now;
  bool locked;
  final done = <String>[];

  @override
  Future<Emergency> state() async => Emergency.fromMap({
        'state': now,
        'reason': '6,1 büyüklüğünde deprem: Pazarcık',
        'since': DateTime.now().millisecondsSinceEpoch,
        'drill': false,
        'wanted': false,
        'locked': locked && now != 'idle',
        'ready': true,
        'autoReport': true,
        'tellNearby': true,
        'untold': <String>[],
        'location': true,
        'placeAt': 1800000000000,
        'accuracyM': 12,
        'fullScreen': true,
        'answerMs': 180000,
      });

  @override
  Future<List<PersonReport>> reports() async => [_report()];
  @override
  Future<List<Signal>> signals() async => [
        Signal.fromMap({
          'node': '00112233',
          'rssi': -70,
          'ageMs': 500,
          'help': true,
          'battery': 40,
        }),
      ];
  @override
  Future<void> fine({int people = 0, String note = ''}) async {
    now = 'idle';
    done.add('fine $people $note');
  }

  @override
  Future<void> help({int people = 0, String note = ''}) async {
    now = 'help';
    done.add('help $people $note');
  }

  @override
  Future<void> ring(String personId) async => done.add('ring $personId');
}

PersonReport _report() => PersonReport.fromMap({
      'id': 'beef0011',
      'name': 'Mehmet',
      'known': false,
      'condition': 'no_answer',
      'battery': 40,
      'people': 3,
      'note': 'Bodrum kat',
      'at': 1800000000000,
      'beacon': '00112233',
      'near': true,
      'latitude': 37.2,
      'longitude': 37.0,
      'accuracyM': 12,
      'placeAt': 1800000000000,
      'distanceKm': 0.34,
      'direction': 'kuzeydoğu',
    });

void main() {
  test('report texts', () {
    final r = _report();
    expect(r.where, '340 m kuzeydoğu yönünde (±12 m)');
    expect(
      r.details(DateTime.fromMillisecondsSinceEpoch(1800000300000)),
      '5 dk önce, 3 kişi, pil %40',
    );
    expect(r.condition, Condition.noanswer);
  });

  testWidgets('an unanswered question opens by itself', (tester) async {
    final emergency = _FakeEmergency(now: 'asking');
    await tester.pumpWidget(
      MaterialApp(home: YankiScreen(api: _FakeApi(), emergency: emergency)),
    );
    await tester.pumpAndSettle();
    expect(find.text('İyi misin?'), findsOneWidget);
    await tester.tap(find.text('Yardım lazım'));
    await tester.pumpAndSettle();
    expect(emergency.done, ['help 0 ']);
    expect(find.text('Yardım işareti gönderiliyor'), findsOneWidget);
    await tester.tap(find.text('Artık iyiyim'));
    await tester.pumpAndSettle();
    expect(emergency.done.last, 'fine 0 ');
  });

  testWidgets('over the lock screen only the emergency shows', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: YankiScreen(
          api: _FakeApi(),
          emergency: _FakeEmergency(now: 'help', locked: true),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Yardım işareti gönderiliyor'), findsOneWidget);
    expect(find.text('Açık oda'), findsNothing);
    expect(find.text('Kim nasıl?'), findsNothing);
  });

  testWidgets('calls for help and finds someone', (tester) async {
    final emergency = _FakeEmergency();
    await tester.pumpWidget(
      MaterialApp(home: YankiScreen(api: _FakeApi(), emergency: emergency)),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Acil durum'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yardım lazım'));
    await tester.pumpAndSettle();
    expect(emergency.done, isEmpty); // asks first
    await tester.tap(find.byTooltip('Artır'));
    await tester.enterText(find.byType(TextField), '3. kat');
    await tester.tap(find.text('Haber ver'));
    await tester.pumpAndSettle();
    expect(emergency.done, ['help 2 3. kat']);
    await tester.ensureVisible(find.text('Mehmet #BEEF'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Mehmet #BEEF'));
    await tester.pumpAndSettle();
    expect(find.textContaining('-70 dBm'), findsOneWidget);
    await tester.tap(find.text('Telefonuna düdük çaldır'));
    await tester.pumpAndSettle();
    expect(emergency.done.last, 'ring beef0011');
  });

  test('trip explains route and delay', () {
    expect(_message().trip, endsWith('doğrudan'));
    expect(
      _message(hops: 3, delayMs: 5 * 60000).trip,
      endsWith('2 telefon üzerinden · 5 dk sonra geldi'),
    );
  });

  test('delivery text', () {
    final at = DateTime.fromMillisecondsSinceEpoch(1800000000000);
    final waiting = _message(own: true);
    expect(waiting.deliveryText(at), 'yolda');
    expect(waiting.deliveryText(at.add(const Duration(days: 4))), 'ulaşamadı');
    final done = _message(own: true, delivered: true);
    expect(done.deliveryText(at), 'ulaştı');
    expect(done.deliveryText(at, server: true), 'sunucuda');
  });

  testWidgets('the open room needs its rules accepted', (tester) async {
    final api = _FakeApi();
    await tester.pumpWidget(
      MaterialApp(home: YankiScreen(api: api, emergency: _FakeEmergency())),
    );
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(find.text('Açık oda'), 100);
    await tester.tap(find.text('Açık oda'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Vazgeç'));
    await tester.pumpAndSettle();
    expect(api.room, isFalse);
    await tester.tap(find.text('Açık oda'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Kabul ediyorum'));
    await tester.pumpAndSettle();
    expect(api.room, isTrue);
  });

  testWidgets('opens the open room and sends', (tester) async {
    final api = _FakeApi()..room = true;
    await tester.pumpWidget(MaterialApp(home: YankiScreen(api: api, emergency: _FakeEmergency())));
    await tester.pumpAndSettle();
    expect(find.text('1 telefonla bağlı.'), findsOneWidget);
    expect(find.text('İstek'), findsOneWidget);
    await tester.tap(find.text('Açık oda').first);
    await tester.pumpAndSettle();
    expect(find.text('Mehmet #BEEF'), findsOneWidget);
    await tester.enterText(find.byType(TextField), ' merhaba ');
    await tester.tap(find.byIcon(Icons.send));
    await tester.pumpAndSettle();
    expect(api.sent, ['open merhaba']);
    expect(api.opened, contains('open'));
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(api.opened.last, isNull);
  });

  testWidgets('request shows accept and block', (tester) async {
    final api = _FakeApi();
    await tester.pumpWidget(MaterialApp(home: YankiScreen(api: api, emergency: _FakeEmergency())));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Mehmet'));
    await tester.pumpAndSettle();
    expect(find.text('Engelle'), findsOneWidget);
    await tester.tap(find.text('Kabul et'));
    await tester.pumpAndSettle();
    expect(api.accepted, ['beef0011']);
  });

  testWidgets('signs in to a server', (tester) async {
    final api = _FakeApi(name: '');
    await tester.pumpWidget(MaterialApp(home: YankiScreen(api: api, emergency: _FakeEmergency())));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Kokpit sunucum var'));
    await tester.pumpAndSettle();
    final fields = find.byType(TextField);
    await tester.enterText(fields.at(0), 'kokpit.ornek.com');
    await tester.enterText(fields.at(1), 'can');
    await tester.enterText(fields.at(2), 'gizli');
    await tester.enterText(fields.at(3), '123456');
    await tester.tap(find.text('Bağlan'));
    await tester.pumpAndSettle();
    expect(api.signedIn, 'kokpit.ornek.com can gizli 123456');
  });

  testWidgets('asks for a name first', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: YankiScreen(
          api: _FakeApi(name: ''),
          emergency: _FakeEmergency(),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'Can');
    await tester.tap(find.text('Sunucusuz devam et'));
    await tester.pumpAndSettle();
    expect(find.text('Açık oda'), findsOneWidget);
  });
}

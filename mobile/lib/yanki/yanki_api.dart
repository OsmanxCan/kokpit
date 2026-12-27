import 'package:flutter/services.dart';

/// Talks to the native mesh service. The service keeps running without Flutter;
/// this class only reads its state and sends commands.
class YankiApi {
  static const _channel = MethodChannel('kokpit/yanki');
  static const _events = EventChannel('kokpit/yanki/events');

  /// 'status', 'chats', 'emergency', 'search' or 'link'.
  Stream<String> get events =>
      _events.receiveBroadcastStream().map((event) => event as String);

  Future<YankiStatus> status() async => YankiStatus.fromMap(
      (await _channel.invokeMapMethod<String, Object?>('status'))!);

  Future<List<Map<String, Object?>>> _list(String method, [Object? args]) async {
    final list = await _channel.invokeListMethod<Object?>(method, args);
    return [
      for (final item in list ?? const <Object?>[])
        (item! as Map).cast<String, Object?>(),
    ];
  }

  Future<List<Chat>> chats() async =>
      [for (final m in await _list('chats')) Chat.fromMap(m)];

  /// Newest first.
  Future<List<YankiMessage>> messages(String chat) async => [
        for (final m in await _list('messages', chat)) YankiMessage.fromMap(m),
      ];

  /// Contacts and blocked people.
  Future<List<Person>> contacts() async =>
      [for (final m in await _list('contacts')) Person.fromMap(m)];

  Future<Person?> person(String id) async {
    final m = await _channel.invokeMapMethod<String, Object?>('person', id);
    return m == null ? null : Person.fromMap(m);
  }

  Future<Group?> group(String id) async {
    final m = await _channel.invokeMapMethod<String, Object?>('group', id);
    return m == null ? null : Group.fromMap(m);
  }

  Future<void> send(String chat, String body) =>
      _channel.invokeMethod('send', {'chat': chat, 'body': body});

  /// Tells the native side which conversation is on screen; it is marked as
  /// read and sends no notifications. Null when there is none.
  Future<void> openChat(String? chat) => _channel.invokeMethod('openChat', chat);

  /// Connects this phone to a Kokpit account. The code is asked only once.
  Future<void> signIn({
    required String url,
    required String username,
    required String password,
    required String code,
  }) =>
      _channel.invokeMethod('signIn', {
        'url': url,
        'username': username,
        'password': password,
        'code': code,
      });

  Future<void> signOut() => _channel.invokeMethod('signOut');

  Future<String> myCode() async =>
      (await _channel.invokeMethod<String>('myCode'))!;

  /// Returns the id of the added person.
  Future<String> addByCode(String code) async =>
      (await _channel.invokeMethod<String>('addByCode', code))!;

  Future<void> addContact(String id) => _channel.invokeMethod('addContact', id);
  Future<void> block(String id) => _channel.invokeMethod('block', id);
  Future<void> unblock(String id) => _channel.invokeMethod('unblock', id);
  Future<void> rename(String id, String name) =>
      _channel.invokeMethod('rename', {'id': id, 'name': name});
  Future<void> verify(String id, {required bool on}) =>
      _channel.invokeMethod('verify', {'id': id, 'on': on});

  /// Returns the id of the new group.
  Future<String> createGroup(String title, List<String> members) async =>
      (await _channel.invokeMethod<String>(
        'createGroup',
        {'title': title, 'members': members},
      ))!;

  Future<void> addMembers(String id, List<String> members) =>
      _channel.invokeMethod('addMembers', {'id': id, 'members': members});
  Future<void> deleteMessages(String chat) =>
      _channel.invokeMethod('deleteMessages', chat);

  Future<List<String>> log() async =>
      await _channel.invokeListMethod<String>('log') ?? const [];

  Future<bool> requestPermissions() async =>
      await _channel.invokeMethod<bool>('requestPermissions') ?? false;

  Future<void> setName(String name) => _channel.invokeMethod('setName', name);
  Future<void> setOpenRoom({required bool on}) =>
      _channel.invokeMethod('setOpenRoom', on);
  Future<void> start() => _channel.invokeMethod('start');
  Future<void> stop() => _channel.invokeMethod('stop');
  Future<void> enableBluetooth() => _channel.invokeMethod('enableBluetooth');
  Future<void> openLocationSettings() =>
      _channel.invokeMethod('openLocationSettings');
  Future<void> openAppSettings() => _channel.invokeMethod('openAppSettings');
  Future<void> ignoreBattery() => _channel.invokeMethod('ignoreBattery');
}

class YankiStatus {
  YankiStatus.fromMap(Map<String, Object?> m)
      : name = m['name']! as String,
        openRoom = m['openRoom'] as bool? ?? false,
        running = m['running']! as bool,
        supported = m['supported']! as bool,
        bluetoothOn = m['bluetoothOn']! as bool,
        locationNeeded = m['locationNeeded']! as bool,
        locationForScan = m['locationForScan'] as bool? ?? false,
        permissions = m['permissions']! as bool,
        batteryIgnored = m['batteryIgnored']! as bool,
        advertising = m['advertising']! as bool,
        scanning = m['scanning']! as bool,
        connected = (m['connected']! as List).cast<String>(),
        nearby = [
          for (final item in m['nearby']! as List)
            NearbyPhone.fromMap((item as Map).cast<String, Object?>()),
        ],
        account = m['account'] == null
            ? null
            : Account.fromMap((m['account']! as Map).cast<String, Object?>()),
        device = m['device']! as String;

  final String name;

  /// The user takes part in the room everyone nearby can read.
  final bool openRoom;
  final bool running;
  final bool supported;
  final bool bluetoothOn;
  final bool locationNeeded;

  /// Before Android 12, Bluetooth asks for the location permission.
  final bool locationForScan;
  final bool permissions;
  final bool batteryIgnored;
  final bool advertising;
  final bool scanning;
  final List<String> connected;
  final List<NearbyPhone> nearby;

  /// Null when Yankı is used without a server.
  final Account? account;
  final String device;
}

class Account {
  Account.fromMap(Map<String, Object?> m)
      : url = m['url']! as String,
        username = m['username']! as String,
        displayName = m['displayName']! as String,
        problem = m['problem'] as String?;

  final String url;
  final String username;
  final String displayName;

  /// Null while the connection is fine.
  final String? problem;
}

class NearbyPhone {
  NearbyPhone.fromMap(Map<String, Object?> m)
      : node = m['node']! as String,
        rssi = m['rssi']! as int;

  final String node;
  final int rssi;
}

enum ChatKind { open, server, group, contact, request }

class Chat {
  Chat.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        title = m['title']! as String,
        kind = ChatKind.values.byName(m['kind']! as String),
        unread = m['unread']! as int,
        lastBody = m['lastBody'] as String?,
        lastOwn = m['lastOwn']! as bool,
        lastAt = m['lastAt'] == null
            ? null
            : DateTime.fromMillisecondsSinceEpoch(m['lastAt']! as int),
        verified = m['verified']! as bool;

  static const openRoom = 'open';

  final String id;
  final String title;
  final ChatKind kind;
  final int unread;
  final String? lastBody;
  final bool lastOwn;
  final DateTime? lastAt;
  final bool verified;

  /// Id of the person or group behind this conversation.
  String get target => id.substring(2);
}

enum Trust { seen, request, contact, blocked }

class Person {
  Person.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        name = m['name']! as String,
        shownName = m['shownName']! as String,
        alias = m['alias']! as String,
        trust = Trust.values.byName(m['trust']! as String),
        verified = m['verified']! as bool,
        safetyCode = m['safetyCode'] as String? ?? '';

  final String id;

  /// The name they chose.
  final String name;
  final String shownName;

  /// The name given on this phone, or empty.
  final String alias;
  final Trust trust;
  final bool verified;

  /// Only filled by [YankiApi.person].
  final String safetyCode;
}

class Group {
  Group.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        title = m['title']! as String,
        members = [
          for (final item in m['members']! as List)
            (
              id: (item as Map)['id']! as String,
              name: item['name']! as String,
            ),
        ];

  final String id;
  final String title;
  final List<({String id, String name})> members;
}

class YankiMessage {
  YankiMessage.fromMap(Map<String, Object?> m)
      : id = m['id']! as String,
        senderId = m['senderId']! as String,
        senderName = m['senderName']! as String,
        known = m['known']! as bool,
        body = m['body']! as String,
        createdAt =
            DateTime.fromMillisecondsSinceEpoch(m['createdAt']! as int),
        receivedAt =
            DateTime.fromMillisecondsSinceEpoch(m['receivedAt']! as int),
        hops = m['hops']! as int,
        own = m['own']! as bool,
        delivered = m['delivered']! as bool;

  final String id;
  final String senderId;
  final String senderName;

  /// The sender is in our contacts. Anyone can pick any name, so others get
  /// their short code shown next to it.
  final bool known;
  final String body;
  final DateTime createdAt;
  final DateTime receivedAt;

  /// 1 when it came straight from the sender's phone.
  final int hops;
  final bool own;

  /// Private messages: the other phone has it. Server chats: the server has it.
  final bool delivered;

  /// Packets are carried for this long.
  static const lifetime = Duration(hours: 72);

  String get shortCode => senderId.substring(0, 4).toUpperCase();

  /// What happened to our own message.
  String deliveryText(DateTime now, {bool server = false}) {
    if (delivered) return server ? 'sunucuda' : 'ulaştı';
    if (server) return 'yolda';
    return now.difference(createdAt) > lifetime ? 'ulaşamadı' : 'yolda';
  }

  /// How the message travelled, for example "14:05 · doğrudan · 3 sn sonra geldi".
  String get trip {
    final time = clock(createdAt);
    if (own) return time;
    final route = hops == 1 ? 'doğrudan' : '${hops - 1} telefon üzerinden';
    final delay = receivedAt.difference(createdAt);
    if (delay.inSeconds < 2) return '$time · $route';
    return '$time · $route · ${duration(delay)} sonra geldi';
  }

  static String clock(DateTime t) => '${_two(t.hour)}:${_two(t.minute)}';

  static String _two(int n) => n.toString().padLeft(2, '0');

  static String duration(Duration d) {
    if (d.inMinutes < 1) return '${d.inSeconds} sn';
    if (d.inHours < 1) return '${d.inMinutes} dk';
    if (d.inDays < 1) return '${d.inHours} sa';
    return '${d.inDays} gün';
  }
}

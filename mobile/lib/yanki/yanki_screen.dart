import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'account_screen.dart';
import 'chat_screen.dart';
import 'common.dart';
import 'diagnostics_screen.dart';
import 'emergency_api.dart';
import 'emergency_screen.dart';
import 'people_screens.dart';
import 'yanki_api.dart';

/// All conversations, and the switch that turns the mesh on.
class YankiScreen extends StatefulWidget {
  const YankiScreen({
    super.key,
    this.api,
    this.emergency,
    this.events,
    this.onLocked,
  });

  final YankiApi? api;
  final EmergencyApi? emergency;

  /// Shared events of [YankiApi]; there may be only one native listener.
  final Stream<String>? events;

  /// Whether only the emergency may be visible, over the lock screen.
  final ValueChanged<bool>? onLocked;

  @override
  State<YankiScreen> createState() => _YankiScreenState();
}

class _YankiScreenState extends State<YankiScreen> with WidgetsBindingObserver {
  late final YankiApi _api = widget.api ?? YankiApi();

  /// One native listener shared with the screens opened from here.
  late final Stream<String> _events =
      widget.events ?? _api.events.asBroadcastStream();
  StreamSubscription<String>? _subscription;
  YankiStatus? _status;
  List<Chat> _chats = const [];
  late final EmergencyApi _emergencyApi = widget.emergency ?? EmergencyApi();
  Emergency? _emergency;
  bool _emergencyOpen = false;
  Timer? _unlock;
  static const _emergencyRoute = 'emergency';
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _subscription = _events.listen((event) {
      unawaited(switch (event) {
        'chats' => _loadChats(),
        'emergency' => _loadEmergency(),
        'status' => _loadStatus(),
        _ => Future<void>.value(),
      });
    });
    unawaited(_load());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_subscription?.cancel());
    _unlock?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    // Permissions and switches may have changed in the system settings.
    if (state == AppLifecycleState.resumed) unawaited(_load());
  }

  Future<void> _load() async {
    await _loadEmergency();
    await _loadStatus();
    await _loadChats();
  }

  Future<void> _loadEmergency() async {
    final before = _emergency;
    final now = await _emergencyApi.state();
    if (!mounted) return;
    setState(() => _emergency = now);
    if (now.locked != (before?.locked ?? false)) {
      widget.onLocked?.call(now.locked);
    }
    if (now.locked) {
      // Conversations must not be visible over the lock screen; build() shows
      // the emergency instead. Android doesn't tell when the user unlocks.
      Navigator.of(context).popUntil((route) => route.isFirst);
      _unlock?.cancel();
      _unlock = Timer(const Duration(seconds: 3), _loadEmergency);
      return;
    }
    final asks = now.state == EmergencyState.asking &&
        before?.state != EmergencyState.asking;
    final unlocked = now.active && (before?.locked ?? false);
    if (asks || unlocked || now.wanted) _openEmergency();
  }

  void _openEmergency() {
    final navigator = Navigator.of(context);
    if (_emergencyOpen) {
      navigator.popUntil((route) => route.settings.name == _emergencyRoute);
      return;
    }
    navigator.popUntil((route) => route.isFirst);
    _emergencyOpen = true;
    // Not awaited: the caller goes on loading below the emergency screen.
    unawaited(
      navigator
          .push(
        MaterialPageRoute<void>(
          settings: const RouteSettings(name: _emergencyRoute),
          builder: (_) => EmergencyScreen(
            api: _api,
            emergency: _emergencyApi,
            events: _events,
          ),
        ),
      )
          .then((_) {
        _emergencyOpen = false;
        if (mounted) unawaited(_load());
      }),
    );
  }

  Future<void> _loadStatus() async {
    final status = await _api.status();
    if (mounted) setState(() => _status = status);
  }

  Future<void> _loadChats() async {
    final chats = await _api.chats();
    chats.sort((a, b) {
      // The open room stays on top; the rest is ordered by the last message.
      if (a.kind == ChatKind.open) return -1;
      if (b.kind == ChatKind.open) return 1;
      return (b.lastAt ?? DateTime(0)).compareTo(a.lastAt ?? DateTime(0));
    });
    if (mounted) setState(() => _chats = chats);
  }

  Future<void> _toggle(bool on) async {
    if (_busy) return;
    setState(() => _busy = true);
    await attempt(context, () async {
      if (!on) {
        await _api.stop();
      } else if (await _api.requestPermissions()) {
        await _api.start();
      } else {
        throw PlatformException(
          code: 'permission',
          message: 'İzin olmadan yakındaki telefonlar bulunamaz. '
              'Uygulama ayarlarından izin verebilirsin.',
        );
      }
    });
    await _loadStatus();
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _open(Widget screen) async {
    await Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => screen));
    await _load();
  }

  Future<void> _openChat(Chat chat) =>
      _open(ChatScreen(api: _api, events: _events, chat: chat));

  @override
  Widget build(BuildContext context) {
    if (_emergency?.locked ?? false) {
      return EmergencyScreen(
        api: _api,
        emergency: _emergencyApi,
        events: _events,
        locked: true,
      );
    }
    final status = _status;
    if (status == null) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (status.name.isEmpty) {
      return _NameScreen(
        onServer: () => _open(AccountScreen(api: _api)),
        onSave: (name) async {
          if (await attempt(context, () => _api.setName(name))) await _load();
        },
      );
    }
    return Scaffold(
      appBar: AppBar(
        title: const Text('Yankı'),
        actions: [
          IconButton(
            tooltip: 'Kişiler',
            icon: const Icon(Icons.people_outline),
            onPressed: () =>
                _open(PeopleScreen(api: _api, myName: status.name)),
          ),
          IconButton(
            tooltip: 'Tanılama',
            icon: const Icon(Icons.monitor_heart_outlined),
            onPressed: () => _open(DiagnosticsScreen(api: _api)),
          ),
          Switch(
            value: status.running,
            onChanged: status.supported && !_busy ? _toggle : null,
          ),
          const SizedBox(width: 12),
        ],
      ),
      floatingActionButton: FloatingActionButton.extended(
        icon: const Icon(Icons.group_add_outlined),
        label: const Text('Yeni grup'),
        onPressed: () => _open(GroupScreen(api: _api)),
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.only(bottom: 96),
          children: [
            _StatusCard(
              status: status,
              onEnableBluetooth: () => attempt(context, _api.enableBluetooth),
              onLocation: () => attempt(context, _api.openLocationSettings),
              onBattery: () => attempt(context, _api.ignoreBattery),
            ),
            ListTile(
              leading: Icon(
                Icons.sos,
                color: Theme.of(context).colorScheme.error,
              ),
              title: const Text('Acil durum'),
              subtitle: Text(
                (_emergency?.active ?? false)
                    ? 'Yardım işareti gönderiliyor'
                    : (_emergency?.ready ?? false)
                        ? 'İyiyim, yardım lazım, kim nasıl'
                        : 'Telefonunu depreme hazırla',
              ),
              onTap: _openEmergency,
            ),
            ListTile(
              leading: Icon(
                status.account == null
                    ? Icons.cloud_off_outlined
                    : status.account!.problem == null
                        ? Icons.cloud_done_outlined
                        : Icons.cloud_sync_outlined,
              ),
              title: Text(status.account?.displayName ?? 'Kokpit sunucusu yok'),
              subtitle: Text(
                status.account == null
                    ? 'Sunucun varsa bağla'
                    : status.account!.problem ?? 'Sunucuya bağlı',
              ),
              onTap: () => _open(AccountScreen(api: _api)),
            ),
            const Divider(height: 8),
            for (final chat in _chats)
              _ChatTile(chat: chat, onTap: () => _openChat(chat)),
            if (_chats.length <= 1)
              const Padding(
                padding: EdgeInsets.all(24),
                child: Text(
                  'Özel konuşmak için önce kişi ekle: açık odada birinin '
                  'mesajına dokun veya Kişiler ekranından kodunu paylaş.',
                  textAlign: TextAlign.center,
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _ChatTile extends StatelessWidget {
  const _ChatTile({required this.chat, required this.onTap});

  final Chat chat;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final last = chat.lastBody;
    final subtitle = switch (chat.kind) {
      ChatKind.request => last ?? 'Seninle konuşmak istiyor',
      ChatKind.open when last == null => 'Yakındaki herkes okuyabilir',
      _ when last == null => 'Henüz mesaj yok',
      _ => chat.lastOwn ? 'Sen: $last' : last!,
    };
    final at = chat.lastAt;
    return ListTile(
      leading: CircleAvatar(
        child: Icon(switch (chat.kind) {
          ChatKind.open => Icons.campaign_outlined,
          ChatKind.group => Icons.group_outlined,
          ChatKind.server => Icons.cloud_outlined,
          ChatKind.request => Icons.person_add_alt,
          ChatKind.contact => Icons.person_outline,
        }),
      ),
      title: Row(
        children: [
          Flexible(child: Text(chat.title, overflow: TextOverflow.ellipsis)),
          if (chat.verified) ...[
            const SizedBox(width: 4),
            const Icon(Icons.verified_user, size: 16),
          ],
          if (chat.kind == ChatKind.request) ...[
            const SizedBox(width: 8),
            const Badge(label: Text('İstek')),
          ],
        ],
      ),
      subtitle: Text(subtitle, maxLines: 1, overflow: TextOverflow.ellipsis),
      trailing: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        crossAxisAlignment: CrossAxisAlignment.end,
        children: [
          if (at != null) Text(YankiMessage.clock(at)),
          if (chat.unread > 0) ...[
            const SizedBox(height: 4),
            Badge(label: Text('${chat.unread}')),
          ],
        ],
      ),
      onTap: onTap,
    );
  }
}

class _StatusCard extends StatelessWidget {
  const _StatusCard({
    required this.status,
    required this.onEnableBluetooth,
    required this.onLocation,
    required this.onBattery,
  });

  final YankiStatus status;
  final VoidCallback onEnableBluetooth;
  final VoidCallback onLocation;
  final VoidCallback onBattery;

  @override
  Widget build(BuildContext context) {
    final (String text, String? button, VoidCallback? action) = switch (status) {
      YankiStatus(supported: false) => ('Bu telefonda Bluetooth yok', null, null),
      YankiStatus(running: false) => (
          'Kapalı. Sağ üstteki anahtarla aç.',
          null,
          null
        ),
      YankiStatus(bluetoothOn: false) => (
          'Bluetooth kapalı. Uçak modunda da ayrıca açabilirsin.',
          'Aç',
          onEnableBluetooth
        ),
      YankiStatus(locationNeeded: true) => (
          'Bu Android sürümünde telefonları bulmak için konumun açık olması gerekiyor.',
          'Ayarlar',
          onLocation
        ),
      YankiStatus(batteryIgnored: false) => (
          '${_people()} Ekran kapalıyken de çalışması için pil kısıtlamasını kaldır.',
          'Kaldır',
          onBattery
        ),
      _ => (_people(), null, null),
    };
    final scheme = Theme.of(context).colorScheme;
    return Container(
      width: double.infinity,
      margin: const EdgeInsets.fromLTRB(12, 4, 12, 4),
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
      decoration: BoxDecoration(
        color: status.connected.isEmpty
            ? scheme.surfaceContainerHigh
            : scheme.primaryContainer,
        borderRadius: BorderRadius.circular(16),
      ),
      child: Row(
        children: [
          Expanded(child: Text(text)),
          if (button != null) ...[
            const SizedBox(width: 8),
            FilledButton.tonal(onPressed: action, child: Text(button)),
          ],
        ],
      ),
    );
  }

  String _people() {
    final n = status.connected.length;
    if (n > 0) return '$n telefonla bağlı.';
    if (status.nearby.isNotEmpty) {
      return '${status.nearby.length} telefon bulundu, bağlanılıyor…';
    }
    return 'Yakında telefon aranıyor…';
  }
}

class _NameScreen extends StatefulWidget {
  const _NameScreen({required this.onSave, required this.onServer});

  final Future<void> Function(String name) onSave;
  final VoidCallback onServer;

  @override
  State<_NameScreen> createState() => _NameScreenState();
}

class _NameScreenState extends State<_NameScreen> {
  final _name = TextEditingController();

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        body: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(24, 48, 24, 24),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  'Yankı',
                  style: Theme.of(context).textTheme.headlineMedium,
                ),
                const SizedBox(height: 8),
                const Text(
                  'İnternet olmadan yakındaki telefonlarla mesajlaş. '
                  'Hesap gerekmez; diğerleri seni bu adla görür. Kokpit '
                  'sunucusunu sonra da bağlayabilirsin.',
                ),
                const SizedBox(height: 24),
                TextField(
                  controller: _name,
                  autofocus: true,
                  maxLength: 25,
                  textCapitalization: TextCapitalization.words,
                  decoration: const InputDecoration(
                    labelText: 'Adın',
                    border: OutlineInputBorder(),
                  ),
                  onSubmitted: widget.onSave,
                ),
                const SizedBox(height: 8),
                FilledButton(
                  onPressed: () => widget.onSave(_name.text),
                  child: const Text('Sunucusuz devam et'),
                ),
                const SizedBox(height: 8),
                OutlinedButton.icon(
                  icon: const Icon(Icons.cloud_outlined),
                  label: const Text('Kokpit sunucum var'),
                  onPressed: widget.onServer,
                ),
              ],
            ),
          ),
        ),
      );
}

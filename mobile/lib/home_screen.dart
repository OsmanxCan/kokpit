import 'dart:async';

import 'package:flutter/material.dart';

import 'kokpit/kokpit_api.dart';
import 'kokpit/kokpit_screen.dart';
import 'yanki/common.dart';
import 'yanki/emergency_api.dart';
import 'yanki/yanki_api.dart';
import 'yanki/yanki_screen.dart';

/// With a Kokpit account: the server's apps and Yankı side by side. Without
/// one: only Yankı.
class HomeScreen extends StatefulWidget {
  const HomeScreen({super.key, this.yanki, this.emergency, this.kokpit});

  final YankiApi? yanki;
  final EmergencyApi? emergency;
  final KokpitApi? kokpit;

  @override
  State<HomeScreen> createState() => _HomeScreenState();
}

class _HomeScreenState extends State<HomeScreen> {
  late final YankiApi _yanki = widget.yanki ?? YankiApi();
  late final KokpitApi _kokpit = widget.kokpit ?? KokpitApi();

  /// One native listener shared by all screens.
  late final Stream<String> _events = _yanki.events.asBroadcastStream();
  StreamSubscription<String>? _subscription;

  /// Address of the connected server; another one starts its screen afresh.
  String? _account;
  bool _locked = false;
  int _tab = 0;

  @override
  void initState() {
    super.initState();
    _subscription = _events.listen((event) {
      if (event == 'status') unawaited(_loadAccount());
      if (event == 'link') unawaited(_followLink());
    });
    unawaited(_loadAccount().then((_) => _followLink()));
  }

  @override
  void dispose() {
    unawaited(_subscription?.cancel());
    super.dispose();
  }

  Future<void> _loadAccount() async {
    final account = (await _yanki.status()).account;
    final id = account == null ? null : '${account.url} ${account.username}';
    if (mounted && id != _account) {
      setState(() {
        _account = id;
        _tab = 0;
      });
    }
  }

  /// A Kokpit notification was tapped, or a person's QR code was read.
  Future<void> _followLink() async {
    final link = await _kokpit.takeLink();
    if (link == null || !mounted) return;
    if (link.startsWith('kokpit:')) return _addPerson(link);
    if (_account == null || !link.startsWith('/')) return;
    Navigator.of(context).popUntil((route) => route.isFirst);
    setState(() => _tab = 0);
    await attempt(context, () async {
      final me = await _kokpit.me();
      if (mounted) await openPage(context, _kokpit, me, link);
    });
  }

  /// Any web page can open such an address, so nobody is added unasked.
  Future<void> _addPerson(String code) async {
    final go = await confirm(
      context,
      title: 'Kişi eklensin mi?',
      text: 'Bu karekodu yanındaki kişinin telefonundan okuttuysan ekle. '
          'Eklersen özel ve şifreli konuşabilirsiniz.',
      button: 'Ekle',
    );
    if (!go || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    if (await attempt(context, () => _yanki.addByCode(code))) {
      messenger.showSnackBar(
        const SnackBar(content: Text('Eklendi. Adı ilk buluşmada gelir.')),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final yanki = YankiScreen(
      // Keeps its state when the account comes or goes.
      key: const ValueKey('yanki'),
      api: _yanki,
      emergency: widget.emergency,
      events: _events,
      onServerChats: () =>
          attempt(context, () => _kokpit.openPanel('/sohbet')),
      onLocked: (locked) => setState(() => _locked = locked),
    );
    final both = _account != null;
    // Over the lock screen only the emergency may show, which Yankı does.
    final index = both && !_locked ? _tab : 1;
    return Scaffold(
      body: IndexedStack(
        index: index,
        children: [
          if (both)
            KokpitScreen(key: ValueKey(_account), api: _kokpit)
          else
            const SizedBox.shrink(),
          yanki,
        ],
      ),
      bottomNavigationBar: !both || _locked
          ? null
          : NavigationBar(
              selectedIndex: _tab,
              onDestinationSelected: (i) => setState(() => _tab = i),
              destinations: const [
                NavigationDestination(
                  icon: Icon(Icons.apps),
                  label: 'Kokpit',
                ),
                NavigationDestination(
                  icon: Icon(Icons.forum_outlined),
                  label: 'Yankı ve acil durum',
                ),
              ],
            ),
    );
  }
}

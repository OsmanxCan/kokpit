import 'dart:async';

import 'package:flutter/material.dart';

import 'common.dart';
import 'people_screens.dart';
import 'search_api.dart';
import 'yanki_api.dart';

/// The groups that can be asked at once whether everyone is fine.
class RollCallsScreen extends StatefulWidget {
  const RollCallsScreen({
    super.key,
    required this.yanki,
    required this.api,
    required this.events,
  });

  final YankiApi yanki;
  final SearchApi api;
  final Stream<String> events;

  @override
  State<RollCallsScreen> createState() => _RollCallsScreenState();
}

class _RollCallsScreenState extends State<RollCallsScreen> {
  List<RollCallSummary>? _groups;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final groups = await widget.api.rollCalls();
    if (mounted) setState(() => _groups = groups);
  }

  Future<void> _open(Widget screen) async {
    await Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => screen));
    await _load();
  }

  @override
  Widget build(BuildContext context) {
    final groups = _groups;
    return Scaffold(
      appBar: AppBar(title: const Text('Bina yoklaması')),
      body: SafeArea(
        child: groups == null
            ? const Center(child: CircularProgressIndicator())
            : ListView(
                padding: const EdgeInsets.only(bottom: 32),
                children: [
                  const Padding(
                    padding: EdgeInsets.all(16),
                    child: Text(
                      'Komşularınla veya ailenle bir grup kurun. Herkes '
                      'dairesini ve kaç kişi olduğunu önceden yazar; depremden '
                      'sonra kimden haber alınamadığı tek ekranda görünür. '
                      'Bilgiler şifrelidir, sadece grup üyeleri görür.',
                    ),
                  ),
                  for (final g in groups)
                    ListTile(
                      leading: const Icon(Icons.apartment),
                      title: Text(g.title),
                      subtitle: Text(
                        g.ready
                            ? '${g.ok} / ${g.members} iyi'
                                '${g.help > 0 ? ', ${g.help} yardım bekliyor' : ''}'
                            : 'Daireni henüz yazmadın',
                      ),
                      trailing: const Icon(Icons.chevron_right),
                      onTap: () => _open(
                        RollCallScreen(
                          api: widget.api,
                          events: widget.events,
                          group: g.id,
                        ),
                      ),
                    ),
                  ListTile(
                    leading: const Icon(Icons.group_add_outlined),
                    title: const Text('Yeni grup'),
                    subtitle: const Text('Örneğin apartmanının adıyla'),
                    onTap: () => _open(GroupScreen(api: widget.yanki)),
                  ),
                ],
              ),
      ),
    );
  }
}

/// How the members of one group are.
class RollCallScreen extends StatefulWidget {
  const RollCallScreen({
    super.key,
    required this.api,
    required this.events,
    required this.group,
  });

  final SearchApi api;
  final Stream<String> events;
  final String group;

  @override
  State<RollCallScreen> createState() => _RollCallScreenState();
}

class _RollCallScreenState extends State<RollCallScreen> {
  StreamSubscription<String>? _subscription;
  RollCall? _call;

  @override
  void initState() {
    super.initState();
    _subscription = widget.events.listen((event) {
      if (event == 'search' || event == 'emergency' || event == 'chats') {
        unawaited(_load());
      }
    });
    unawaited(_load());
  }

  @override
  void dispose() {
    unawaited(_subscription?.cancel());
    super.dispose();
  }

  Future<void> _load() async {
    final call = await widget.api.rollCall(widget.group);
    if (mounted) setState(() => _call = call);
  }

  Future<void> _do(Future<void> Function() action) async {
    await attempt(context, action);
    await _load();
  }

  Future<void> _start() async {
    final go = await confirm(
      context,
      title: 'Yoklama başlatılsın mı?',
      text: 'Bütün üyelerin telefonu sesli olarak "İyi misin?" diye sorar. '
          'Gereksiz yere kullanma.',
      button: 'Başlat',
    );
    if (go) await _do(() => widget.api.startRollCall(widget.group));
  }

  Future<void> _edit(RollCallRow mine) => showDialog<void>(
        context: context,
        builder: (_) => _HouseholdDialog(
          api: widget.api,
          group: widget.group,
          mine: mine,
        ),
      ).then((_) => _load());

  Future<void> _about(RollCallRow r) => showModalBottomSheet<void>(
        context: context,
        showDragHandle: true,
        builder: (sheet) => SafeArea(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              ListTile(
                title: Text(r.name),
                subtitle: const Text(
                  'Telefonundan haber yoksa gördüğünü sen bildir; bütün grup '
                  'görür.',
                ),
              ),
              ListTile(
                leading: const Icon(Icons.check_circle_outline, color: _green),
                title: const Text('Gördüm, iyi'),
                onTap: () {
                  Navigator.of(sheet).pop();
                  unawaited(
                    _do(
                      () => widget.api.mark(widget.group, r.id, fine: true),
                    ),
                  );
                },
              ),
              ListTile(
                leading: Icon(
                  Icons.sos,
                  color: Theme.of(context).colorScheme.error,
                ),
                title: const Text('Yardım lazım'),
                onTap: () {
                  Navigator.of(sheet).pop();
                  unawaited(
                    _do(
                      () => widget.api.mark(widget.group, r.id, fine: false),
                    ),
                  );
                },
              ),
            ],
          ),
        ),
      );

  @override
  Widget build(BuildContext context) {
    final call = _call;
    if (call == null) {
      return Scaffold(
        appBar: AppBar(),
        body: const Center(child: CircularProgressIndicator()),
      );
    }
    final mine = call.mine;
    final ok = call.rows.where((r) => r.state == RollCallState.ok).length;
    final now = DateTime.now();
    return Scaffold(
      appBar: AppBar(title: Text(call.title)),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.only(bottom: 32),
          children: [
            Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    '$ok / ${call.rows.length} iyi',
                    style: Theme.of(context).textTheme.headlineSmall,
                  ),
                  if (call.peopleMissing > 0)
                    Text('${call.peopleMissing} kişiden haber yok'),
                  if (call.calledAt != null)
                    Text(
                      'Son yoklama: ${call.calledBy}, '
                      '${YankiMessage.duration(now.difference(call.calledAt!))} '
                      'önce',
                    ),
                  const SizedBox(height: 12),
                  FilledButton.icon(
                    icon: const Icon(Icons.campaign_outlined),
                    label: const Text('Yoklama başlat'),
                    onPressed: _start,
                  ),
                ],
              ),
            ),
            if (mine != null)
              ListTile(
                leading: const Icon(Icons.home_outlined),
                title: Text(mine.flat ?? 'Daireni yaz'),
                subtitle: Text(
                  mine.flat == null
                      ? 'Depremden önce doldur; komşuların nerede '
                          'arayacağını bilsin'
                      : '${mine.people} kişi'
                          '${mine.note!.isEmpty ? '' : ', ${mine.note}'}',
                ),
                trailing: const Icon(Icons.edit_outlined),
                onTap: () => _edit(mine),
              ),
            const Divider(),
            for (final r in call.rows)
              ListTile(
                leading: Icon(
                  switch (r.state) {
                    RollCallState.ok => Icons.check_circle_outline,
                    RollCallState.unknown => Icons.help_outline,
                    _ => Icons.sos,
                  },
                  color: switch (r.state) {
                    RollCallState.ok => _green,
                    RollCallState.unknown =>
                      Theme.of(context).colorScheme.outline,
                    _ => Theme.of(context).colorScheme.error,
                  },
                ),
                title: Text(r.flat == null ? r.name : '${r.flat}, ${r.name}'),
                subtitle: Text(
                  [
                    [
                      r.state.text,
                      if (r.at != null)
                        '${YankiMessage.duration(now.difference(r.at!))} önce',
                      if (r.by != null) 'bildiren: ${r.by}',
                    ].join(', '),
                    if (r.said.isNotEmpty) r.said,
                    if (r.people != null)
                      '${r.people} kişi yaşıyor'
                          '${r.note!.isEmpty ? '' : ', ${r.note}'}',
                  ].join('\n'),
                ),
                onTap: r.me ? null : () => _about(r),
              ),
          ],
        ),
      ),
    );
  }
}

const _green = Color(0xFF1B7A43);

class _HouseholdDialog extends StatefulWidget {
  const _HouseholdDialog({
    required this.api,
    required this.group,
    required this.mine,
  });

  final SearchApi api;
  final String group;
  final RollCallRow mine;

  @override
  State<_HouseholdDialog> createState() => _HouseholdDialogState();
}

class _HouseholdDialogState extends State<_HouseholdDialog> {
  late final _flat = TextEditingController(text: widget.mine.flat);
  late final _note = TextEditingController(text: widget.mine.note);
  late int _people = widget.mine.people ?? 1;

  @override
  void dispose() {
    _flat.dispose();
    _note.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final saved = await attempt(
      context,
      () => widget.api.setHousehold(
        widget.group,
        flat: _flat.text,
        people: _people,
        note: _note.text,
      ),
    );
    if (saved && mounted) Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        scrollable: true,
        title: const Text('Dairen'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            TextField(
              controller: _flat,
              maxLength: 25,
              decoration: const InputDecoration(
                labelText: 'Kat ve daire',
                hintText: '3. kat 7',
              ),
            ),
            Row(
              children: [
                const Expanded(child: Text('Kaç kişi yaşıyor?')),
                IconButton(
                  tooltip: 'Azalt',
                  icon: const Icon(Icons.remove),
                  onPressed:
                      _people > 1 ? () => setState(() => _people--) : null,
                ),
                Text('$_people'),
                IconButton(
                  tooltip: 'Artır',
                  icon: const Icon(Icons.add),
                  onPressed:
                      _people < 50 ? () => setState(() => _people++) : null,
                ),
              ],
            ),
            TextField(
              controller: _note,
              maxLength: 90,
              decoration: const InputDecoration(
                labelText: 'Not (isteğe bağlı)',
                hintText: 'Arka odada uyuyoruz, evde kedi var',
              ),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Vazgeç'),
          ),
          FilledButton(onPressed: _save, child: const Text('Kaydet')),
        ],
      );
}

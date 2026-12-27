import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../legal.dart';
import 'common.dart';
import 'qr_view.dart';
import 'roll_call_screen.dart';
import 'search_api.dart';
import 'yanki_api.dart';

/// Contacts, and ways to add new ones.
class PeopleScreen extends StatefulWidget {
  const PeopleScreen({
    super.key,
    required this.api,
    required this.myName,
    this.search,
  });

  final YankiApi api;
  final String myName;
  final SearchApi? search;

  @override
  State<PeopleScreen> createState() => _PeopleScreenState();
}

class _PeopleScreenState extends State<PeopleScreen> {
  late String _myName = widget.myName;
  List<Person> _people = const [];

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final people = await widget.api.contacts();
    people.sort(
      (a, b) => a.shownName.toLowerCase().compareTo(b.shownName.toLowerCase()),
    );
    if (mounted) setState(() => _people = people);
  }

  Future<void> _copyCode() async {
    final code = await widget.api.myCode();
    await Clipboard.setData(ClipboardData(text: code));
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Kodun kopyalandı. Eklemesini istediğin kişiye gönder.'),
        ),
      );
    }
  }

  Future<void> _showQr() async {
    final code = await widget.api.myCode();
    if (!mounted) return;
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        scrollable: true,
        title: Text(_myName),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            QrView(
              api: widget.search ?? SearchApi(),
              text: code,
              label: 'Seni ekleme karekodu',
              size: 248,
            ),
            const SizedBox(height: 12),
            const Text(
              'Karşıdaki kamerasıyla okutsun; Kokpit açılıp seni eklemeyi '
              'sorar. Kamerası açmazsa çıkan yazıyı kopyalayıp "Kodla ekle"ye '
              'yapıştırsın.',
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Kapat'),
          ),
        ],
      ),
    );
  }

  Future<void> _addByCode() async {
    final code = await askText(
      context,
      title: 'Kodla ekle',
      label: 'Karşıdakinin kodu',
      maxLength: 200,
    );
    if (code == null || code.isEmpty || !mounted) return;
    await attempt(context, () => widget.api.addByCode(code));
    await _load();
  }

  Future<void> _changeName() async {
    final name = await askText(
      context,
      title: 'Adın',
      label: 'Diğerleri seni bu adla görür',
      initial: _myName,
    );
    if (name == null || !mounted) return;
    if (await attempt(context, () => widget.api.setName(name)) && mounted) {
      setState(() => _myName = name);
    }
  }

  Future<void> _openPerson(Person person) async {
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => PersonScreen(api: widget.api, id: person.id),
      ),
    );
    await _load();
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Kişiler')),
        body: SafeArea(
          child: ListView(
            children: [
              ListTile(
                leading: const Icon(Icons.badge_outlined),
                title: Text(_myName),
                subtitle: const Text('Adını değiştir'),
                onTap: _changeName,
              ),
              ListTile(
                leading: const Icon(Icons.qr_code_2),
                title: const Text('Karekodumu göster'),
                subtitle: const Text('Yanındaki biri kamerasıyla seni eklesin'),
                onTap: _showQr,
              ),
              ListTile(
                leading: const Icon(Icons.copy),
                title: const Text('Kodumu kopyala'),
                subtitle:
                    const Text('Uzaktaki biri seni bu kodla ekleyebilir'),
                onTap: _copyCode,
              ),
              ListTile(
                leading: const Icon(Icons.person_add_alt),
                title: const Text('Kodla ekle'),
                subtitle: const Text('Sana gönderilen kodu yapıştır'),
                onTap: _addByCode,
              ),
              const Divider(),
              if (_people.isEmpty)
                const Padding(
                  padding: EdgeInsets.all(24),
                  child: Text('Henüz kişi yok', textAlign: TextAlign.center),
                ),
              for (final person in _people)
                ListTile(
                  leading: const CircleAvatar(child: Icon(Icons.person_outline)),
                  title: Text(person.shownName),
                  subtitle: switch (person) {
                    Person(trust: Trust.blocked) => const Text('Engellendi'),
                    Person(verified: true) => const Text('Doğrulandı'),
                    _ => null,
                  },
                  onTap: () => _openPerson(person),
                ),
            ],
          ),
        ),
      );
}

/// One person: name, safety code, adding and blocking.
class PersonScreen extends StatefulWidget {
  const PersonScreen({super.key, required this.api, required this.id});

  final YankiApi api;
  final String id;

  @override
  State<PersonScreen> createState() => _PersonScreenState();
}

class _PersonScreenState extends State<PersonScreen> {
  Person? _person;

  YankiApi get _api => widget.api;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final person = await _api.person(widget.id);
    if (mounted) setState(() => _person = person);
  }

  Future<void> _do(Future<void> Function() action) async {
    await attempt(context, action);
    await _load();
  }

  Future<void> _rename(Person person) async {
    final name = await askText(
      context,
      title: 'Sende görünecek ad',
      label: 'Boş bırakırsan kendi adı görünür',
      initial: person.alias,
    );
    if (name != null && mounted) await _do(() => _api.rename(person.id, name));
  }

  Future<void> _block(Person person) async {
    final yes = await confirm(
      context,
      title: '${person.shownName} engellensin mi?',
      text: 'Mesajlarını görmezsin. Bu, ona bildirilmez.',
      button: 'Engelle',
    );
    if (yes && mounted) await _do(() => _api.block(person.id));
  }

  @override
  Widget build(BuildContext context) {
    final person = _person;
    if (person == null) {
      return Scaffold(
        appBar: AppBar(),
        body: const Center(child: CircularProgressIndicator()),
      );
    }
    final text = Theme.of(context).textTheme;
    return Scaffold(
      appBar: AppBar(title: Text(person.shownName)),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            if (person.alias.isNotEmpty) Text('Kendi yazdığı ad: ${person.name}'),
            if (person.trust == Trust.seen || person.trust == Trust.request) ...[
              const Text(
                'Bu kişi kişilerinde yok. Eklersen özel ve şifreli '
                'konuşabilirsiniz.',
              ),
              const SizedBox(height: 12),
              FilledButton.icon(
                icon: const Icon(Icons.person_add_alt),
                label: const Text('Kişilere ekle'),
                onPressed: () => _do(() => _api.addContact(person.id)),
              ),
            ],
            const SizedBox(height: 24),
            Text('Güvenlik kodu', style: text.titleMedium),
            const SizedBox(height: 8),
            SelectableText(
              person.safetyCode,
              style: text.titleLarge?.copyWith(fontFamily: 'monospace'),
            ),
            const SizedBox(height: 8),
            const Text(
              'Yan yanayken iki telefondaki kodu karşılaştırın. Aynıysa '
              'gerçekten onunla konuşuyorsun.',
            ),
            CheckboxListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Karşılaştırdım, aynı'),
              value: person.verified,
              onChanged: (on) =>
                  _do(() => _api.verify(person.id, on: on ?? false)),
            ),
            const Divider(height: 32),
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: const Icon(Icons.edit_outlined),
              title: const Text('Sende görünecek adı değiştir'),
              onTap: () => _rename(person),
            ),
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: const Icon(Icons.flag_outlined),
              title: const Text('Bildir'),
              onTap: () => attempt(
                context,
                () => report(who: '${person.name} (${person.id})'),
              ),
            ),
            if (person.trust == Trust.blocked)
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.lock_open),
                title: const Text('Engeli kaldır'),
                onTap: () => _do(() => _api.unblock(person.id)),
              )
            else
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.block),
                title: const Text('Engelle'),
                onTap: () => _block(person),
              ),
          ],
        ),
      ),
    );
  }
}

/// Creates a group, or adds people to [group].
class GroupScreen extends StatefulWidget {
  const GroupScreen({super.key, required this.api, this.group});

  final YankiApi api;
  final Group? group;

  @override
  State<GroupScreen> createState() => _GroupScreenState();
}

class _GroupScreenState extends State<GroupScreen> {
  final _title = TextEditingController();
  final _selected = <String>{};
  List<Person>? _contacts;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _title.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    final already = {for (final m in widget.group?.members ?? const []) m.id};
    final people = await widget.api.contacts();
    if (!mounted) return;
    setState(() {
      _contacts = [
        for (final p in people)
          if (p.trust == Trust.contact && !already.contains(p.id)) p,
      ];
    });
  }

  Future<void> _save() async {
    final group = widget.group;
    final members = _selected.toList();
    final ok = await attempt(
      context,
      () => group == null
          ? widget.api.createGroup(_title.text, members)
          : widget.api.addMembers(group.id, members),
    );
    if (ok && mounted) Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) {
    final contacts = _contacts;
    final adding = widget.group != null;
    return Scaffold(
      appBar: AppBar(title: Text(adding ? 'Üye ekle' : 'Yeni grup')),
      body: SafeArea(
        child: contacts == null
            ? const Center(child: CircularProgressIndicator())
            : ListView(
                padding: const EdgeInsets.all(16),
                children: [
                  if (adding)
                    const Text(
                      'Eklediğin kişi, telefonunun taşıdığı son üç günün grup '
                      'mesajlarını da okuyabilir.',
                    )
                  else
                    TextField(
                      controller: _title,
                      maxLength: 25,
                      textCapitalization: TextCapitalization.sentences,
                      decoration: const InputDecoration(
                        labelText: 'Grup adı',
                        border: OutlineInputBorder(),
                      ),
                    ),
                  const SizedBox(height: 8),
                  if (contacts.isEmpty)
                    const Padding(
                      padding: EdgeInsets.all(24),
                      child: Text(
                        'Eklenebilecek kişi yok. Önce Kişiler ekranından veya '
                        'kodla kişi ekle.',
                        textAlign: TextAlign.center,
                      ),
                    ),
                  for (final person in contacts)
                    CheckboxListTile(
                      title: Text(person.shownName),
                      value: _selected.contains(person.id),
                      onChanged: (on) => setState(() {
                        if (on ?? false) {
                          _selected.add(person.id);
                        } else {
                          _selected.remove(person.id);
                        }
                      }),
                    ),
                  const SizedBox(height: 16),
                  FilledButton(
                    onPressed: _selected.isEmpty ? null : _save,
                    child: Text(adding ? 'Ekle' : 'Grubu oluştur'),
                  ),
                ],
              ),
      ),
    );
  }
}

class GroupDetailScreen extends StatefulWidget {
  const GroupDetailScreen({
    super.key,
    required this.api,
    required this.id,
    required this.events,
  });

  final YankiApi api;
  final Stream<String> events;
  final String id;

  @override
  State<GroupDetailScreen> createState() => _GroupDetailScreenState();
}

class _GroupDetailScreenState extends State<GroupDetailScreen> {
  Group? _group;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final group = await widget.api.group(widget.id);
    if (mounted) setState(() => _group = group);
  }

  Future<void> _add(Group group) async {
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => GroupScreen(api: widget.api, group: group),
      ),
    );
    await _load();
  }

  @override
  Widget build(BuildContext context) {
    final group = _group;
    return Scaffold(
      appBar: AppBar(title: Text(group?.title ?? '')),
      body: group == null
          ? const Center(child: CircularProgressIndicator())
          : SafeArea(
              child: ListView(
                children: [
                  ListTile(
                    leading: const Icon(Icons.apartment),
                    title: const Text('Yoklama'),
                    subtitle: const Text(
                      'Deprem sonrası kimden haber var, kimden yok',
                    ),
                    onTap: () => Navigator.of(context).push(
                      MaterialPageRoute<void>(
                        builder: (_) => RollCallScreen(
                          api: SearchApi(),
                          events: widget.events,
                          group: group.id,
                        ),
                      ),
                    ),
                  ),
                  ListTile(
                    leading: const Icon(Icons.person_add_alt),
                    title: const Text('Üye ekle'),
                    onTap: () => _add(group),
                  ),
                  const Divider(),
                  for (final member in group.members)
                    ListTile(
                      leading:
                          const CircleAvatar(child: Icon(Icons.person_outline)),
                      title: Text(member.name),
                    ),
                ],
              ),
            ),
    );
  }
}

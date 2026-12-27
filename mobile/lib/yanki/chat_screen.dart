import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../legal.dart';
import 'common.dart';
import 'people_screens.dart';
import 'yanki_api.dart';

class ChatScreen extends StatefulWidget {
  const ChatScreen({
    super.key,
    required this.api,
    required this.events,
    required this.chat,
  });

  final YankiApi api;
  final Stream<String> events;
  final Chat chat;

  @override
  State<ChatScreen> createState() => _ChatScreenState();
}

class _ChatScreenState extends State<ChatScreen> {
  final _input = TextEditingController();
  StreamSubscription<String>? _subscription;
  List<YankiMessage> _messages = const [];
  Person? _person;
  Group? _group;

  YankiApi get _api => widget.api;
  Chat get _chat => widget.chat;
  bool get _server => _chat.kind == ChatKind.server;
  bool get _hasDetails => _private || _chat.kind == ChatKind.group;
  bool get _private =>
      _chat.kind == ChatKind.contact || _chat.kind == ChatKind.request;

  @override
  void initState() {
    super.initState();
    _subscription = widget.events.listen((event) {
      if (event == 'chats') unawaited(_load());
    });
    unawaited(_load());
  }

  @override
  void dispose() {
    unawaited(_subscription?.cancel());
    unawaited(_api.openChat(null));
    _input.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    final person = _private ? await _api.person(_chat.target) : null;
    final group =
        _chat.kind == ChatKind.group ? await _api.group(_chat.target) : null;
    final messages = await _api.messages(_chat.id);
    if (!mounted) return;
    setState(() {
      _person = person;
      _group = group;
      _messages = messages;
    });
    await _api.openChat(_chat.id);
  }

  Future<void> _send() async {
    final text = _input.text.trim();
    if (text.isEmpty) return;
    if (await attempt(context, () => _api.send(_chat.id, text))) _input.clear();
  }

  Future<void> _push(Widget screen) async {
    await Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => screen));
    if (mounted) await _load();
  }

  void _openDetails() {
    if (_private) {
      unawaited(_push(PersonScreen(api: _api, id: _chat.target)));
    } else if (_chat.kind == ChatKind.group) {
      unawaited(
        _push(
          GroupDetailScreen(
            api: _api,
            id: _chat.target,
            events: widget.events,
          ),
        ),
      );
    }
  }

  Future<void> _deleteMessages() async {
    final yes = await confirm(
      context,
      title: 'Mesajlar silinsin mi?',
      text: 'Bu sohbetin mesajları sadece bu telefondan silinir. '
          'Diğer telefonlardaki kopyalar kalır.',
      button: 'Sil',
    );
    if (yes && mounted) {
      await attempt(context, () => _api.deleteMessages(_chat.id));
    }
  }

  @override
  Widget build(BuildContext context) {
    final person = _person;
    final blocked = person?.trust == Trust.blocked;
    return Scaffold(
      appBar: AppBar(
        title: InkWell(
          onTap: _hasDetails ? _openDetails : null,
          child: Text(person?.shownName ?? _group?.title ?? _chat.title),
        ),
        actions: [
          PopupMenuButton<void Function()>(
            onSelected: (action) => action(),
            itemBuilder: (_) => [
              if (_hasDetails)
                PopupMenuItem(
                  value: _openDetails,
                  child: Text(_private ? 'Kişi bilgisi' : 'Grup bilgisi'),
                ),
              PopupMenuItem(
                value: _deleteMessages,
                child: const Text('Mesajları sil'),
              ),
            ],
          ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            _Notice(
              icon: _chat.kind == ChatKind.open
                  ? Icons.lock_open
                  : Icons.lock_outline,
              text: switch (_chat.kind) {
                ChatKind.open =>
                  'Açık oda: şifreli değil, yakındaki herkes okuyabilir. '
                      "Web'de görünmez.",
                ChatKind.group => "Şifreli, sadece grup üyelerinin telefonunda. Web'de görünmez.",
                ChatKind.server =>
                  "Kokpit sohbeti, web'de de görünür. İnternet yoksa "
                      'yakındaki telefonlardan gider.',
                _ => "Şifreli, sadece ikinizin telefonunda. Web'de görünmez.",
              },
            ),
            if (person?.trust == Trust.request) _requestBar(person!),
            Expanded(
              child: _messages.isEmpty
                  ? const Center(child: Text('Henüz mesaj yok'))
                  : ListView.builder(
                      reverse: true,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 8,
                      ),
                      itemCount: _messages.length,
                      itemBuilder: (_, i) => _Bubble(
                        message: _messages[i],
                        showSender: !_private,
                        showDelivery: _private || _server,
                        server: _server,
                        onLongPress: () => _messageMenu(_messages[i]),
                        onSender: () => _push(
                          PersonScreen(api: _api, id: _messages[i].senderId),
                        ),
                      ),
                    ),
            ),
            if (blocked)
              const Padding(
                padding: EdgeInsets.all(16),
                child: Text('Bu kişiyi engelledin.'),
              )
            else
              _composer(),
          ],
        ),
      ),
    );
  }

  /// Long press on a message.
  Future<void> _messageMenu(YankiMessage m) => showModalBottomSheet<void>(
        context: context,
        showDragHandle: true,
        builder: (sheet) {
          Widget item(
            IconData icon,
            String text,
            Future<void> Function() action,
          ) =>
              ListTile(
                leading: Icon(icon),
                title: Text(text),
                onTap: () {
                  Navigator.of(sheet).pop();
                  unawaited(attempt(context, action));
                },
              );
          return SafeArea(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                item(
                  Icons.copy,
                  'Kopyala',
                  () => Clipboard.setData(ClipboardData(text: m.body)),
                ),
                if (!m.own && m.senderName.isNotEmpty)
                  item(
                    Icons.flag_outlined,
                    'Bildir',
                    () => report(
                      who: '${m.senderName} (${m.senderId})',
                      message: m.body,
                    ),
                  ),
                // Members of a server are managed there.
                if (!m.own && !_server)
                  item(
                    Icons.block,
                    'Göndereni engelle',
                    () => _api.block(m.senderId),
                  ),
              ],
            ),
          );
        },
      );

  Widget _requestBar(Person person) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
        child: Column(
          children: [
            Text(
              '${person.name} kişilerinde yok. Adını herkes istediği gibi '
              'yazabilir; tanıdığından emin ol.',
              textAlign: TextAlign.center,
            ),
            const SizedBox(height: 8),
            Row(
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                OutlinedButton(
                  onPressed: () =>
                      attempt(context, () => _api.block(person.id)),
                  child: const Text('Engelle'),
                ),
                const SizedBox(width: 12),
                FilledButton(
                  onPressed: () =>
                      attempt(context, () => _api.addContact(person.id)),
                  child: const Text('Kabul et'),
                ),
              ],
            ),
          ],
        ),
      );

  Widget _composer() => Padding(
        padding: const EdgeInsets.fromLTRB(12, 4, 12, 12),
        child: Row(
          children: [
            Expanded(
              child: TextField(
                controller: _input,
                minLines: 1,
                maxLines: 4,
                maxLength: 500,
                textCapitalization: TextCapitalization.sentences,
                decoration: const InputDecoration(
                  hintText: 'Mesaj yaz',
                  border: OutlineInputBorder(),
                  counterText: '',
                ),
              ),
            ),
            const SizedBox(width: 8),
            IconButton.filled(
              tooltip: 'Gönder',
              icon: const Icon(Icons.send),
              onPressed: _send,
            ),
          ],
        ),
      );
}

class _Notice extends StatelessWidget {
  const _Notice({required this.icon, required this.text});

  final IconData icon;
  final String text;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(icon, size: 16),
            const SizedBox(width: 6),
            Flexible(
              child: Text(text, style: Theme.of(context).textTheme.bodySmall),
            ),
          ],
        ),
      );
}

class _Bubble extends StatelessWidget {
  const _Bubble({
    required this.message,
    required this.showSender,
    required this.showDelivery,
    required this.server,
    required this.onSender,
    required this.onLongPress,
  });

  final YankiMessage message;
  final bool showSender;
  final bool showDelivery;
  final bool server;
  final VoidCallback onSender;
  final VoidCallback onLongPress;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final own = message.own;
    return Align(
      alignment: own ? Alignment.centerRight : Alignment.centerLeft,
      child: GestureDetector(
        onLongPress: onLongPress,
        child: Container(
          constraints: BoxConstraints(
            maxWidth: MediaQuery.sizeOf(context).width * 0.8,
          ),
          margin: const EdgeInsets.symmetric(vertical: 4),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          decoration: BoxDecoration(
            color: own
                ? theme.colorScheme.primaryContainer
                : theme.colorScheme.surfaceContainerHigh,
            borderRadius: BorderRadius.circular(16),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              // The server tells us about joins and leaves without a sender.
              if (showSender && !own && message.senderName.isNotEmpty)
                InkWell(
                  onTap: server ? null : onSender,
                  child: Text(
                    message.known || server
                        ? message.senderName
                        : '${message.senderName} #${message.shortCode}',
                    style: theme.textTheme.labelLarge,
                  ),
                ),
              Text(message.body),
              const SizedBox(height: 4),
              Text(
                own && showDelivery
                    ? '${message.trip} · ${message.deliveryText(DateTime.now(), server: server)}'
                    : message.trip,
                style: theme.textTheme.bodySmall,
              ),
            ],
          ),
        ),
      ),
    );
  }
}

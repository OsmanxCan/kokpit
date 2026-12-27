import 'dart:async';

import 'package:flutter/material.dart';

import '../legal.dart';
import 'common.dart';
import 'yanki_api.dart';

/// Connects the phone to a Kokpit server, or shows the connected account.
class AccountScreen extends StatefulWidget {
  const AccountScreen({super.key, required this.api});

  final YankiApi api;

  @override
  State<AccountScreen> createState() => _AccountScreenState();
}

class _AccountScreenState extends State<AccountScreen> {
  final _url = TextEditingController();
  final _username = TextEditingController();
  final _password = TextEditingController();
  final _code = TextEditingController();
  YankiStatus? _status;
  Timer? _timer;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(const Duration(seconds: 3), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    _url.dispose();
    _username.dispose();
    _password.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    final status = await widget.api.status();
    if (mounted) setState(() => _status = status);
  }

  Future<void> _run(Future<void> Function() action) async {
    if (_busy) return;
    setState(() => _busy = true);
    await attempt(context, action);
    await _load();
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _signIn() => _run(() async {
        await widget.api.signIn(
          url: _url.text,
          username: _username.text,
          password: _password.text,
          code: _code.text,
        );
        _password.clear();
        _code.clear();
      });

  Future<void> _signOut() async {
    final yes = await confirm(
      context,
      title: 'Bağlantı kaldırılsın mı?',
      text: 'Kokpit sohbetleri bu telefondan silinir, sunucuda kalır. Henüz '
          'sunucuya ulaşmamış mesajlar kaybolabilir. Yankı kişilerin ve '
          'grupların durur.',
      button: 'Kaldır',
    );
    if (yes && mounted) await _run(widget.api.signOut);
  }

  @override
  Widget build(BuildContext context) {
    final status = _status;
    final account = status?.account;
    return Scaffold(
      appBar: AppBar(title: const Text('Kokpit sunucusu')),
      body: status == null
          ? const Center(child: CircularProgressIndicator())
          : SafeArea(
              child: ListView(
                padding: const EdgeInsets.all(16),
                children: account == null ? _form() : _details(account),
              ),
            ),
    );
  }

  List<Widget> _details(Account account) => [
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: const Icon(Icons.person_outline),
          title: Text(account.displayName),
          subtitle: Text('${account.username}, ${account.url}'),
        ),
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: Icon(
            account.problem == null
                ? Icons.cloud_done_outlined
                : Icons.cloud_sync_outlined,
          ),
          title: Text(account.problem ?? 'Bağlı'),
        ),
        const SizedBox(height: 16),
        OutlinedButton(
          onPressed: _busy ? null : _signOut,
          child: const Text('Bağlantıyı kaldır'),
        ),
      ];

  List<Widget> _form() => [
        const Text(
          'Şifre ve 2FA kodu sadece şimdi sorulur. Bağlandıktan sonra sohbetler '
          'internet olmadan da açılır.',
        ),
        const SizedBox(height: 16),
        _field(_url, 'Sunucu adresi', hint: 'kokpit.alanadin.com'),
        _field(_username, 'Kullanıcı adı'),
        _field(_password, 'Şifre', secret: true),
        _field(_code, '2FA kodu', number: true),
        const SizedBox(height: 8),
        FilledButton(
          onPressed: _busy ? null : _signIn,
          child: Text(_busy ? 'Bağlanılıyor…' : 'Bağlan'),
        ),
        const SizedBox(height: 8),
        const LegalLine(),
      ];

  Widget _field(
    TextEditingController controller,
    String label, {
    String? hint,
    bool secret = false,
    bool number = false,
  }) =>
      Padding(
        padding: const EdgeInsets.only(bottom: 12),
        child: TextField(
          controller: controller,
          obscureText: secret,
          autocorrect: false,
          enableSuggestions: false,
          keyboardType: number ? TextInputType.number : TextInputType.text,
          decoration: InputDecoration(
            labelText: label,
            hintText: hint,
            border: const OutlineInputBorder(),
          ),
        ),
      );
}

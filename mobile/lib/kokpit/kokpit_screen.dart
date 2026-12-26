import 'package:flutter/material.dart';

import '../yanki/common.dart';
import 'kokpit_api.dart';
import 'live.dart';
import 'system_screen.dart';
import 'uptime_screen.dart';

/// The apps of the connected Kokpit server, as far as the role allows.
class KokpitScreen extends StatelessWidget {
  const KokpitScreen({super.key, required this.api});

  final KokpitApi api;

  static const _apps = [
    _App('chat', 'Sohbet', Icons.forum_outlined, '/sohbet'),
    _App('files', 'Dosyalarım', Icons.folder_outlined, '/dosyalarim'),
    _App('files', 'Kod', Icons.code, '/kod'),
    _App('notes', 'Notlar', Icons.edit_note, '/notlar'),
    _App('tasks', 'Görevler', Icons.view_kanban_outlined, '/gorevler'),
    _App('gallery', 'Galeri', Icons.photo_library_outlined, '/galeri'),
    _App('media', 'Medya', Icons.movie_outlined, '/medya'),
    _App('database', 'Veritabanları', Icons.storage, '/veritabanlari'),
    _App('contacts', 'Kişiler', Icons.contacts_outlined, '/kisiler'),
  ];

  static const _server = [
    _App('', 'Sistem', Icons.memory, '/sistem'),
    _App('', 'Uptime', Icons.monitor_heart_outlined, '/uptime'),
    _App('', 'Dosya Feneri', Icons.donut_large, '/fener'),
  ];

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Kokpit')),
        body: SafeArea(
          child: Live<Me>(
            load: api.me,
            every: const Duration(minutes: 5),
            builder: (context, me, _) => ListView(
              padding: const EdgeInsets.all(16),
              children: [
                Text(
                  'Merhaba, ${me.name.split(' ').first}',
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                if (!me.workspaceReady)
                  Padding(
                    padding: const EdgeInsets.only(top: 8),
                    child: Text(
                      me.admin
                          ? 'Çalışma alanı hazır değil; Ayarlar > Çalışma alanı '
                              'bölümünden kurabilirsin.'
                          : 'Çalışma alanına şu an ulaşılamıyor; bazı '
                              'uygulamalar çalışmayabilir.',
                    ),
                  ),
                const SizedBox(height: 16),
                _Grid([
                  for (final app in _apps)
                    if (me.can(app.permission)) app,
                  const _App('', 'Ayarlar', Icons.settings_outlined, '/ayarlar'),
                ], (app) => openPage(context, api, me, app.path)),
                if (me.admin) ...[
                  const SizedBox(height: 24),
                  Text(
                    'Sunucu',
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  const SizedBox(height: 12),
                  _Grid(
                    _server,
                    (app) => openPage(context, api, me, app.path),
                  ),
                ],
              ],
            ),
          ),
        ),
      );
}

/// Opens a page by its address in the panel, also from a notification. Pages
/// about the server need the phone's lock.
Future<void> openPage(
  BuildContext context,
  KokpitApi api,
  Me me,
  String path,
) async {
  final page = Uri.parse(path).path;
  final server = const ['/sunucu', '/sistem', '/uptime', '/fener'].contains(page);
  final admin = me.admin && (server || page == '/ayarlar');
  await attempt(context, () async {
    if (server && !me.admin) return;
    if (admin && !await api.unlock()) return;
    if (!context.mounted) return;
    final screen = switch (page) {
      '/sunucu' || '/sistem' => SystemScreen(api: api),
      '/uptime' => UptimeScreen(api: api),
      _ => null,
    };
    if (screen == null) {
      await api.openPanel(path, admin: admin);
    } else {
      await Navigator.of(context)
          .push(MaterialPageRoute<void>(builder: (_) => screen));
    }
  });
}

class _App {
  const _App(this.permission, this.title, this.icon, this.path);

  final String permission;
  final String title;
  final IconData icon;
  final String path;
}

class _Grid extends StatelessWidget {
  const _Grid(this.apps, this.onOpen);

  final List<_App> apps;
  final void Function(_App app) onOpen;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return GridView.extent(
      maxCrossAxisExtent: 110,
      childAspectRatio: 0.85,
      mainAxisSpacing: 8,
      crossAxisSpacing: 8,
      shrinkWrap: true,
      physics: const NeverScrollableScrollPhysics(),
      children: [
        for (final app in apps)
          InkWell(
            borderRadius: BorderRadius.circular(16),
            onTap: () => onOpen(app),
            child: Column(
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                Container(
                  width: 56,
                  height: 56,
                  decoration: BoxDecoration(
                    color: scheme.primaryContainer,
                    borderRadius: BorderRadius.circular(16),
                  ),
                  child: Icon(app.icon, color: scheme.onPrimaryContainer),
                ),
                const SizedBox(height: 6),
                Text(
                  app.title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
              ],
            ),
          ),
      ],
    );
  }
}

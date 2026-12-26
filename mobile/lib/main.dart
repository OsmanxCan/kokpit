import 'package:flutter/material.dart';

import 'home_screen.dart';

void main() => runApp(const KokpitApp());

class KokpitApp extends StatelessWidget {
  const KokpitApp({super.key});

  static ThemeData _theme(Brightness brightness) => ThemeData(
        colorScheme: ColorScheme.fromSeed(
          seedColor: const Color(0xFF27406F),
          brightness: brightness,
        ),
      );

  @override
  Widget build(BuildContext context) => MaterialApp(
        title: 'Kokpit',
        debugShowCheckedModeBanner: false,
        theme: _theme(Brightness.light),
        darkTheme: _theme(Brightness.dark),
        home: const HomeScreen(),
      );
}

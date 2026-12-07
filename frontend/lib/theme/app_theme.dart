import 'package:flutter/material.dart';

const Color primaryColor = Color(0xFF1D4ED8);
const Color primarySoft = Color(0xFFEFF6FF);
const Color accentColor = Color(0xFF0F766E);
const Color bgColor = Color(0xFFF1F5F9);
const Color surfaceColor = Colors.white;
const Color borderColor = Color(0xFFE2E8F0);
const Color textPrimary = Color(0xFF0F172A);
const Color textMuted = Color(0xFF64748B);
const Color successColor = Color(0xFF16A34A);
const Color warningColor = Color(0xFFD97706);
const Color dangerColor = Color(0xFFDC2626);

ThemeData buildAppTheme() {
  final scheme = ColorScheme.fromSeed(
    seedColor: primaryColor,
    brightness: Brightness.light,
    surface: surfaceColor,
  );
  return ThemeData(
    useMaterial3: true,
    fontFamily: 'NotoSansSC',
    colorScheme: scheme,
    scaffoldBackgroundColor: bgColor,
    dividerColor: borderColor,
    cardTheme: CardThemeData(
      color: surfaceColor,
      elevation: 0,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: const BorderSide(color: borderColor),
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: Colors.white,
      isDense: true,
      contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: const BorderSide(color: borderColor),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: const BorderSide(color: borderColor),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: const BorderSide(color: primaryColor, width: 1.5),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: primaryColor,
        foregroundColor: Colors.white,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
      ),
    ),
  );
}

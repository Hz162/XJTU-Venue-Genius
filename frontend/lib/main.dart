import 'dart:ui' show AppExitResponse;
import 'package:flutter/material.dart';
import 'package:flutter_localizations/flutter_localizations.dart';

import 'pages/home_shell.dart';
import 'pages/login_page.dart';
import 'services/api_service.dart';
import 'services/backend_service.dart';
import 'services/native_service.dart';
import 'services/sse_service.dart';
import 'theme/app_theme.dart';
import 'widgets/window_bar.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const VenueGeniusApp());
}

class VenueGeniusApp extends StatefulWidget {
  const VenueGeniusApp({super.key});

  @override
  State<VenueGeniusApp> createState() => _VenueGeniusAppState();
}

class _VenueGeniusAppState extends State<VenueGeniusApp>
    with WidgetsBindingObserver {
  final _native = NativeService();
  String? _baseUrl;
  ApiService? _api;
  SseService? _sse;
  String? _startupError;
  bool _authenticated = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _boot();
  }

  Future<void> _boot() async {
    try {
      final url = await BackendService().ensureStarted();
      if (!mounted) return;
      setState(() {
        _baseUrl = url;
        _api = ApiService(
          url,
          onUnauthorized: (_) {
            if (mounted && _authenticated) {
              _handleLogout();
            }
          },
        );
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _startupError = e.toString());
    }
  }

  @override
  Future<AppExitResponse> didRequestAppExit() async {
    _sse?.dispose();
    _sse = null;
    BackendService().stop();
    return AppExitResponse.exit;
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _sse?.dispose();
    BackendService().stop();
    super.dispose();
  }

  void _handleLoginSuccess() {
    if (_baseUrl == null) return;
    _sse?.dispose();
    setState(() {
      _sse = SseService(_baseUrl!);
      _authenticated = true;
    });
  }

  void _handleLogout() {
    _sse?.dispose();
    setState(() {
      _sse = null;
      _authenticated = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    Widget home;
    if (_startupError != null || _api == null || _baseUrl == null) {
      home = Scaffold(
        body: Column(
          children: [
            WindowBar(
              native: _native,
              leading: const Padding(
                padding: EdgeInsets.symmetric(horizontal: 14),
                child: Text(
                  'XJTU Venue Genius',
                  style: TextStyle(fontWeight: FontWeight.w700, fontSize: 14),
                ),
              ),
            ),
            Expanded(
              child: Center(
                child: _startupError != null
                    ? Text('后端启动失败：$_startupError')
                    : const CircularProgressIndicator(),
              ),
            ),
          ],
        ),
      );
    } else if (!_authenticated || _sse == null) {
      home = LoginPage(
        api: _api!,
        native: _native,
        onLoginSuccess: _handleLoginSuccess,
      );
    } else {
      home = HomeShell(
        api: _api!,
        sse: _sse!,
        native: _native,
        onLogout: _handleLogout,
      );
    }

    return MaterialApp(
      title: 'XJTU Venue Genius',
      debugShowCheckedModeBanner: false,
      theme: buildAppTheme(),
      localizationsDelegates: const [
        GlobalMaterialLocalizations.delegate,
        GlobalWidgetsLocalizations.delegate,
        GlobalCupertinoLocalizations.delegate,
      ],
      supportedLocales: const [Locale('zh', 'CN'), Locale('en', 'US')],
      home: home,
    );
  }
}

import 'dart:convert';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/models/event_models.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/pages/mfa_page.dart';
import 'package:xjtu_venue_genius/pages/monitor_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/services/native_service.dart';
import 'package:xjtu_venue_genius/widgets/rule_editor_dialog.dart';
import 'package:xjtu_venue_genius/widgets/window_bar.dart';

void main() {
  testWidgets(
      'Scenario 1 (Course-Genius d90c6d6): WindowBar hides Windows buttons and reserves 78px traffic-light inset on macOS',
      (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
    try {
      await tester.pumpWidget(MaterialApp(
        home: Scaffold(
          body: WindowBar(
            native: NativeService(),
            leading: const Text('TITLE', key: Key('bar-title')),
          ),
        ),
      ));

      expect(find.byIcon(Icons.close_rounded), findsNothing);
      expect(find.byIcon(Icons.minimize_rounded), findsNothing);
      final titleLeft = tester.getTopLeft(find.byKey(const Key('bar-title'))).dx;
      expect(titleLeft, greaterThanOrEqualTo(78.0));
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }

    // On Windows/Linux, custom window buttons remain visible and leading starts at 0.
    debugDefaultTargetPlatformOverride = TargetPlatform.windows;
    try {
      await tester.pumpWidget(MaterialApp(
        home: Scaffold(
          body: WindowBar(
            native: NativeService(),
            leading: const Text('TITLE', key: Key('bar-title')),
          ),
        ),
      ));
      expect(find.byIcon(Icons.close_rounded), findsOneWidget);
      expect(find.byIcon(Icons.minimize_rounded), findsOneWidget);
      final titleLeft = tester.getTopLeft(find.byKey(const Key('bar-title'))).dx;
      expect(titleLeft, lessThan(20.0));
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }
  });

  testWidgets(
      'Scenario 2 (Course-Genius faf4235 / Housing-Genius c5f06dc): MfaPage refuses to enter main UI when verify status is not ok',
      (tester) async {
    var verifiedCalled = false;
    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/auth/mfa/init') {
        return http.Response(
          jsonEncode({'target': '138****8888', 'type': 'securephone'}),
          200,
          headers: headers,
        );
      }
      if (req.url.path == '/api/auth/mfa/verify') {
        // HTTP 200 with non-ok status must NOT trigger onVerified!
        return http.Response(
          jsonEncode({'status': 'access_denied', 'message': '二次认证会话已失效，请重新登录'}),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200, headers: headers);
    });

    await tester.pumpWidget(MaterialApp(
      home: MfaPage(
        api: ApiService('http://127.0.0.1:18722', client: client),
        native: NativeService(),
        isSafetyVerify: false,
        reason: '需要二次验证',
        onVerified: () => verifiedCalled = true,
      ),
    ));
    await tester.pumpAndSettle();

    await tester.enterText(find.byType(TextField), '123456');
    await tester.tap(find.byKey(const Key('mfa-submit')));
    await tester.pumpAndSettle();

    expect(verifiedCalled, isFalse);
    expect(find.textContaining('二次认证会话已失效'), findsOneWidget);
  });

  test(
      'Scenario 3 (Housing-Genius fa13f8d): ApiService triggers onUnauthorized on 401 for business routes but NOT /api/auth/login',
      () async {
    var unauthorizedCount = 0;
    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/auth/login') {
        return http.Response(
          jsonEncode({'message': '学号或密码错误'}),
          401,
          headers: headers,
        );
      }
      if (req.url.path == '/api/orders') {
        return http.Response(
          jsonEncode({'message': '体育场馆登录态已失效'}),
          401,
          headers: headers,
        );
      }
      return http.Response('{}', 200, headers: headers);
    });

    final api = ApiService(
      'http://127.0.0.1:18722',
      client: client,
      onUnauthorized: (_) => unauthorizedCount++,
    );

    await expectLater(api.login('2213000001', 'wrong'), throwsA(isA<ApiException>()));
    expect(unauthorizedCount, 0);

    await expectLater(api.listOrders(), throwsA(isA<ApiException>()));
    expect(unauthorizedCount, 1);
  });

  testWidgets(
      'Scenario 4 (Human Sprint UX): MonitorPage warns when autoPay is ON without saved PIN and refreshes vaultStatus on refreshSignal',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    var hasPin = false;
    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/rules' || req.url.path == '/api/venues') {
        return http.Response('[]', 200, headers: headers);
      }
      if (req.url.path == '/api/vault/status') {
        return http.Response(
          jsonEncode({
            'hasLoginCredentials': true,
            'hasPayPassword': hasPin,
            'autoLoginFailCount': 0,
          }),
          200,
          headers: headers,
        );
      }
      if (req.url.path == '/api/settings') {
        return http.Response(
          jsonEncode({
            'watchIntervalMs': 3000,
            'soundEnabled': true,
            'bringToFront': true,
            'clockSyncEnabled': true,
            'autoSolveCaptcha': true,
            'autoPay': true,
            'autoLogin': true,
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200, headers: headers);
    });

    final api = ApiService('http://127.0.0.1:18722', client: client);
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: api,
          refreshSignal: 0,
          engineStatus: const EngineStatus(
            state: 'idle',
            activeRuleCount: 0,
            hasMemoryPassword: true,
          ),
          onStatusChanged: (_) {},
        ),
      ),
    ));
    await tester.pumpAndSettle();

    // Auto-pay is ON while hasPayPassword is false -> clear warning banner must appear!
    expect(find.byKey(const Key('missing-pay-pin-banner')), findsOneWidget);

    // Simulate user saving PIN from OrdersPage and switching back (refreshSignal bumps to 1)
    hasPin = true;
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: api,
          refreshSignal: 1,
          engineStatus: const EngineStatus(
            state: 'idle',
            activeRuleCount: 0,
            hasMemoryPassword: true,
          ),
          onStatusChanged: (_) {},
        ),
      ),
    ));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('missing-pay-pin-banner')), findsNothing);
    expect(find.text('支付密码：已设'), findsOneWidget);
  });

  testWidgets(
      'RuleEditorDialog quick-select release-time preset buttons fill HH:MM:SS and save SprintConfig',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 960);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    WatchRule? saved;
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (ctx) => Scaffold(
          body: Center(
            child: ElevatedButton(
              onPressed: () async {
                saved = await showDialog<WatchRule>(
                  context: ctx,
                  builder: (_) => const RuleEditorDialog(
                    venues: [Venue(id: 301, name: '东南网球场', advanceDay: 3)],
                  ),
                );
              },
              child: const Text('OPEN_EDITOR'),
            ),
          ),
        ),
      ),
    ));

    await tester.tap(find.text('OPEN_EDITOR'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('定时放号冲刺（单次）'));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('release-preset-08:40:00')), findsOneWidget);
    expect(find.byKey(const Key('release-preset-08:00:00')), findsOneWidget);
    expect(find.byKey(const Key('release-preset-00:00:00')), findsOneWidget);
    expect(find.byKey(const Key('release-preset-12:00:00')), findsOneWidget);

    await tester.tap(find.byKey(const Key('release-preset-08:40:00')));
    await tester.pumpAndSettle();

    await tester.tap(find.text('保存规则'));
    await tester.pumpAndSettle();

    expect(saved, isNotNull);
    expect(saved!.mode, 'sprint');
    expect(saved!.sprintConfig?.releaseTime, '08:40:00');
  });

  testWidgets(
      'RuleEditorDialog selecting an unreleased future target date auto-switches to sprint and computes releaseDate',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 960);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final bj = DateTime.now().toUtc().add(const Duration(hours: 8));
    final today = DateTime.utc(bj.year, bj.month, bj.day);
    String fmt(DateTime d) =>
        '${d.year}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';
    // Venue advanceDay = 3 -> +5d is unreleased, its releaseDate must be +2d
    final targetFutureStr = fmt(today.add(const Duration(days: 5)));
    final expectedRelStr = fmt(today.add(const Duration(days: 2)));

    WatchRule? saved;
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (ctx) => Scaffold(
          body: Center(
            child: ElevatedButton(
              onPressed: () async {
                saved = await showDialog<WatchRule>(
                  context: ctx,
                  builder: (_) => const RuleEditorDialog(
                    venues: [Venue(id: 301, name: '东南网球场', advanceDay: 3)],
                  ),
                );
              },
              child: const Text('OPEN_EDITOR'),
            ),
          ),
        ),
      ),
    ));

    await tester.tap(find.text('OPEN_EDITOR'));
    await tester.pumpAndSettle();

    // Tap the unreleased +5d quick date chip directly while still in default watch mode
    await tester.tap(find.byKey(Key('rule-target-chip-$targetFutureStr')));
    await tester.pumpAndSettle();

    // Must auto-switch to sprint mode and show live schedule preview with computed releaseDate
    expect(find.byKey(const Key('rule-schedule-preview')), findsOneWidget);
    expect(find.textContaining(expectedRelStr), findsWidgets);

    await tester.tap(find.byKey(const Key('release-preset-08:40:00')));
    await tester.pumpAndSettle();

    await tester.tap(find.text('保存规则'));
    await tester.pumpAndSettle();

    expect(saved, isNotNull);
    expect(saved!.mode, 'sprint');
    expect(saved!.dateMode, 'fixed');
    expect(saved!.fixedDate, targetFutureStr);
    expect(saved!.sprintConfig?.releaseDate, expectedRelStr);
    expect(saved!.sprintConfig?.releaseTime, '08:40:00');
  });
}

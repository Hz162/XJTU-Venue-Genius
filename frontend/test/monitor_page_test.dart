import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/models/event_models.dart';
import 'package:xjtu_venue_genius/pages/monitor_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';

void main() {
  testWidgets('monitor counts confirmed slots and reconciles pending payment',
      (tester) async {
    tester.view.physicalSize = const Size(1400, 1100);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var reconciled = false;
    Map<String, dynamic> rule() => {
          'id': 'r',
          'name': '三段目标',
          'venueId': 1,
          'venueName': '球场',
          'bookingGoal': 'all',
          'allowPartialBooking': true,
          'timeSlots': ['18:01-19:00', '19:01-20:00', '20:01-21:00'],
          'progress': {
            'targetDate': '2026-12-12',
            'lockedCourt': '场地1',
            'state': reconciled ? 'partial' : 'awaiting_payment',
            'orders': [
              {
                'orderId': 'a',
                'slotKeys': ['18:00-19:00'],
                'court': '场地1',
                'state': 'confirmed'
              },
              {
                'orderId': 'b',
                'slotKeys': ['19:00-20:00'],
                'court': '场地1',
                'state': reconciled ? 'confirmed' : 'pending_payment'
              },
            ],
          },
        };
    final client = MockClient((req) async {
      if (req.url.path == '/api/rules/r/reconcile') {
        expect(req.method, 'POST');
        reconciled = true;
        return http.Response(jsonEncode(rule()), 200,
            headers: {'content-type': 'application/json; charset=utf-8'});
      }
      final Object response = switch (req.url.path) {
        '/api/rules' => [rule()],
        '/api/venues' => [],
        _ => <String, dynamic>{},
      };
      return http.Response(jsonEncode(response), 200,
          headers: {'content-type': 'application/json; charset=utf-8'});
    });
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: MonitorPage(
      api: ApiService('http://test', client: client),
      engineStatus: const EngineStatus(state: 'idle'),
      onStatusChanged: (_) {},
    ))));
    await tester.pumpAndSettle();
    expect(find.textContaining('已确认 1/3 段'), findsOneWidget);
    expect(find.text('已锁定场地：场地1'), findsOneWidget);
    await tester.tap(find.text('核对订单并更新进度'));
    await tester.pumpAndSettle();
    expect(find.textContaining('已确认 2/3 段'), findsOneWidget);
    expect(find.text('尚未确认：20:01-21:00'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('venue notice does not hide saved monitoring rules',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final client = MockClient((req) async {
      final Object response = switch (req.url.path) {
        '/api/venues' => {'ok': false, 'notice': '场馆系统暂时维护'},
        '/api/rules' => [
            {'id': 'saved-rule', 'name': '保留的预约规则', 'venueId': 101}
          ],
        _ => <String, dynamic>{},
      };
      return http.Response(jsonEncode(response), 200,
          headers: {'content-type': 'application/json; charset=utf-8'});
    });
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: ApiService('http://test', client: client),
          engineStatus: const EngineStatus(state: 'idle'),
          onStatusChanged: (_) {},
        ),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.text('保留的预约规则'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'MonitorPage shows rules, memory-password hint when false, and starts engine',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    var started = false;
    final client = MockClient((req) async {
      if (req.url.path == '/api/rules') {
        return http.Response(
          jsonEncode([
            {
              'id': 'r1',
              'name': '思源晚间连订',
              'enabled': true,
              'priority': 1,
              'venueId': 101,
              'venueName': '思源羽毛球馆',
              'dateMode': 'relative',
              'relativeDays': 2,
              'timeSlots': ['18:00-19:00', '19:00-20:00'],
              'consecutiveHours': 2,
              'courtPolicy': {
                'preferredCourts': ['3号场', '4号场'],
                'allowAnyFallback': true,
                'sameCourtMode': 'prefer_same',
              },
              'mode': 'sprint',
              'sprintConfig': {
                'releaseTime': '08:00:00',
                'preWarmSeconds': 60,
                'burstSeconds': 60,
                'burstIntervalMs': 250,
                'afterBurst': 'watch',
              },
              'stopOnSuccess': true,
            }
          ]),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (req.url.path == '/api/venues') {
        return http.Response(
          jsonEncode([
            {'id': 101, 'name': '思源羽毛球馆', 'advanceDay': 7, 'advanceNum': 4}
          ]),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (req.url.path == '/api/settings') {
        if (req.method == 'PUT') {
          return http.Response(
            req.body,
            200,
            headers: {'content-type': 'application/json; charset=utf-8'},
          );
        }
        return http.Response(
          jsonEncode({
            'watchIntervalMs': 3000,
            'soundEnabled': true,
            'bringToFront': true,
            'clockSyncEnabled': true,
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (req.url.path == '/api/engine/start') {
        started = true;
        return http.Response(
          jsonEncode({'state': 'running', 'activeRuleCount': 1}),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    bool? syncedSound;
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: ApiService('http://127.0.0.1:18722', client: client),
          engineStatus: const EngineStatus(
            state: 'idle',
            activeRuleCount: 1,
            hasMemoryPassword: false,
          ),
          onSettingsChanged: (s) => syncedSound = s.soundEnabled,
          onStatusChanged: (_) {},
        ),
      ),
    ));
    await tester.pumpAndSettle();

    expect(find.text('思源晚间连订'), findsOneWidget);
    expect(find.textContaining('连订 2 段'), findsOneWidget);
    expect(find.textContaining('3号场'), findsOneWidget);
    expect(find.textContaining('无内存密码'), findsOneWidget);

    await tester.tap(find.byKey(const Key('sound-toggle')));
    await tester.pumpAndSettle();
    expect(syncedSound, isFalse);

    await tester.tap(find.byKey(const Key('engine-toggle')));
    await tester.pumpAndSettle();
    expect(started, isTrue);
  });

  testWidgets(
      'MonitorPage preserves autoSolveCaptcha when changing interval or sound',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final putBodies = <Map<String, dynamic>>[];
    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/rules' || req.url.path == '/api/venues') {
        return http.Response('[]', 200, headers: headers);
      }
      if (req.url.path == '/api/settings') {
        if (req.method == 'PUT') {
          putBodies.add(jsonDecode(req.body) as Map<String, dynamic>);
          return http.Response(req.body, 200, headers: headers);
        }
        return http.Response(
          jsonEncode({
            'watchIntervalMs': 3000,
            'soundEnabled': true,
            'bringToFront': true,
            'clockSyncEnabled': true,
            'autoSolveCaptcha': true,
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: ApiService('http://127.0.0.1:18722', client: client),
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

    await tester.tap(find.byType(DropdownButtonFormField<int>));
    await tester.pumpAndSettle();
    await tester.tap(find.text('5 秒').last);
    await tester.pumpAndSettle();

    expect(putBodies, hasLength(1));
    expect(putBodies[0]['watchIntervalMs'], 5000);
    expect(putBodies[0]['autoSolveCaptcha'], isTrue);

    await tester.tap(find.byKey(const Key('sound-toggle')));
    await tester.pumpAndSettle();

    expect(putBodies, hasLength(2));
    expect(putBodies[1]['soundEnabled'], isFalse);
    expect(putBodies[1]['autoSolveCaptcha'], isTrue);
  });

  testWidgets(
      'MonitorPage exposes auto-solve-toggle chip to toggle autoSolveCaptcha',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final putBodies = <Map<String, dynamic>>[];
    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/rules' || req.url.path == '/api/venues') {
        return http.Response('[]', 200, headers: headers);
      }
      if (req.url.path == '/api/settings') {
        if (req.method == 'PUT') {
          putBodies.add(jsonDecode(req.body) as Map<String, dynamic>);
          return http.Response(req.body, 200, headers: headers);
        }
        return http.Response(
          jsonEncode({
            'watchIntervalMs': 3000,
            'soundEnabled': true,
            'bringToFront': true,
            'clockSyncEnabled': true,
            'autoSolveCaptcha': false,
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: ApiService('http://127.0.0.1:18722', client: client),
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

    await tester.tap(find.byKey(const Key('auto-solve-toggle')));
    await tester.pumpAndSettle();

    expect(putBodies, hasLength(1));
    expect(putBodies[0]['autoSolveCaptcha'], isTrue);
  });

  testWidgets('MonitorPage exposes all 5 toggles and pay-password dialog',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final putSettings = <Map<String, dynamic>>[];
    String? savedPin;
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
      if (req.url.path == '/api/vault/pay-password' && req.method == 'PUT') {
        final body = jsonDecode(req.body) as Map<String, dynamic>;
        savedPin = body['payPassword'] as String?;
        hasPin = (savedPin ?? '').length == 6;
        return http.Response(
          jsonEncode({'ok': true, 'hasPayPassword': hasPin}),
          200,
          headers: headers,
        );
      }
      if (req.url.path == '/api/settings') {
        if (req.method == 'PUT') {
          putSettings.add(jsonDecode(req.body) as Map<String, dynamic>);
          return http.Response(req.body, 200, headers: headers);
        }
        return http.Response(
          jsonEncode({
            'watchIntervalMs': 3000,
            'soundEnabled': true,
            'bringToFront': true,
            'clockSyncEnabled': true,
            'autoSolveCaptcha': false,
            'autoPay': false,
            'autoLogin': true,
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: MonitorPage(
          api: ApiService('http://127.0.0.1:18722', client: client),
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

    expect(find.byKey(const Key('sound-toggle')), findsOneWidget);
    expect(find.byKey(const Key('bring-to-front-toggle')), findsOneWidget);
    expect(find.byKey(const Key('auto-solve-toggle')), findsOneWidget);
    expect(find.byKey(const Key('auto-pay-toggle')), findsOneWidget);
    expect(find.byKey(const Key('auto-login-toggle')), findsOneWidget);
    expect(find.byKey(const Key('pay-password-btn')), findsOneWidget);

    await tester.tap(find.byKey(const Key('bring-to-front-toggle')));
    await tester.pumpAndSettle();
    expect(putSettings.last['bringToFront'], isFalse);

    await tester.tap(find.byKey(const Key('auto-pay-toggle')));
    await tester.pumpAndSettle();
    expect(putSettings.last['autoPay'], isTrue);

    await tester.tap(find.byKey(const Key('auto-login-toggle')));
    await tester.pumpAndSettle();
    expect(putSettings.last['autoLogin'], isFalse);

    await tester.tap(find.byKey(const Key('pay-password-btn')));
    await tester.pumpAndSettle();
    await tester.enterText(
        find.byKey(const Key('pay-password-input')), '123456');
    await tester.tap(find.byKey(const Key('pay-password-confirm')));
    await tester.pumpAndSettle();
    expect(savedPin, '123456');
  });
}

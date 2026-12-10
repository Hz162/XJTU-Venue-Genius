import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:xjtu_venue_genius/models/event_models.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/pages/monitor_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';

Map<String, dynamic> _rule(
        {String state = 'awaiting_confirmation',
        String orderId = '',
        String orderState = 'uncertain'}) =>
    {
      'id': 'r',
      'name': '待核对的三段目标',
      'venueId': 1,
      'venueName': '球场',
      'enabled': false,
      'bookingGoal': 'all',
      'allowPartialBooking': true,
      'timeSlots': ['18:01-19:00', '19:01-20:00', '20:01-21:00'],
      'progress': {
        'targetDate': '2026-12-12',
        'state': state,
        'orders': [
          {
            'orderId': orderId,
            'slotKeys': ['18:00-19:00'],
            'court': '场地1',
            'state': orderState
          }
        ],
      },
    };

Future<void> _pumpMonitor(WidgetTester tester, MockClient client) async {
  tester.view.physicalSize = const Size(1400, 1100);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(MaterialApp(
      home: Scaffold(
          body: MonitorPage(
    api: ApiService('http://test', client: client),
    engineStatus: const EngineStatus(state: 'idle'),
    onStatusChanged: (_) {},
  ))));
  await tester.pumpAndSettle();
}

http.Response _json(Object body, [int status = 200]) =>
    http.Response(jsonEncode(body), status,
        headers: {'content-type': 'application/json; charset=utf-8'});

void main() {
  test('progress normalizes backend slot keys and deduplicates minute aliases',
      () {
    final progress = RuleProgress.fromJson({
      'state': 'partial',
      'orders': [
        {
          'state': 'confirmed',
          'slotKeys': ['18:00-19:00', '18:01-19:00']
        },
        {
          'state': 'pending_payment',
          'slotKeys': ['19:00-20:00']
        },
        {
          'state': 'cancelled',
          'slotKeys': ['20:00-21:00']
        },
      ],
    });
    expect(progress.confirmedSlotKeys, ['1080-1140']);
    expect(progress.occupiedSlotKeys, ['1080-1140', '1140-1200']);
    expect(progress.hasUnknownAttempt, isFalse);
  });

  testWidgets(
      'no-order recovery requires explicit confirmation and stays stopped',
      (tester) async {
    var calls = 0;
    var starts = 0;
    final client = MockClient((req) async {
      if (req.url.path == '/api/rules/r/confirm-no-order') {
        calls++;
        expect(req.method, 'POST');
        expect(jsonDecode(req.body), {'confirmNoOrder': true});
        return _json({..._rule(), 'progress': null});
      }
      if (req.url.path == '/api/engine/start') starts++;
      return _json(switch (req.url.path) {
        '/api/rules' => [_rule()],
        '/api/venues' => [],
        _ => <String, dynamic>{},
      });
    });
    await _pumpMonitor(tester, client);
    await tester.tap(find.byKey(const Key('confirm-no-order-r')));
    await tester.pumpAndSettle();
    expect(calls, 0);
    await tester.tap(find.text('返回核对'));
    await tester.pumpAndSettle();
    expect(calls, 0);
    await tester.tap(find.byKey(const Key('confirm-no-order-r')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('confirm-no-order-submit')));
    await tester.pumpAndSettle();
    expect(calls, 1);
    expect(starts, 0);
    expect(find.byKey(const Key('confirm-no-order-r')), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'known pending order offers reconciliation without no-order bypass',
      (tester) async {
    await _pumpMonitor(
        tester,
        MockClient((req) async => _json(switch (req.url.path) {
              '/api/rules' => [
                  _rule(
                      state: 'awaiting_payment',
                      orderId: 'known',
                      orderState: 'pending_payment')
                ],
              '/api/venues' => [],
              _ => <String, dynamic>{},
            })));
    expect(find.text('核对订单并更新进度'), findsOneWidget);
    expect(find.byKey(const Key('confirm-no-order-r')), findsNothing);
  });

  testWidgets('expired goal cannot be enabled and deletion failure is visible',
      (tester) async {
    await _pumpMonitor(tester, MockClient((req) async {
      if (req.method == 'DELETE') return _json({'error': '请先核对订单'}, 409);
      return _json(switch (req.url.path) {
        '/api/rules' => [
            _rule(state: 'expired', orderId: 'paid', orderState: 'confirmed')
          ],
        '/api/venues' => [],
        _ => <String, dynamic>{},
      });
    }));
    expect(tester.widget<Switch>(find.byType(Switch)).onChanged, isNull);
    await tester.tap(find.byTooltip('删除'));
    await tester.pumpAndSettle();
    expect(find.textContaining('删除失败'), findsOneWidget);
    expect(find.text('待核对的三段目标'), findsOneWidget);
  });
}

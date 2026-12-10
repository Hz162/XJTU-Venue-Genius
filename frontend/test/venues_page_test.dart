import 'dart:async';
import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/pages/venues_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';

void main() {
  testWidgets('venue notice is shown and retry recovers the venue list', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var venueRequests = 0;
    final client = MockClient((req) async {
      if (req.url.path == '/api/venues') {
        venueRequests++;
        return http.Response(
          jsonEncode(venueRequests == 1
              ? {'ok': false, 'notice': '场馆系统暂时维护', 'message': '场馆系统暂时维护'}
              : [
                  {'id': 101, 'name': '恢复后的场馆'}
                ]),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('[]', 200);
    });
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: VenuesPage(api: ApiService('http://test', client: client)),
      ),
    ));
    await tester.pumpAndSettle();

    expect(find.text('场馆系统暂时维护'), findsOneWidget);
    expect(find.textContaining('Unsupported operation'), findsNothing);
    await tester.tap(find.widgetWithText(TextButton, '重试'));
    await tester.pumpAndSettle();
    expect(find.text('恢复后的场馆'), findsOneWidget);
    expect(find.text('场馆系统暂时维护'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('null venue response reports an error without sorting error', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final client = MockClient((_) async => http.Response('null', 200));
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: VenuesPage(api: ApiService('http://test', client: client)),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.textContaining('Unsupported operation'), findsNothing);
    expect(find.text('场馆列表响应格式异常，请稍后重试'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('empty venue array renders the empty state', (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final client = MockClient((_) async => http.Response('[]', 200));
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: VenuesPage(api: ApiService('http://test', client: client)),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.text('当天暂无开放时段'), findsOneWidget);
    expect(find.textContaining('Unsupported operation'), findsNothing);
    expect(find.text('重试'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('unexpected venue response reports a load error', (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final client = MockClient((_) async => http.Response('{}', 200));
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: VenuesPage(api: ApiService('http://test', client: client)),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.text('场馆列表响应格式异常，请稍后重试'), findsOneWidget);
    expect(find.textContaining('Unsupported operation'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('venue sidebar can resize within bounds and shows full names', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    const longName = '兴庆校区文体中心三楼羽毛球馆';
    final client = MockClient(
      (req) async => http.Response(
        req.url.path == '/api/venues'
            ? jsonEncode([
                {'id': 1, 'name': longName},
              ])
            : '[]',
        200,
        headers: {'content-type': 'application/json; charset=utf-8'},
      ),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: VenuesPage(api: ApiService('http://test', client: client)),
        ),
      ),
    );
    await tester.pumpAndSettle();
    final pane = find.byKey(const Key('venue-list-pane'));
    final handle = find.byKey(const Key('venue-list-resize-handle'));
    final initialWidth = tester.getSize(pane).width;
    await tester.drag(handle, const Offset(100, 0));
    await tester.pumpAndSettle();
    expect(tester.getSize(pane).width, greaterThan(initialWidth));
    await tester.drag(handle, const Offset(1000, 0));
    await tester.pumpAndSettle();
    expect(tester.getSize(pane).width, lessThanOrEqualTo(520));
    await tester.drag(handle, const Offset(-1000, 0));
    await tester.pumpAndSettle();
    expect(tester.getSize(pane).width, greaterThanOrEqualTo(200));
    final name = tester.widget<Text>(find.text(longName).first);
    expect(name.maxLines, isNull);
    expect(name.overflow, isNot(TextOverflow.ellipsis));
    expect(tester.takeException(), isNull);
  });
  testWidgets(
    'VenuesPage loads venues, shows matrix, and allows multi-slot selection',
    (tester) async {
      tester.view.physicalSize = const Size(1280, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = MockClient((req) async {
        if (req.url.path == '/api/venues') {
          return http.Response(
            jsonEncode([
              {
                'id': 101,
                'name': '思源羽毛球馆',
                'address': '兴庆校区',
                'advanceDay': 3,
                'advanceNum': 4,
                'favorite': true,
              },
              {
                'id': 103,
                'name': '兴庆游泳馆',
                'address': '兴庆校区',
                'advanceDay': 3,
                'advanceNum': 2,
                'favorite': false,
              },
            ]),
            200,
            headers: {'content-type': 'application/json; charset=utf-8'},
          );
        }
        if (req.url.path == '/api/venues/101/slots') {
          return http.Response(
            jsonEncode([
              {
                'areaDetailId': 1,
                'areaName': '3号场',
                'stockId': 10,
                'timeSlot': '18:00-19:00',
                'price': 20,
                'date': '2099-12-31',
                'surplus': 1,
                'allCount': 1,
              },
              {
                'areaDetailId': 2,
                'areaName': '3号场',
                'stockId': 11,
                'timeSlot': '19:00-20:00',
                'price': 20,
                'date': '2099-12-31',
                'surplus': 1,
                'allCount': 1,
              },
              {
                'areaDetailId': 3,
                'areaName': '4号场',
                'stockId': 10,
                'timeSlot': '18:00-19:00',
                'price': 20,
                'date': '2099-12-31',
                'surplus': 0,
                'allCount': 1,
              },
            ]),
            200,
            headers: {'content-type': 'application/json; charset=utf-8'},
          );
        }
        return http.Response('[]', 200);
      });

      var quickRuleInvoked = false;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: VenuesPage(
              api: ApiService('http://127.0.0.1:18722', client: client),
              onQuickCreateRule: (_, __, ___) => quickRuleInvoked = true,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('思源羽毛球馆'), findsWidgets);
      expect(find.text('3号场'), findsOneWidget);
      expect(find.text('已满'), findsOneWidget);

      await tester.tap(find.byKey(const Key('slot-10:1')));
      await tester.tap(find.byKey(const Key('slot-11:2')));
      await tester.pumpAndSettle();

      expect(find.textContaining('立即预订（2个时段'), findsOneWidget);
      await tester.tap(find.text('转为监控规则'));
      await tester.pumpAndSettle();
      expect(quickRuleInvoked, isTrue);
    },
  );

  testWidgets('out-of-order slot response from prior venue is discarded', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final slowVenueA = Completer<http.Response>();
    var venueACalls = 0;

    final client = MockClient((req) async {
      if (req.url.path == '/api/venues') {
        return http.Response(
          jsonEncode([
            {
              'id': 101,
              'name': '场馆A',
              'advanceDay': 7,
              'advanceNum': 4,
              'favorite': true,
            },
            {
              'id': 102,
              'name': '场馆B',
              'advanceDay': 3,
              'advanceNum': 4,
              'favorite': false,
            },
          ]),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (req.url.path == '/api/venues/101/slots') {
        venueACalls++;
        if (venueACalls == 1) {
          return slowVenueA.future;
        }
      }
      if (req.url.path == '/api/venues/102/slots') {
        return http.Response(
          jsonEncode([
            {
              'areaDetailId': 99,
              'areaName': 'B专场',
              'stockId': 20,
              'timeSlot': '18:00-19:00',
              'price': 10,
              'date': '2026-12-05',
              'surplus': 1,
              'allCount': 1,
            },
          ]),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('[]', 200);
    });

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: VenuesPage(
            api: ApiService('http://127.0.0.1:18722', client: client),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();

    await tester.tap(find.text('场馆B'));
    await tester.pumpAndSettle();
    expect(find.text('B专场'), findsOneWidget);

    slowVenueA.complete(
      http.Response(
        jsonEncode([
          {
            'areaDetailId': 1,
            'areaName': 'A旧场',
            'stockId': 10,
            'timeSlot': '18:00-19:00',
            'price': 20,
            'date': '2026-12-05',
            'surplus': 1,
            'allCount': 1,
          },
        ]),
        200,
        headers: {'content-type': 'application/json; charset=utf-8'},
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('B专场'), findsOneWidget);
    expect(find.text('A旧场'), findsNothing);
  });

  testWidgets(
    'direct bookNow enforces XJTU server place.js single-order same-court & consecutive-hour boundary',
    (tester) async {
      tester.view.physicalSize = const Size(1280, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      var prepareCalls = 0;
      final client = MockClient((req) async {
        const headers = {'content-type': 'application/json; charset=utf-8'};
        if (req.url.path == '/api/venues') {
          return http.Response(
            jsonEncode([
              {'id': 362, 'name': '雁塔匹克球场', 'advanceDay': 3, 'advanceNum': 2},
            ]),
            200,
            headers: headers,
          );
        }
        if (req.url.path == '/api/venues/362/slots') {
          return http.Response(
            jsonEncode([
              {
                'areaDetailId': 1,
                'areaName': '场地1',
                'stockId': 10,
                'timeSlot': '08:00-09:00',
                'price': 20,
                'date': '2099-12-31',
                'surplus': 1,
                'allCount': 1,
              },
              {
                'areaDetailId': 2,
                'areaName': '场地1',
                'stockId': 12,
                'timeSlot': '14:00-15:00',
                'price': 20,
                'date': '2099-12-31',
                'surplus': 1,
                'allCount': 1,
              },
            ]),
            200,
            headers: headers,
          );
        }
        if (req.url.path == '/api/booking/prepare') {
          prepareCalls++;
        }
        return http.Response('{}', 200, headers: headers);
      });

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: VenuesPage(
              api: ApiService('http://127.0.0.1:18722', client: client),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Select two non-consecutive time slots on the same court (08:00-09:00 and 14:00-15:00)
      await tester.tap(find.byKey(const Key('slot-10:1')));
      await tester.tap(find.byKey(const Key('slot-12:2')));
      await tester.pumpAndSettle();

      await tester.tap(find.textContaining('立即预订（2个时段'));
      await tester.pumpAndSettle();

      expect(prepareCalls, 0);
      expect(find.textContaining('连续时段'), findsOneWidget);
    },
  );

  testWidgets(
    'unreleased future date shows release estimate banner, preselect template matrix, and schedules sprint rule',
    (tester) async {
      tester.view.physicalSize = const Size(1440, 860);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final bj = DateTime.now().toUtc().add(const Duration(hours: 8));
      final today = DateTime.utc(bj.year, bj.month, bj.day);
      String fmt(DateTime d) =>
          '${d.year}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';
      final todayStr = fmt(today);
      final unreleasedDateStr = fmt(
        today.add(const Duration(days: 5)),
      ); // advDay=3 -> +5d is unreleased
      final expectedReleaseStr = fmt(
        today.add(const Duration(days: 2)),
      ); // +5d - 3d = +2d

      final client = MockClient((req) async {
        const headers = {'content-type': 'application/json; charset=utf-8'};
        if (req.url.path == '/api/venues') {
          return http.Response(
            jsonEncode([
              {'id': 301, 'name': '东南网球场', 'advanceDay': 3, 'advanceNum': 2},
            ]),
            200,
            headers: headers,
          );
        }
        if (req.url.path == '/api/venues/301/slots') {
          final qDate = req.url.queryParameters['date'] ?? '';
          if (qDate == todayStr) {
            return http.Response(
              jsonEncode([
                {
                  'areaDetailId': 1,
                  'areaName': '东南1号场',
                  'stockId': 10,
                  'timeSlot': '18:00-19:00',
                  'price': 30,
                  'date': todayStr,
                  'surplus': 0,
                  'allCount': 1,
                },
                {
                  'areaDetailId': 2,
                  'areaName': '东南2号场',
                  'stockId': 10,
                  'timeSlot': '18:00-19:00',
                  'price': 30,
                  'date': todayStr,
                  'surplus': 0,
                  'allCount': 1,
                },
              ]),
              200,
              headers: headers,
            );
          }
          // Unreleased future date returns empty list from server
          return http.Response('[]', 200, headers: headers);
        }
        return http.Response('{}', 200, headers: headers);
      });

      String? capturedDate;
      List<String> capturedCourts = [];
      List<String> capturedTimes = [];

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: VenuesPage(
              api: ApiService('http://127.0.0.1:18722', client: client),
              onQuickCreateRule: (v, date, slots) {
                capturedDate = date;
                capturedCourts = slots.map((s) => s.areaName).toList();
                capturedTimes = slots.map((s) => s.timeSlot).toList();
              },
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Tap the unreleased +5d date chip
      await tester.tap(find.byKey(Key('unreleased-date-$unreleasedDateStr')));
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('unreleased-date-banner')), findsOneWidget);
      expect(find.textContaining(expectedReleaseStr), findsWidgets);
      // Template matrix preserved known court names from today!
      expect(find.text('东南1号场'), findsOneWidget);

      // Future-day preview reuses the real venue schedule instead of inventing hours.
      expect(find.text('19:00-20:00'), findsNothing);
      final targetCell = find.byKey(const Key('slot-9000:1'));
      await tester.ensureVisible(targetCell);
      await tester.pumpAndSettle();
      await tester.tap(targetCell);
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('schedule-sprint-btn')));
      await tester.pumpAndSettle();

      expect(capturedDate, unreleasedDateStr);
      expect(capturedCourts, ['东南1号场']);
      expect(capturedTimes, ['18:00-19:00']);
    },
  );
}

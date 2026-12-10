// Documentation figures use only these synthetic API replies; no network calls.
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:xjtu_venue_genius/models/event_models.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/pages/login_page.dart';
import 'package:xjtu_venue_genius/pages/mfa_page.dart';
import 'package:xjtu_venue_genius/pages/monitor_page.dart';
import 'package:xjtu_venue_genius/pages/orders_page.dart';
import 'package:xjtu_venue_genius/pages/venues_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/services/native_service.dart';
import 'package:xjtu_venue_genius/theme/app_theme.dart';
import 'package:xjtu_venue_genius/widgets/rule_editor_dialog.dart';
import 'package:xjtu_venue_genius/widgets/pay_password_dialog.dart';

void main() {
  testWidgets('render full manual figures using synthetic data', (
    tester,
  ) async {
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await (FontLoader(
      'NotoSansSC',
    )..addFont(rootBundle.load('assets/fonts/NotoSansSC-Regular.ttf'))).load();
    final iconPath =
        Platform.environment['MANUAL_ICON_FONT'] ??
        'D:/Development/flutter/bin/cache/dart-sdk/bin/resources/devtools/assets/fonts/MaterialIcons-Regular.otf';
    final iconBytes = await tester.runAsync(() => File(iconPath).readAsBytes());
    await (FontLoader(
      'MaterialIcons',
    )..addFont(Future.value(ByteData.sublistView(iconBytes!)))).load();
    final venues = [
      {
        'id': 42,
        'name': '文体中心三楼羽毛球场地',
        'address': '兴庆校区',
        'advanceNum': 2,
        'advanceDay': 2,
        'favorite': true,
      },
      {
        'id': 55,
        'name': '文体中心室内网球馆',
        'address': '兴庆校区',
        'advanceNum': 2,
        'advanceDay': 4,
      },
      {
        'id': 101,
        'name': '创新港气膜馆羽毛球场',
        'address': '创新港',
        'advanceNum': 2,
        'advanceDay': 2,
      },
    ];
    final rule = {
      'id': 'example',
      'name': '晚间三段全部需要（示例）',
      'venueId': 42,
      'venueName': '文体中心三楼羽毛球场地',
      'enabled': true,
      'priority': 1,
      'mode': 'watch',
      'dateMode': 'fixed',
      'fixedDate': '2026-12-12',
      'bookingGoal': 'all',
      'allowPartialBooking': true,
      'timeSlots': ['18:01-19:00', '19:01-20:00', '20:01-21:00'],
      'courtPolicy': {
        'sameCourtMode': 'require_same',
        'fallbackScope': 'any',
        'preferredCourts': ['1号场', '2号场'],
      },
      'progress': {
        'targetDate': '2026-12-12',
        'lockedCourt': '1号场',
        'state': 'partial',
        'orders': [
          {
            'orderId': 'DEMO-001',
            'slotKeys': ['18:00-19:00'],
            'court': '1号场',
            'state': 'confirmed',
          },
        ],
      },
    };
    final api = ApiService(
      'http://documentation.invalid',
      client: MockClient((req) async {
        Object data = {};
        switch (req.url.path) {
          case '/api/auth/status':
            data = {'loggedIn': false, 'sessionAlive': false};
            break;
          case '/api/auth/mfa/init':
            data = {'target': '138****0000', 'type': 'securephone'};
            break;
          case '/api/venues':
            data = venues;
            break;
          case '/api/rules':
            data = [rule];
            break;
          case '/api/settings':
            data = const AppSettings().toJson();
            break;
          case '/api/vault/status':
            data = {'hasPayPassword': true, 'hasPassword': true};
            break;
          case '/api/orders':
            data = {
              'orders': [
                {
                  'orderId': 'DEMO-001',
                  'venueName': '文体中心三楼羽毛球场地',
                  'status': 1,
                  'statusText': '预订成功',
                  'createdAt': '2026-12-10 08:40:03',
                  'price': 15,
                  'canCancel': true,
                  'canPay': false,
                  'details': [
                    {
                      'date': '2026-12-12',
                      'timeSlot': '18:01-19:00',
                      'areaName': '1号场',
                      'price': 15,
                      'serviceId': '42',
                      'serviceName': '文体中心三楼羽毛球场地',
                    },
                  ],
                },
                {
                  'orderId': 'DEMO-002',
                  'venueName': '文体中心室内网球馆',
                  'status': 0,
                  'statusText': '待支付',
                  'createdAt': '2026-12-10 08:41:10',
                  'price': 80,
                  'canCancel': true,
                  'canPay': true,
                  'paymentUrl': 'https://example.invalid/pay',
                  'details': [
                    {
                      'date': '2026-12-12',
                      'timeSlot': '19:01-20:00',
                      'areaName': '室内2号场',
                      'price': 80,
                      'serviceId': '55',
                      'serviceName': '文体中心室内网球馆',
                    },
                  ],
                },
              ],
              'page': 1,
              'pageSize': 20,
              'hasMore': false,
              'oauthLoginUrl': 'https://example.invalid/login',
            };
            break;
        }
        if (req.url.path.contains('/slots')) {
          data = [
            for (var court = 1; court <= 4; court++)
              for (var hour = 18; hour <= 21; hour++)
                {
                  'areaDetailId': court * 10 + hour,
                  'stockId': hour,
                  'areaName': '$court号场',
                  'timeSlot': '$hour:01-${hour + 1}:00',
                  'date': req.url.queryParameters['date'] ?? '2026-12-12',
                  'price': 15,
                  'surplus': (court + hour) % 4 == 0 ? 0 : 1,
                  'allCount': 1,
                  'usingNum': (court + hour) % 4 == 0 ? 1 : 0,
                  'serviceId': '42',
                },
          ];
        }
        return http.Response(
          jsonEncode(data),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }),
    );
    Future<void> show(
      Widget child,
      String name,
      Size size, {
      bool scaffold = true,
    }) async {
      tester.view.physicalSize = size;
      await tester.pumpWidget(
        RepaintBoundary(
          key: const Key('figure'),
          child: MaterialApp(
            debugShowCheckedModeBanner: false,
            theme: buildAppTheme(),
            home: scaffold ? Scaffold(body: child) : child,
          ),
        ),
      );
      await tester.pumpAndSettle();
      if (name == 'venues') {
        final target = DateTime.now().toUtc().add(
          const Duration(hours: 8, days: 2),
        );
        final label =
            '${target.month.toString().padLeft(2, '0')}-${target.day.toString().padLeft(2, '0')}';
        await tester.tap(find.text(label).first);
        await tester.pumpAndSettle();
      }
      expect(tester.takeException(), isNull);
      await expectLater(
        find.byKey(const Key('figure')),
        matchesGoldenFile('images/$name.png'),
      );
      await tester.pumpWidget(const SizedBox());
    }

    await show(
      LoginPage(api: api, native: NativeService(), onLoginSuccess: () {}),
      'login',
      const Size(660, 560),
      scaffold: false,
    );
    await show(
      MfaPage(
        api: api,
        native: NativeService(),
        isSafetyVerify: true,
        reason: '新设备需要完成安全验证（示例）',
        onVerified: () {},
      ),
      'mfa',
      const Size(660, 580),
      scaffold: false,
    );
    await show(VenuesPage(api: api), 'venues', const Size(1180, 600));
    await show(
      MonitorPage(
        api: api,
        engineStatus: const EngineStatus(
          state: 'idle',
          pollCount: 36,
          activeRuleCount: 1,
          hasMemoryPassword: true,
          recentLogs: [
            LogEntry(
              timestamp: '08:40:01',
              level: 'info',
              message: '示例：开始查询目标场馆',
            ),
            LogEntry(
              timestamp: '08:40:03',
              level: 'success',
              message: '示例：第一段已确认，继续补齐剩余需求',
            ),
          ],
        ),
        onStatusChanged: (_) {},
      ),
      'monitor',
      const Size(1180, 630),
    );
    await show(
      OrdersPage(api: api, native: NativeService()),
      'orders',
      const Size(1180, 600),
    );
    await show(
      const RuleEditorDialog(
        venues: [
          Venue(id: 42, name: '文体中心三楼羽毛球场地', advanceNum: 2, advanceDay: 2),
        ],
        knownCourts: ['1号场', '2号场', '3号场'],
        initialRule: WatchRule(
          name: '晚间三段全部需要',
          venueId: 42,
          venueName: '文体中心三楼羽毛球场地',
          bookingGoal: 'all',
          allowPartialBooking: true,
          timeSlots: ['18:01-19:00', '19:01-20:00', '20:01-21:00'],
          courtPolicy: CourtPolicy(sameCourtMode: 'require_same'),
        ),
      ),
      'rule',
      const Size(760, 1100),
    );
    tester.view.physicalSize = const Size(660, 450);
    await tester.pumpWidget(
      RepaintBoundary(
        key: const Key('figure'),
        child: MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildAppTheme(),
          home: Scaffold(
            body: Builder(
              builder: (context) => TextButton(
                onPressed: () => showPayPasswordDialog(
                  context,
                  title: '输入一卡通支付密码',
                  showSaveCheckbox: true,
                ),
                child: const Text('支付'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('支付'));
    await tester.pumpAndSettle();
    await expectLater(
      find.byKey(const Key('figure')),
      matchesGoldenFile('images/payment.png'),
    );
    await tester.pumpWidget(const SizedBox());
  });
}

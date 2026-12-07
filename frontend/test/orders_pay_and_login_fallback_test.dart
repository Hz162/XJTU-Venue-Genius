import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/pages/login_page.dart';
import 'package:xjtu_venue_genius/pages/orders_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/services/native_service.dart';

void main() {
  testWidgets(
      'LoginPage shows auto-login fallback notice and prefills remembered account',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/auth/status') {
        return http.Response(
          jsonEncode({
            'loggedIn': false,
            'sessionAlive': false,
            'rememberedAccount': '2213000001',
            'autoLoginFallback': true,
            'autoLoginError': '自动登录连续失败已达上限，已切换为手动登录',
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200, headers: headers);
    });

    await tester.pumpWidget(MaterialApp(
      home: LoginPage(
        api: ApiService('http://127.0.0.1:18722', client: client),
        native: NativeService(),
        onLoginSuccess: () {},
      ),
    ));
    await tester.pumpAndSettle();

    expect(find.textContaining('自动登录连续失败已达上限'), findsOneWidget);
    expect(find.text('2213000001'), findsOneWidget);
  });

  testWidgets(
      'OrdersPage pays unpaid order directly and prompts PIN when passwordNeeded',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    var orderStatus = 0;
    final payCalls = <Map<String, dynamic>>[];

    final client = MockClient((req) async {
      const headers = {'content-type': 'application/json; charset=utf-8'};
      if (req.url.path == '/api/orders') {
        return http.Response(
          jsonEncode({
            'orders': [
              {
                'orderId': 'ORD-42',
                'status': orderStatus,
                'statusText': orderStatus == 0 ? '预订中' : '预订成功',
                'venueName': '文体中心羽毛球馆',
                'createdAt': '2026-12-07 12:00:00',
                'price': 40.0,
                'canPay': orderStatus == 0,
                'canCancel': true,
                'hasStarted': false,
                'paymentUrl': 'http://202.117.17.144:8080/web/pay/show.html?id=ORD-42',
                'details': [
                  {
                    'date': '2099-12-31',
                    'timeSlot': '18:00-19:00',
                    'areaName': '1号场',
                    'price': 40.0,
                    'serviceId': '42',
                    'serviceName': '文体中心羽毛球馆',
                  }
                ],
              }
            ],
            'page': 1,
            'pageSize': 20,
            'hasMore': false,
          }),
          200,
          headers: headers,
        );
      }
      if (req.url.path == '/api/orders/ORD-42/pay' && req.method == 'POST') {
        final body = req.body.isEmpty
            ? <String, dynamic>{}
            : (jsonDecode(req.body) as Map<String, dynamic>);
        payCalls.add(body);
        final pin = (body['payPassword'] as String?) ?? '';
        if (pin.isEmpty) {
          return http.Response(
            jsonEncode({
              'success': false,
              'orderId': 'ORD-42',
              'paidAmount': 40.0,
              'passwordNeeded': true,
              'errorKind': 'password_needed',
              'message': '订单金额 ¥40.00 需输入 6 位一卡通支付密码',
            }),
            200,
            headers: headers,
          );
        }
        orderStatus = 1;
        return http.Response(
          jsonEncode({
            'success': true,
            'orderId': 'ORD-42',
            'paidAmount': 40.0,
            'message': '一卡通自动支付成功',
          }),
          200,
          headers: headers,
        );
      }
      return http.Response('{}', 200, headers: headers);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: OrdersPage(
          api: ApiService('http://127.0.0.1:18722', client: client),
          native: NativeService(),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('pay-order-ORD-42')));
    await tester.pumpAndSettle();

    // Password dialog should pop up because order >= 30 and no PIN was stored.
    expect(find.byKey(const Key('pay-password-input')), findsOneWidget);
    await tester.enterText(find.byKey(const Key('pay-password-input')), '246810');
    await tester.tap(find.byKey(const Key('pay-password-confirm')));
    await tester.pumpAndSettle();

    expect(payCalls.length, 2);
    expect(payCalls.last['payPassword'], '246810');
    expect(find.text('预订成功'), findsOneWidget);
  });
}

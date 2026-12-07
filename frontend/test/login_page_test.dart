import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/pages/login_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/services/native_service.dart';

void main() {
  testWidgets('auto-advances when cookie session is already alive',
      (tester) async {
    var loggedInCalled = false;
    final client = MockClient((req) async {
      if (req.url.path == '/api/auth/status') {
        return http.Response(
          jsonEncode({
            'loggedIn': true,
            'account': '2213000001',
            'rememberedAccount': '2213000001',
            'hasMemoryPassword': false,
            'sessionAlive': true,
          }),
          200,
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: LoginPage(
        api: ApiService('http://127.0.0.1:18722', client: client),
        native: NativeService(),
        onLoginSuccess: () => loggedInCalled = true,
      ),
    ));
    await tester.pumpAndSettle();

    expect(loggedInCalled, isTrue);
  });

  testWidgets(
      'prefills rememberedAccount without password and routes mfa_needed to MfaPage',
      (tester) async {
    final client = MockClient((req) async {
      if (req.url.path == '/api/auth/status') {
        return http.Response(
          jsonEncode({
            'loggedIn': false,
            'account': '',
            'rememberedAccount': '2213000001',
            'hasMemoryPassword': false,
            'sessionAlive': false,
          }),
          200,
        );
      }
      if (req.url.path == '/api/auth/login') {
        return http.Response(
          jsonEncode({
            'status': 'mfa_needed',
            'reason': '需要二次安全认证',
            'isSafetyVerify': true,
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (req.url.path == '/api/auth/mfa/init') {
        return http.Response(
          jsonEncode({'target': '138****8888', 'type': 'securephone'}),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: LoginPage(
        api: ApiService('http://127.0.0.1:18722', client: client),
        native: NativeService(),
        onLoginSuccess: () {},
      ),
    ));
    await tester.pumpAndSettle();

    final accountField =
        tester.widget<TextField>(find.byKey(const Key('login-account')));
    final passwordField =
        tester.widget<TextField>(find.byKey(const Key('login-password')));
    expect(accountField.controller?.text, '2213000001');
    expect(passwordField.controller?.text, '');

    await tester.enterText(find.byKey(const Key('login-password')), 'pw123');
    await tester.tap(find.byKey(const Key('login-submit')));
    await tester.pumpAndSettle();

    expect(find.textContaining('二次安全认证'), findsWidgets);
    expect(find.textContaining('138****8888'), findsOneWidget);
  });
}

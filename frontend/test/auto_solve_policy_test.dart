import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/services/auto_solve_policy.dart';

ApiService _api({
  required bool mock,
  required bool autoSolve,
  bool healthOk = true,
  String baseUrl = 'http://127.0.0.1:18722',
}) {
  final client = MockClient((req) async {
    if (req.url.path == '/api/health') {
      return http.Response(jsonEncode({'ok': healthOk, 'mock': mock}), 200);
    }
    if (req.url.path == '/api/settings') {
      return http.Response(
        jsonEncode(AppSettings(autoSolveCaptcha: autoSolve).toJson()),
        200,
      );
    }
    return http.Response('{}', 404);
  });
  return ApiService(baseUrl, client: client);
}

void main() {
  group('AppSettings.autoSolveCaptcha', () {
    test('defaults to false', () {
      expect(const AppSettings().autoSolveCaptcha, isFalse);
      expect(AppSettings.fromJson({}).autoSolveCaptcha, isFalse);
    });

    test('round-trips through JSON', () {
      final json = const AppSettings(autoSolveCaptcha: true).toJson();
      expect(json['autoSolveCaptcha'], isTrue);
      expect(AppSettings.fromJson(json).autoSolveCaptcha, isTrue);
      expect(
        AppSettings.fromJson(const AppSettings().toJson()).autoSolveCaptcha,
        isFalse,
      );
    });
  });

  group('AutoSolvePolicy.isLocalhostUrl', () {
    test('accepts loopback hosts', () {
      expect(AutoSolvePolicy.isLocalhostUrl('http://127.0.0.1:18722'), isTrue);
      expect(AutoSolvePolicy.isLocalhostUrl('http://localhost:8080'), isTrue);
      expect(AutoSolvePolicy.isLocalhostUrl('http://[::1]:18722'), isTrue);
    });

    test('rejects non-loopback hosts', () {
      expect(
          AutoSolvePolicy.isLocalhostUrl('http://202.117.17.144:8080'), isFalse);
      expect(AutoSolvePolicy.isLocalhostUrl('http://example.com'), isFalse);
    });
  });

  group('AutoSolvePolicy.enabled', () {
    test('true when mock backend, setting on, and localhost', () async {
      expect(
          await AutoSolvePolicy.enabled(_api(mock: true, autoSolve: true)),
          isTrue);
    });

    test('true when real backend (mock=false), setting on, and localhost',
        () async {
      expect(
          await AutoSolvePolicy.enabled(_api(mock: false, autoSolve: true)),
          isTrue);
    });

    test('false when backend health is not ok', () async {
      expect(
        await AutoSolvePolicy.enabled(
            _api(mock: false, autoSolve: true, healthOk: false)),
        isFalse,
      );
    });

    test('false when setting is off', () async {
      expect(
          await AutoSolvePolicy.enabled(_api(mock: true, autoSolve: false)),
          isFalse);
    });

    test('false when base URL is not localhost', () async {
      expect(
        await AutoSolvePolicy.enabled(_api(
            mock: true, autoSolve: true, baseUrl: 'http://example.com')),
        isFalse,
      );
    });
  });
}

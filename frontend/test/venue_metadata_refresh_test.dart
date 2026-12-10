import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:xjtu_venue_genius/pages/venues_page.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';

void main() {
  testWidgets(
      'metadata becoming available is adopted when refreshing venue use',
      (tester) async {
    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var cap = 0;
    final client = MockClient((req) async {
      final body = req.url.path == '/api/venues'
          ? [
              {
                'id': 999,
                'name': '新场馆',
                'advanceNum': cap,
                'advanceNumSource': cap > 0 ? 'live' : 'unknown'
              }
            ]
          : req.url.path.endsWith('/booking-limit')
              ? {
                  'venueId': 999,
                  'venueName': '新场馆',
                  'limit': cap,
                  'source': cap > 0 ? 'live' : 'unknown'
                }
              : [];
      return http.Response(jsonEncode(body), 200,
          headers: {'content-type': 'application/json; charset=utf-8'});
    });
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: VenuesPage(api: ApiService('http://test', client: client)))));
    await tester.pumpAndSettle();
    expect(find.textContaining('未取得上限，暂按单段提交'), findsOneWidget);
    cap = 4;
    await tester.tap(find.byTooltip('刷新余量'));
    await tester.pumpAndSettle();
    expect(find.textContaining('单笔连订上限 4 段'), findsOneWidget);
  });
}

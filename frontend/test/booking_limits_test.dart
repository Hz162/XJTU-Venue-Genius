import 'dart:async';
import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/theme/app_theme.dart';
import 'package:xjtu_venue_genius/widgets/rule_editor_dialog.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';

Future<void> showEditor(WidgetTester tester, RuleEditorDialog dialog) async {
  tester.view.physicalSize = const Size(1000, 1400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(MaterialApp(
    theme: buildAppTheme(),
    home: Scaffold(body: dialog),
  ));
  await tester.pumpAndSettle();
}

void main() {
  test('missing or invalid venue limit is unknown rather than eight', () {
    expect(const Venue(id: 999, name: '新场馆').advanceNum, 0);
    expect(Venue.fromJson({'id': 999}).advanceNum, 0);
    expect(Venue.fromJson({'id': 999, 'advanceNum': -2}).advanceNum, 0);
  });

  testWidgets('unknown limit is explicit and never inferred from presets',
      (tester) async {
    await showEditor(
        tester,
        const RuleEditorDialog(
          venues: [Venue(id: 999, name: '新场馆')],
        ));
    expect(find.textContaining('未取得上限，暂按单段提交'), findsOneWidget);
    expect(find.textContaining('单笔连订上限 8 段'), findsNothing);
  });

  testWidgets('actual run does not replace known venue limit in description',
      (tester) async {
    await showEditor(
        tester,
        RuleEditorDialog(
          venues: const [Venue(id: 42, name: '场馆', advanceNum: 4)],
          loadSlots: (_, __) async => const [
            AreaSlot(
                areaDetailId: 1,
                areaName: '场地1',
                stockId: 1,
                timeSlot: '18:00-19:00',
                price: 0,
                date: ''),
          ],
        ));
    expect(find.textContaining('单笔连订上限 4 段'), findsOneWidget);
    expect(find.textContaining('来源：场馆接口'), findsOneWidget);
  });

  testWidgets('manually entered court stays editable without a fetched list',
      (tester) async {
    await showEditor(
        tester,
        const RuleEditorDialog(
          venues: [Venue(id: 999, name: '新场馆')],
          initialRule: WatchRule(
              name: '规则',
              venueId: 999,
              venueName: '新场馆',
              courtPolicy: CourtPolicy(preferredCourts: ['场地甲'])),
        ));
    final input = find.widgetWithText(TextField, '场地名称（暂未取得列表，逗号分隔）');
    expect(input, findsOneWidget);
    await tester.ensureVisible(input);
    await tester.enterText(input, '场地甲, 场地乙');
    await tester.pump();
    expect(input, findsOneWidget);
    expect(find.widgetWithText(FilterChip, '场地乙'), findsNothing);
  });

  test('booking limit API sends expected identity and keeps cache provenance',
      () async {
    final client = MockClient((request) async {
      expect(request.url.path, '/api/venues/101/booking-limit');
      expect(request.url.queryParameters['venueName'], '创新港一号巨构羽毛球场');
      return http.Response(
          jsonEncode({
            'venueId': 101,
            'limit': 2,
            'source': 'cached_live',
            'venueName': '接口实际名称',
            'updatedAt': '2026-12-10T00:30:00Z',
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'});
    });
    final info = await ApiService('http://test', client: client)
        .fetchBookingLimit(101, venueName: '创新港一号巨构羽毛球场');
    expect(info.sourceLabel, '本地接口缓存');
    expect(info.updatedAtLabel, '2026-12-10 08:30:00（北京时间）');
    expect(info.provenance, contains('接口实际名称'));
  });

  testWidgets('school notice is preserved and stops further date requests',
      (tester) async {
    var requests = 0;
    await showEditor(
        tester,
        RuleEditorDialog(
          venues: const [Venue(id: 101, name: '场馆')],
          loadSchedule: (_, __) async {
            requests++;
            return const SlotsResponse(slots: [], notice: '未到可预订时间');
          },
        ));
    expect(requests, 1);
    expect(find.textContaining('学校服务提示：未到可预订时间'), findsOneWidget);
    expect(find.textContaining('不代表目标日没有场地'), findsOneWidget);
    expect(find.textContaining('单笔连订上限 8 段'), findsNothing);
  });

  testWidgets(
      'empty catalogue editor requests named cap and shows historical identity',
      (tester) async {
    await showEditor(
        tester,
        RuleEditorDialog(
          venues: const [],
          initialRule: const WatchRule(
              name: '气膜规则', venueId: 101, venueName: '创新港气膜馆羽毛球场'),
          loadNamedBookingLimit: (id, name) async {
            expect(id, 101);
            expect(name, '创新港气膜馆羽毛球场');
            return const BookingLimitInfo(
                venueId: 101,
                limit: 2,
                source: 'v1_manual',
                historicalVenueName: '创新港气膜馆羽毛球场');
          },
        ));
    expect(find.textContaining('单笔连订上限 2 段（来源：v1 说明书）'), findsOneWidget);
    expect(find.textContaining('v1 记录场馆：创新港气膜馆羽毛球场（ID 101）'), findsOneWidget);
  });

  testWidgets(
      'identity conflict remains unknown and does not relabel saved venue',
      (tester) async {
    await showEditor(
        tester,
        RuleEditorDialog(
          venues: const [],
          initialRule: const WatchRule(
              name: '巨构规则', venueId: 101, venueName: '创新港一号巨构羽毛球场'),
          loadNamedBookingLimit: (_, __) async => const BookingLimitInfo(
            venueId: 101,
            historicalVenueName: '创新港气膜馆羽毛球场',
            notice: '历史场馆名称与当前规则不一致，请重新确认场馆',
          ),
        ));
    expect(find.textContaining('未取得上限，暂按单段提交'), findsOneWidget);
    expect(find.text('历史场馆名称与当前规则不一致，请重新确认场馆'), findsOneWidget);
    expect(find.text('创新港一号巨构羽毛球场'), findsOneWidget);
    expect(find.textContaining('单笔连订上限 2 段'), findsNothing);
  });

  testWidgets(
      'cached cap displays last successful time without claiming fresh data',
      (tester) async {
    await showEditor(
        tester,
        RuleEditorDialog(
          venues: const [Venue(id: 42, name: '球场')],
          loadBookingLimit: (_) async => BookingLimitInfo(
              venueId: 42,
              limit: 3,
              source: 'cached_live',
              venueName: '球场',
              updatedAt: DateTime.parse('2026-12-09T03:04:05Z')),
        ));
    expect(find.textContaining('来源：本地接口缓存'), findsOneWidget);
    expect(find.textContaining('最近成功获取：2026-12-09 11:04:05（北京时间）'),
        findsOneWidget);
  });

  testWidgets(
      'late venue responses and initial known courts never leak into new venue',
      (tester) async {
    tester.view.physicalSize = const Size(1000, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final firstSlots = Completer<SlotsResponse>();
    final firstLimit = Completer<BookingLimitInfo>();
    await tester.pumpWidget(MaterialApp(
        theme: buildAppTheme(),
        home: Scaffold(
          body: RuleEditorDialog(
            venues: const [Venue(id: 1, name: '旧馆'), Venue(id: 2, name: '新馆')],
            knownCourts: const ['旧场地'],
            loadSchedule: (id, _) async => id == 1
                ? await firstSlots.future
                : const SlotsResponse(slots: [], notice: '新馆暂不可查询'),
            loadBookingLimit: (id) async => id == 1
                ? await firstLimit.future
                : const BookingLimitInfo(venueId: 2, limit: 2, source: 'live'),
          ),
        )));
    await tester.pump();
    await tester.tap(find.byKey(const Key('target-venue')));
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.textContaining('新馆（').last);
    await tester.pumpAndSettle();
    firstSlots.complete(const SlotsResponse(slots: [], notice: '旧馆结果'));
    firstLimit
        .complete(const BookingLimitInfo(venueId: 1, limit: 4, source: 'live'));
    await tester.pumpAndSettle();
    expect(find.textContaining('新馆暂不可查询'), findsOneWidget);
    expect(find.textContaining('旧馆结果'), findsNothing);
    expect(find.textContaining('单笔连订上限 2 段'), findsOneWidget);
    expect(find.textContaining('单笔连订上限 4 段'), findsNothing);
    expect(find.widgetWithText(FilterChip, '旧场地'), findsNothing);
    expect(tester.takeException(), isNull);
  });
}

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/theme/app_theme.dart';
import 'package:xjtu_venue_genius/widgets/rule_editor_dialog.dart';

void main() {
  testWidgets(
      'new all goal defaults to same court and switching goal hides split controls',
      (tester) async {
    tester.view.physicalSize = const Size(900, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(MaterialApp(
      theme: buildAppTheme(),
      home: const Scaffold(
          body: RuleEditorDialog(venues: [Venue(id: 1, name: '球场')])),
    ));
    await tester.pumpAndSettle();
    expect(
        tester
            .widget<CheckboxListTile>(
                find.byKey(const Key('allow-partial-booking')))
            .value,
        isTrue);
    expect(
        tester
            .widget<CheckboxListTile>(
                find.byKey(const Key('allow-court-change')))
            .value,
        isFalse);
    await tester.ensureVisible(find.byKey(const Key('booking-goal')));
    await tester.tap(find.byKey(const Key('booking-goal')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('找一组连续时间即可').last);
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('allow-partial-booking')), findsNothing);
    expect(find.byKey(const Key('allow-court-change')), findsNothing);
    expect(find.byKey(const ValueKey('consecutive-count-1-1')), findsOneWidget);
    for (final dropdown in tester.widgetList<DropdownButton<int>>(
        find.byType(DropdownButton<int>))) {
      expect(dropdown.borderRadius, BorderRadius.circular(12));
    }
    expect(tester.takeException(), isNull);
  });

  test('progress is read only and legacy goals retain their intent', () {
    final rule = WatchRule.fromJson({
      'name': '三段都要',
      'venueId': 1,
      'venueName': '球场',
      'fulfillAllTimeSlots': true,
      'consecutiveHours': 3,
      'consecutiveFallback': 'single',
      'progress': {
        'targetDate': '2026-12-12',
        'lockedCourt': '场地1',
        'state': 'partial',
        'orders': [
          {
            'orderId': 'paid',
            'slotKeys': ['1080-1140'],
            'court': '场地1',
            'state': 'confirmed'
          },
          {
            'orderId': 'unpaid',
            'slotKeys': ['1140-1200'],
            'court': '场地1',
            'state': 'pending_payment'
          },
        ],
      },
    });
    expect(rule.effectiveBookingGoal, 'all');
    expect(rule.effectiveAllowPartialBooking, isTrue);
    expect(rule.progress?.confirmedSlotKeys, ['1080-1140']);
    expect(rule.progress?.occupiedSlotKeys, ['1080-1140', '1140-1200']);
    expect(rule.copyWith(enabled: false).progress?.lockedCourt, '场地1');
    expect(rule.toJson().containsKey('progress'), isFalse);
    expect(rule.toJson().containsKey('fulfilledTimeSlots'), isFalse);
  });

  testWidgets('all goal keeps three actual slots and never reduces demand',
      (tester) async {
    tester.view.physicalSize = const Size(1000, 1100);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    WatchRule? saved;
    await tester.pumpWidget(MaterialApp(
      theme: buildAppTheme(),
      home: Builder(
          builder: (context) => Scaffold(
                  body: TextButton(
                onPressed: () async => saved = await showDialog<WatchRule>(
                  context: context,
                  builder: (_) => RuleEditorDialog(
                    venues: const [Venue(id: 1, name: '球场', advanceNum: 2)],
                    initialRule: const WatchRule(
                      name: '三段都要',
                      venueId: 1,
                      venueName: '球场',
                      bookingGoal: 'all',
                      allowPartialBooking: true,
                      timeSlots: ['20:00-21:00', '18:00-19:00', '19:00-20:00'],
                      courtPolicy: CourtPolicy(sameCourtMode: 'require_same'),
                    ),
                    loadSlots: (_, __) async => [
                      for (var i = 18; i < 21; i++)
                        AreaSlot(
                          areaDetailId: 1,
                          areaName: '场地1',
                          stockId: i,
                          timeSlot: '$i:01-${i + 1}:00',
                          price: 20,
                          date: '',
                        ),
                    ],
                  ),
                ),
                child: const Text('打开'),
              ))),
    ));
    await tester.tap(find.text('打开'));
    await tester.pumpAndSettle();
    expect(find.text('20:00-21:00'), findsNothing);
    expect(find.text('20:01-21:00'), findsOneWidget);
    expect(find.byKey(const Key('consecutive-count')), findsNothing);
    await tester.ensureVisible(find.byKey(const Key('booking-summary')));
    expect(find.textContaining('全部 3 段'), findsWidgets);
    expect(find.text('预订成功后自动停用此规则'), findsNothing);
    await tester.tap(find.text('保存规则'));
    await tester.pumpAndSettle();
    expect(saved?.bookingGoal, 'all');
    expect(saved?.allowPartialBooking, isTrue);
    expect(saved?.timeSlots, ['18:01-19:00', '19:01-20:00', '20:01-21:00']);
    expect(saved?.courtPolicy.sameCourtMode, 'require_same');
    expect(saved?.stopOnSuccess, isTrue);
    expect(tester.takeException(), isNull);
  });
}

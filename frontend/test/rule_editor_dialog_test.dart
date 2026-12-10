import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/theme/app_theme.dart';
import 'package:xjtu_venue_genius/widgets/rule_editor_dialog.dart';

void main() {
  testWidgets(
    'venue slots determine consecutive choices and fallback is saved',
    (tester) async {
      tester.view.physicalSize = const Size(900, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      WatchRule? saved;
      await tester.pumpWidget(
        MaterialApp(
          theme: buildAppTheme(),
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(
                onPressed: () async {
                  saved = await showDialog<WatchRule>(
                    context: context,
                    builder: (_) => RuleEditorDialog(
                      venues: const [
                        Venue(id: 1, name: '半小时球场', advanceNum: 3),
                      ],
                      initialRule: const WatchRule(
                        name: '三段连订',
                        venueId: 1,
                        venueName: '半小时球场',
                        timeSlots: [
                          '18:00-18:30',
                          '18:30-19:00',
                          '19:00-19:30',
                        ],
                      ),
                      loadSlots: (_, __) async => const [
                        AreaSlot(
                          areaDetailId: 1,
                          areaName: '场地1',
                          stockId: 1,
                          timeSlot: '18:00-18:30',
                          price: 10,
                          date: '',
                        ),
                        AreaSlot(
                          areaDetailId: 1,
                          areaName: '场地1',
                          stockId: 2,
                          timeSlot: '18:30-19:00',
                          price: 10,
                          date: '',
                        ),
                        AreaSlot(
                          areaDetailId: 1,
                          areaName: '场地1',
                          stockId: 3,
                          timeSlot: '19:00-19:30',
                          price: 10,
                          date: '',
                        ),
                      ],
                    ),
                  );
                },
                child: const Text('打开'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('打开'));
      await tester.pumpAndSettle();
      expect(find.text('08:00-09:00'), findsNothing);
      await tester.ensureVisible(find.byKey(const Key('consecutive-count')));
      await tester.tap(find.byKey(const Key('consecutive-count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('连订 3 段').last);
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.byKey(const Key('consecutive-fallback')));
      await tester.tap(find.byKey(const Key('consecutive-fallback')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('连订失败后尝试单段').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('保存规则'));
      await tester.pumpAndSettle();
      expect(saved?.consecutiveHours, 3);
      expect(saved?.consecutiveFallback, 'single');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'compact editor keeps header and actions visible and scrolls fields',
    (tester) async {
      tester.view.physicalSize = const Size(620, 660);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildAppTheme(),
          home: const Scaffold(
            body: RuleEditorDialog(
              venues: [Venue(id: 1, name: '创新港一号巨构羽毛球场')],
              initialRule: WatchRule(
                name: '放号',
                venueId: 1,
                venueName: '创新港一号巨构羽毛球场',
                mode: 'sprint',
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      final scroll = find.byKey(const Key('rule-editor-scroll'));
      final viewportTop = tester.getTopLeft(scroll).dy;
      final fieldTop = tester.getTopLeft(find.byKey(const Key('rule-name'))).dy;
      expect(fieldTop - viewportTop, greaterThanOrEqualTo(8));
      final title = tester.getRect(find.text('编辑规则'));
      final save = tester.getRect(find.text('保存规则'));
      await tester.drag(scroll, const Offset(0, -1200));
      await tester.pumpAndSettle();
      expect(tester.getRect(find.text('编辑规则')), title);
      expect(tester.getRect(find.text('保存规则')), save);
      expect(save.bottom, lessThan(660));
      expect(find.text('预订成功后自动停用此规则').hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );
}

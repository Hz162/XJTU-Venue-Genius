import 'package:flutter_test/flutter_test.dart';
import 'package:xjtu_venue_genius/models/event_models.dart';
import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/services/sse_service.dart';
import 'package:xjtu_venue_genius/widgets/slot_matrix.dart';

void main() {
  test('clock estimate describes approximate seconds and preserves readiness',
      () {
    final status = EngineStatus.fromJson({
      'clockEstimate': {
        'status': 'valid',
        'offsetMs': -3000,
        'uncertaintyMs': 1100,
        'samples': 3
      },
      'nextSprint': {
        'probeStartsAt': '2026-12-11T08:39:58+08:00',
        'readiness': {'state': 'ready', 'stage': 'late', 'message': '业务会话已验证'}
      },
    });
    expect(status.clockEstimate.description, contains('慢约 3 秒'));
    expect(status.clockEstimate.description, isNot(contains('3000ms')));
    expect(status.nextSprint?.readiness?.state, 'ready');
    expect(status.nextSprint?.probeStartsAt, isNotNull);
    expect(const ClockEstimate(status: 'expired').description, contains('已过期'));
  });
  test('SliderResult serializes exact entSlidingTime field', () {
    const result = SliderResult(
      bgImageWidth: 260,
      bgImageHeight: 0,
      sliderImageWidth: 0,
      sliderImageHeight: 150,
      startSlidingTime: '2026-12-03T08:00:00.000Z',
      entSlidingTime: '2026-12-03T08:00:01.000Z',
      trackList: [
        TrackPoint(x: 0, y: 0, type: 'down', t: 900),
        TrackPoint(x: 120, y: 2, type: 'up', t: 1450),
      ],
    );
    final json = result.toJson();
    expect(json.containsKey('entSlidingTime'), isTrue);
    expect(json.containsKey('endSlidingTime'), isFalse);
    expect(json['entSlidingTime'], '2026-12-03T08:00:01.000Z');
    expect((json['trackList'] as List).length, 2);
  });

  test('WatchRule round-trips courtPolicy, sprintConfig, and timeSlots', () {
    const rule = WatchRule(
      id: 'rule-1',
      name: '思源连订',
      enabled: true,
      priority: 1,
      venueId: 101,
      venueName: '思源羽毛球馆',
      dateMode: 'relative',
      relativeDays: 2,
      timeSlots: ['18:00-19:00', '19:00-20:00'],
      consecutiveHours: 2,
      consecutiveFallback: 'single',
      courtPolicy: CourtPolicy(
        preferredCourts: ['3号场', '4号场'],
        allowAnyFallback: true,
        sameCourtMode: 'prefer_same',
      ),
      mode: 'sprint',
      sprintConfig: SprintConfig(
        releaseTime: '08:00:00',
        releaseDate: '2026-12-04',
        preWarmSeconds: 60,
        burstSeconds: 60,
        burstIntervalMs: 250,
        afterBurst: 'watch',
      ),
      stopOnSuccess: true,
    );

    final decoded = WatchRule.fromJson(rule.toJson());
    expect(decoded.id, 'rule-1');
    expect(decoded.consecutiveHours, 2);
    expect(decoded.consecutiveFallback, 'single');
    expect(decoded.copyWith(enabled: false).consecutiveFallback, 'single');
    expect(WatchRule.fromJson({'name': '旧规则'}).consecutiveFallback, 'none');
    expect(decoded.courtPolicy.preferredCourts, ['3号场', '4号场']);
    expect(decoded.sprintConfig?.releaseTime, '08:00:00');
    expect(decoded.sprintConfig?.burstIntervalMs, 250);

    const fastSprint = SprintConfig();
    expect(fastSprint.burstIntervalMs, 350);

    const multiTimeRule = WatchRule(
      name: '同场馆早晚双时段',
      venueId: 301,
      venueName: '东南网球场',
      timeSlots: ['08:00-09:00', '14:00-15:00'],
      fulfillAllTimeSlots: true,
      fulfilledTimeSlots: ['08:00-09:00'],
    );
    final decodedMulti = WatchRule.fromJson(multiTimeRule.toJson());
    expect(decodedMulti.fulfillAllTimeSlots, isTrue);
    expect(decodedMulti.fulfilledTimeSlots, isEmpty);
    expect(multiTimeRule.copyWith(enabled: false).fulfilledTimeSlots,
        ['08:00-09:00']);
  });

  test(
    'SseFrameParser parses multi-line events and skips heartbeat comments',
    () {
      final parser = SseFrameParser();
      final events = <BackendEvent>[];

      events.addAll(parser.feed(': heartbeat\n\n'));
      expect(events, isEmpty);

      events.addAll(
        parser.feed(
          'event: match_ready\n'
          'data: {"type":"match_ready","timestamp":"2026-12-03T08:00:00Z","data":{"pendingId":"p1"}}\n\n',
        ),
      );
      expect(events.length, 1);
      expect(events.first.type, 'match_ready');
      expect((events.first.data as Map<String, dynamic>)['pendingId'], 'p1');
    },
  );

  test(
    'EngineStatus.isRunning reflects running flag, not manual awaiting_captcha',
    () {
      final manualWhileStopped = EngineStatus.fromJson({
        'state': 'awaiting_captcha',
        'running': false,
        'pollCount': 0,
      });
      expect(manualWhileStopped.isRunning, isFalse);

      final runningEngine = EngineStatus.fromJson({
        'state': 'awaiting_captcha',
        'running': true,
        'pollCount': 5,
      });
      expect(runningEngine.isRunning, isTrue);
    },
  );

  test('SlotMatrix.isSlotEnded checks Beijing date and end time', () {
    final nowBJ = DateTime.utc(2026, 12, 5, 19, 5);
    const endedSlot = AreaSlot(
      areaDetailId: 1,
      areaName: '3号场',
      stockId: 10,
      timeSlot: '18:00-19:00',
      price: 20,
      date: '2026-12-05',
      surplus: 1,
    );
    const futureSlot = AreaSlot(
      areaDetailId: 2,
      areaName: '3号场',
      stockId: 11,
      timeSlot: '19:00-20:00',
      price: 20,
      date: '2026-12-05',
      surplus: 1,
    );
    expect(SlotMatrix.isSlotEnded(endedSlot, nowBJ), isTrue);
    expect(SlotMatrix.isSlotEnded(futureSlot, nowBJ), isFalse);
  });

  test(
    'AppSettings and SubmitOutcome.payment serialize autoPay, autoLogin, and PayResult',
    () {
      const def = AppSettings();
      expect(def.autoPay, isFalse);
      expect(def.autoLogin, isTrue);

      final updated = def.copyWith(
        autoPay: true,
        autoLogin: false,
        bringToFront: false,
      );
      final roundTrip = AppSettings.fromJson(updated.toJson());
      expect(roundTrip.autoPay, isTrue);
      expect(roundTrip.autoLogin, isFalse);
      expect(roundTrip.bringToFront, isFalse);

      final outcome = SubmitOutcome.fromJson({
        'result': {
          'success': true,
          'orderId': 'ORD-1',
          'price': 2.0,
          'message': '未支付',
        },
        'payment': {
          'success': true,
          'orderId': 'ORD-1',
          'platformOrderId': 'M202612070001',
          'paidAmount': 2.0,
          'message': '一卡通自动支付成功',
        },
      });
      expect(outcome.payment, isNotNull);
      expect(outcome.payment!.success, isTrue);
      expect(outcome.payment!.platformOrderId, 'M202612070001');
    },
  );
}

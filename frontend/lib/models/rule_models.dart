import 'booking_slots.dart';

class CourtPolicy {
  final List<String> preferredCourts;
  final bool allowAnyFallback;
  final String sameCourtMode;
  final String fallbackScope;

  const CourtPolicy({
    this.preferredCourts = const [],
    this.allowAnyFallback = true,
    this.sameCourtMode = 'prefer_same',
    this.fallbackScope = '',
  });

  factory CourtPolicy.fromJson(Map<String, dynamic> j) => CourtPolicy(
        preferredCourts: ((j['preferredCourts'] as List?) ?? const [])
            .map((e) => e.toString())
            .toList(),
        allowAnyFallback: (j['allowAnyFallback'] as bool?) ?? true,
        sameCourtMode: (j['sameCourtMode'] as String?) ?? 'prefer_same',
        fallbackScope: (j['fallbackScope'] as String?) ?? '',
      );

  Map<String, dynamic> toJson() => {
        'preferredCourts': preferredCourts,
        'allowAnyFallback': allowAnyFallback,
        'sameCourtMode': sameCourtMode,
        'fallbackScope': effectiveFallbackScope,
      };

  String get effectiveFallbackScope => fallbackScope.isNotEmpty
      ? fallbackScope
      : (allowAnyFallback ? 'any' : 'selected');
}

class SprintConfig {
  final String releaseTime;
  final String releaseDate;
  final int preWarmSeconds;
  final int burstSeconds;
  final int burstIntervalMs;
  final String afterBurst;
  final int probeLeadMs;

  const SprintConfig({
    this.releaseTime = '08:00:00',
    this.releaseDate = '',
    this.preWarmSeconds = 60,
    this.burstSeconds = 60,
    this.burstIntervalMs = 350,
    this.afterBurst = 'watch',
    this.probeLeadMs = 1000,
  });

  factory SprintConfig.fromJson(Map<String, dynamic> j) => SprintConfig(
        releaseTime: (j['releaseTime'] as String?) ?? '08:00:00',
        releaseDate: (j['releaseDate'] as String?) ?? '',
        preWarmSeconds: (j['preWarmSeconds'] as num?)?.toInt() ?? 60,
        burstSeconds: (j['burstSeconds'] as num?)?.toInt() ?? 60,
        burstIntervalMs: (j['burstIntervalMs'] as num?)?.toInt() ?? 350,
        afterBurst: (j['afterBurst'] as String?) ?? 'watch',
        probeLeadMs: (j['probeLeadMs'] as num?)?.toInt() ?? 1000,
      );

  Map<String, dynamic> toJson() => {
        'releaseTime': releaseTime,
        if (releaseDate.isNotEmpty) 'releaseDate': releaseDate,
        'preWarmSeconds': preWarmSeconds,
        'burstSeconds': burstSeconds,
        'burstIntervalMs': burstIntervalMs,
        'afterBurst': afterBurst,
        'probeLeadMs': probeLeadMs,
      };
}

class RuleOrder {
  final String orderId;
  final List<String> slotKeys;
  final String court;
  final String state;
  final String submittedAt;

  const RuleOrder(
      {this.orderId = '',
      this.slotKeys = const [],
      this.court = '',
      this.state = '',
      this.submittedAt = ''});

  factory RuleOrder.fromJson(Map<String, dynamic> j) => RuleOrder(
        orderId: (j['orderId'] as String?) ?? '',
        slotKeys:
            ((j['slotKeys'] as List?) ?? []).map((e) => e.toString()).toList(),
        court: (j['court'] as String?) ?? '',
        state: (j['state'] as String?) ?? '',
        submittedAt: (j['submittedAt'] as String?) ?? '',
      );
}

class RuleProgress {
  final String targetDate;
  final String lockedCourt;
  final String state;
  final List<RuleOrder> orders;

  const RuleProgress(
      {this.targetDate = '',
      this.lockedCourt = '',
      this.state = '',
      this.orders = const []});

  factory RuleProgress.fromJson(Map<String, dynamic> j) => RuleProgress(
        targetDate: (j['targetDate'] as String?) ?? '',
        lockedCourt: (j['lockedCourt'] as String?) ?? '',
        state: (j['state'] as String?) ?? '',
        orders: ((j['orders'] as List?) ?? [])
            .map((e) => RuleOrder.fromJson(Map<String, dynamic>.from(e as Map)))
            .toList(),
      );

  List<String> get confirmedSlotKeys => orders
      .where((o) => o.state == 'confirmed')
      .expand((o) => o.slotKeys)
      .map(normalizedSlotKey)
      .toSet()
      .toList();
  List<String> get occupiedSlotKeys => orders
      .where((o) => o.state != 'cancelled')
      .expand((o) => o.slotKeys)
      .map(normalizedSlotKey)
      .toSet()
      .toList();
  bool get isComplete => state == 'completed' || state == 'completed_fallback';
  bool get isFinished => isComplete || state == 'expired';
  bool get hasUnknownAttempt =>
      orders.any((o) => o.state == 'uncertain' && o.orderId.isEmpty);
  String get stateLabel => switch (state) {
        'awaiting_payment' => '已下单，待付款',
        'awaiting_confirmation' => '提交结果待确认',
        'completed' => '完整完成',
        'completed_fallback' => '按备选条件完成',
        'expired' => '已截止',
        'partial' => '部分完成，继续补齐',
        _ => '等待目标方案',
      };
}

class WatchRule {
  final String id;
  final String name;
  final bool enabled;
  final int priority;
  final int venueId;
  final String venueName;
  final String dateMode;
  final String fixedDate;
  final int relativeDays;
  final List<String> timeSlots;
  final int consecutiveHours;
  final String consecutiveFallback;
  final bool fulfillAllTimeSlots;
  final List<String> fulfilledTimeSlots;
  final CourtPolicy courtPolicy;
  final String mode;
  final SprintConfig? sprintConfig;
  final bool stopOnSuccess;
  final String bookingGoal;
  final bool allowPartialBooking;
  final int minConsecutiveSlots;
  final String fallbackAfter;
  final RuleProgress? progress;

  const WatchRule({
    this.id = '',
    required this.name,
    this.enabled = true,
    this.priority = 1,
    required this.venueId,
    required this.venueName,
    this.dateMode = 'relative',
    this.fixedDate = '',
    this.relativeDays = 2,
    this.timeSlots = const [],
    this.consecutiveHours = 1,
    this.consecutiveFallback = 'none',
    this.fulfillAllTimeSlots = false,
    this.fulfilledTimeSlots = const [],
    this.courtPolicy = const CourtPolicy(),
    this.mode = 'watch',
    this.sprintConfig,
    this.stopOnSuccess = true,
    this.bookingGoal = '',
    this.allowPartialBooking = false,
    this.minConsecutiveSlots = 0,
    this.fallbackAfter = '',
    this.progress,
  });

  factory WatchRule.fromJson(Map<String, dynamic> j) => WatchRule(
        id: (j['id'] as String?) ?? '',
        name: (j['name'] as String?) ?? '',
        enabled: (j['enabled'] as bool?) ?? true,
        priority: (j['priority'] as num?)?.toInt() ?? 1,
        venueId: (j['venueId'] as num?)?.toInt() ?? 0,
        venueName: (j['venueName'] as String?) ?? '',
        dateMode: (j['dateMode'] as String?) ?? 'relative',
        fixedDate: (j['fixedDate'] as String?) ?? '',
        relativeDays: (j['relativeDays'] as num?)?.toInt() ?? 2,
        timeSlots: ((j['timeSlots'] as List?) ?? const [])
            .map((e) => e.toString())
            .toList(),
        consecutiveHours: (j['consecutiveHours'] as num?)?.toInt() ?? 1,
        consecutiveFallback: (j['consecutiveFallback'] as String?) ?? 'none',
        fulfillAllTimeSlots: (j['fulfillAllTimeSlots'] as bool?) ?? false,
        fulfilledTimeSlots: ((j['fulfilledTimeSlots'] as List?) ?? const [])
            .map((e) => e.toString())
            .toList(),
        courtPolicy: CourtPolicy.fromJson(
          Map<String, dynamic>.from((j['courtPolicy'] as Map?) ?? const {}),
        ),
        mode: (j['mode'] as String?) ?? 'watch',
        sprintConfig: j['sprintConfig'] != null
            ? SprintConfig.fromJson(
                Map<String, dynamic>.from(j['sprintConfig'] as Map),
              )
            : null,
        stopOnSuccess: (j['stopOnSuccess'] as bool?) ?? true,
        bookingGoal: (j['bookingGoal'] as String?) ?? '',
        allowPartialBooking: (j['allowPartialBooking'] as bool?) ?? false,
        minConsecutiveSlots: (j['minConsecutiveSlots'] as num?)?.toInt() ?? 0,
        fallbackAfter: (j['fallbackAfter'] as String?) ?? '',
        progress: j['progress'] is Map
            ? RuleProgress.fromJson(
                Map<String, dynamic>.from(j['progress'] as Map))
            : null,
      );

  String get effectiveBookingGoal => bookingGoal.isNotEmpty
      ? bookingGoal
      : (fulfillAllTimeSlots ? 'all' : 'any');
  bool get effectiveAllowPartialBooking => bookingGoal.isNotEmpty
      ? allowPartialBooking
      : consecutiveFallback == 'single' || consecutiveHours <= 1;
  int get effectiveMinConsecutiveSlots => minConsecutiveSlots > 0
      ? minConsecutiveSlots
      : (consecutiveFallback == 'single' ? 1 : consecutiveHours);

  Map<String, dynamic> toJson() => {
        if (id.isNotEmpty) 'id': id,
        'name': name,
        'enabled': enabled,
        'priority': priority,
        'venueId': venueId,
        'venueName': venueName,
        'dateMode': dateMode,
        if (fixedDate.isNotEmpty) 'fixedDate': fixedDate,
        'relativeDays': relativeDays,
        'timeSlots': timeSlots,
        'consecutiveHours': consecutiveHours,
        'consecutiveFallback': consecutiveFallback,
        'fulfillAllTimeSlots': fulfillAllTimeSlots,
        if (bookingGoal.isNotEmpty) 'bookingGoal': bookingGoal,
        'allowPartialBooking': allowPartialBooking,
        'minConsecutiveSlots': minConsecutiveSlots,
        'fallbackAfter': fallbackAfter,
        'courtPolicy': courtPolicy.toJson(),
        'mode': mode,
        if (sprintConfig != null) 'sprintConfig': sprintConfig!.toJson(),
        'stopOnSuccess': stopOnSuccess,
      };

  WatchRule copyWith({bool? enabled}) => WatchRule(
        id: id,
        name: name,
        enabled: enabled ?? this.enabled,
        priority: priority,
        venueId: venueId,
        venueName: venueName,
        dateMode: dateMode,
        fixedDate: fixedDate,
        relativeDays: relativeDays,
        timeSlots: timeSlots,
        consecutiveHours: consecutiveHours,
        consecutiveFallback: consecutiveFallback,
        fulfillAllTimeSlots: fulfillAllTimeSlots,
        fulfilledTimeSlots: fulfilledTimeSlots,
        courtPolicy: courtPolicy,
        mode: mode,
        sprintConfig: sprintConfig,
        stopOnSuccess: stopOnSuccess,
        bookingGoal: bookingGoal,
        allowPartialBooking: allowPartialBooking,
        minConsecutiveSlots: minConsecutiveSlots,
        fallbackAfter: fallbackAfter,
        progress: progress,
      );
}

class AppSettings {
  final int watchIntervalMs;
  final bool soundEnabled;
  final bool bringToFront;
  final bool clockSyncEnabled;
  final bool autoSolveCaptcha;
  final bool autoPay;
  final bool autoLogin;

  const AppSettings({
    this.watchIntervalMs = 3000,
    this.soundEnabled = true,
    this.bringToFront = true,
    this.clockSyncEnabled = true,
    this.autoSolveCaptcha = false,
    this.autoPay = false,
    this.autoLogin = true,
  });

  factory AppSettings.fromJson(Map<String, dynamic> j) => AppSettings(
        watchIntervalMs: (j['watchIntervalMs'] as num?)?.toInt() ?? 3000,
        soundEnabled: (j['soundEnabled'] as bool?) ?? true,
        bringToFront: (j['bringToFront'] as bool?) ?? true,
        clockSyncEnabled: (j['clockSyncEnabled'] as bool?) ?? true,
        autoSolveCaptcha: (j['autoSolveCaptcha'] as bool?) ?? false,
        autoPay: (j['autoPay'] as bool?) ?? false,
        autoLogin: (j['autoLogin'] as bool?) ?? true,
      );

  Map<String, dynamic> toJson() => {
        'watchIntervalMs': watchIntervalMs,
        'soundEnabled': soundEnabled,
        'bringToFront': bringToFront,
        'clockSyncEnabled': clockSyncEnabled,
        'autoSolveCaptcha': autoSolveCaptcha,
        'autoPay': autoPay,
        'autoLogin': autoLogin,
      };

  AppSettings copyWith({
    int? watchIntervalMs,
    bool? soundEnabled,
    bool? bringToFront,
    bool? clockSyncEnabled,
    bool? autoSolveCaptcha,
    bool? autoPay,
    bool? autoLogin,
  }) =>
      AppSettings(
        watchIntervalMs: watchIntervalMs ?? this.watchIntervalMs,
        soundEnabled: soundEnabled ?? this.soundEnabled,
        bringToFront: bringToFront ?? this.bringToFront,
        clockSyncEnabled: clockSyncEnabled ?? this.clockSyncEnabled,
        autoSolveCaptcha: autoSolveCaptcha ?? this.autoSolveCaptcha,
        autoPay: autoPay ?? this.autoPay,
        autoLogin: autoLogin ?? this.autoLogin,
      );
}

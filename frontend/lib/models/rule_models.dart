class CourtPolicy {
  final List<String> preferredCourts;
  final bool allowAnyFallback;
  final String sameCourtMode;

  const CourtPolicy({
    this.preferredCourts = const [],
    this.allowAnyFallback = true,
    this.sameCourtMode = 'prefer_same',
  });

  factory CourtPolicy.fromJson(Map<String, dynamic> j) => CourtPolicy(
        preferredCourts: ((j['preferredCourts'] as List?) ?? const [])
            .map((e) => e.toString())
            .toList(),
        allowAnyFallback: (j['allowAnyFallback'] as bool?) ?? true,
        sameCourtMode: (j['sameCourtMode'] as String?) ?? 'prefer_same',
      );

  Map<String, dynamic> toJson() => {
        'preferredCourts': preferredCourts,
        'allowAnyFallback': allowAnyFallback,
        'sameCourtMode': sameCourtMode,
      };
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
    this.burstIntervalMs = 100,
    this.afterBurst = 'watch',
    this.probeLeadMs = 1000,
  });

  factory SprintConfig.fromJson(Map<String, dynamic> j) => SprintConfig(
        releaseTime: (j['releaseTime'] as String?) ?? '08:00:00',
        releaseDate: (j['releaseDate'] as String?) ?? '',
        preWarmSeconds: (j['preWarmSeconds'] as num?)?.toInt() ?? 60,
        burstSeconds: (j['burstSeconds'] as num?)?.toInt() ?? 60,
        burstIntervalMs: (j['burstIntervalMs'] as num?)?.toInt() ?? 100,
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
      );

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
        if (fulfilledTimeSlots.isNotEmpty)
          'fulfilledTimeSlots': fulfilledTimeSlots,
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

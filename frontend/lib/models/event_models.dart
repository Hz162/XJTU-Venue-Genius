import 'venue_models.dart';

class BackendEvent {
  final String type;
  final String timestamp;
  final dynamic data;

  const BackendEvent({
    required this.type,
    required this.timestamp,
    this.data,
  });

  factory BackendEvent.fromJson(Map<String, dynamic> j) => BackendEvent(
        type: (j['type'] as String?) ?? '',
        timestamp: (j['timestamp'] as String?) ?? '',
        data: j['data'],
      );
}

class LogEntry {
  final String timestamp;
  final String level;
  final String message;

  const LogEntry({
    required this.timestamp,
    required this.level,
    required this.message,
  });

  factory LogEntry.fromJson(Map<String, dynamic> j) => LogEntry(
        timestamp: (j['timestamp'] as String?) ?? '',
        level: (j['level'] as String?) ?? 'info',
        message: (j['message'] as String?) ?? '',
      );
}

class SprintCountdown {
  final String ruleId;
  final String ruleName;
  final String venueName;
  final DateTime? releaseAt;
  final DateTime? probeStartsAt;
  final DateTime? estimatedReleaseAt;
  final SessionReadiness? readiness;
  final String targetDate;
  final int remainingMs;
  final String phase;

  const SprintCountdown({
    required this.ruleId,
    required this.ruleName,
    required this.venueName,
    this.releaseAt,
    this.probeStartsAt,
    this.estimatedReleaseAt,
    this.readiness,
    required this.targetDate,
    required this.remainingMs,
    required this.phase,
  });

  factory SprintCountdown.fromJson(Map<String, dynamic> j) => SprintCountdown(
        ruleId: (j['ruleId'] as String?) ?? '',
        ruleName: (j['ruleName'] as String?) ?? '',
        venueName: (j['venueName'] as String?) ?? '',
        releaseAt: j['releaseAt'] != null
            ? DateTime.tryParse(j['releaseAt'].toString())
            : null,
        probeStartsAt: DateTime.tryParse(j['probeStartsAt']?.toString() ?? ''),
        estimatedReleaseAt:
            DateTime.tryParse(j['estimatedReleaseAt']?.toString() ?? ''),
        readiness: j['readiness'] is Map
            ? SessionReadiness.fromJson(
                Map<String, dynamic>.from(j['readiness'] as Map))
            : null,
        targetDate: (j['targetDate'] as String?) ?? '',
        remainingMs: (j['remainingMs'] as num?)?.toInt() ?? 0,
        phase: (j['phase'] as String?) ?? 'waiting',
      );
}

class EngineStatus {
  final String state;
  final bool running;
  final int pollCount;
  final int activeRuleCount;
  final SprintCountdown? nextSprint;
  final PendingBooking? pending;
  final int clockOffsetMs;
  final ClockEstimate clockEstimate;
  final bool hasMemoryPassword;
  final List<LogEntry> recentLogs;

  const EngineStatus({
    this.state = 'idle',
    this.running = false,
    this.pollCount = 0,
    this.activeRuleCount = 0,
    this.nextSprint,
    this.pending,
    this.clockOffsetMs = 0,
    this.clockEstimate = const ClockEstimate(),
    this.hasMemoryPassword = false,
    this.recentLogs = const [],
  });

  bool get isRunning => running;

  factory EngineStatus.fromJson(Map<String, dynamic> j) {
    final st = (j['state'] as String?) ?? 'idle';
    return EngineStatus(
      state: st,
      running: (j['running'] as bool?) ?? (st == 'running'),
      pollCount: (j['pollCount'] as num?)?.toInt() ?? 0,
      activeRuleCount: (j['activeRuleCount'] as num?)?.toInt() ?? 0,
      nextSprint: j['nextSprint'] != null
          ? SprintCountdown.fromJson(
              Map<String, dynamic>.from(j['nextSprint'] as Map))
          : null,
      pending: j['pending'] != null
          ? PendingBooking.fromJson(
              Map<String, dynamic>.from(j['pending'] as Map))
          : null,
      clockOffsetMs: (j['clockOffsetMs'] as num?)?.toInt() ?? 0,
      clockEstimate: ClockEstimate.fromJson(
          Map<String, dynamic>.from((j['clockEstimate'] as Map?) ?? const {})),
      hasMemoryPassword: (j['hasMemoryPassword'] as bool?) ?? false,
      recentLogs: ((j['recentLogs'] as List?) ?? const [])
          .map((e) => LogEntry.fromJson(Map<String, dynamic>.from(e as Map)))
          .toList(),
    );
  }
}

class ClockEstimate {
  final String status;
  final int offsetMs;
  final int uncertaintyMs;
  final int samples;
  const ClockEstimate(
      {this.status = 'unavailable',
      this.offsetMs = 0,
      this.uncertaintyMs = 1000,
      this.samples = 0});
  factory ClockEstimate.fromJson(Map<String, dynamic> j) => ClockEstimate(
        status: j['status'] as String? ?? 'unavailable',
        offsetMs: (j['offsetMs'] as num?)?.toInt() ?? 0,
        uncertaintyMs: (j['uncertaintyMs'] as num?)?.toInt() ?? 1000,
        samples: (j['samples'] as num?)?.toInt() ?? 0,
      );
  String get description {
    if (status == 'disabled') return 'HTTP 时间参考已关闭，按本机时间探测';
    if (status == 'expired') return 'HTTP 时间估计已过期，按本机时间探测';
    if (status == 'unreliable') return 'HTTP 时间差异较大，按本机时间探测，请检查系统时间';
    if (status != 'valid') return 'HTTP 时间估计不可用，按本机时间探测';
    final seconds = (offsetMs.abs() / 1000).round();
    return 'HTTP 时间估计：网站响应${seconds == 0 ? '与本机接近' : '比本机${offsetMs < 0 ? '慢' : '快'}约 $seconds 秒'}（精度有限，非放号时钟保证）';
  }
}

class SessionReadiness {
  final String state;
  final String stage;
  final String message;
  final DateTime? checkedAt;
  const SessionReadiness(
      {required this.state,
      required this.stage,
      required this.message,
      this.checkedAt});
  factory SessionReadiness.fromJson(Map<String, dynamic> j) => SessionReadiness(
        state: j['state'] as String? ?? 'unavailable',
        stage: j['stage'] as String? ?? '',
        message: j['message'] as String? ?? '',
        checkedAt: DateTime.tryParse(j['checkedAt']?.toString() ?? ''),
      );
}

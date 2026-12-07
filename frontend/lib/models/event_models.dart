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
  final String targetDate;
  final int remainingMs;
  final String phase;

  const SprintCountdown({
    required this.ruleId,
    required this.ruleName,
    required this.venueName,
    this.releaseAt,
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
      hasMemoryPassword: (j['hasMemoryPassword'] as bool?) ?? false,
      recentLogs: ((j['recentLogs'] as List?) ?? const [])
          .map((e) => LogEntry.fromJson(Map<String, dynamic>.from(e as Map)))
          .toList(),
    );
  }
}

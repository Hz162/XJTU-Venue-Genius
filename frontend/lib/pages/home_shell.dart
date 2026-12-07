import 'dart:async';
import 'package:flutter/material.dart';

import '../models/event_models.dart';
import '../models/rule_models.dart';
import '../models/venue_models.dart';
import '../services/api_service.dart';
import '../services/native_service.dart';
import '../services/sse_service.dart';
import '../theme/app_theme.dart';
import '../widgets/pay_password_dialog.dart';
import '../widgets/slider_captcha_dialog.dart';
import '../widgets/window_bar.dart';
import 'mfa_page.dart';
import 'monitor_page.dart';
import 'orders_page.dart';
import 'venues_page.dart';

class HomeShell extends StatefulWidget {
  final ApiService api;
  final SseService sse;
  final NativeService native;
  final VoidCallback onLogout;

  const HomeShell({
    super.key,
    required this.api,
    required this.sse,
    required this.native,
    required this.onLogout,
  });

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  int _tabIndex = 0;
  bool _sidebarExpanded = true;
  EngineStatus _engineStatus = const EngineStatus();
  AppSettings _settings = const AppSettings();
  String _account = '';
  bool _sliderDialogOpen = false;
  bool _mfaPageOpen = false;
  bool _payPinDialogOpen = false;
  int _rulesRefreshSignal = 0;
  int _ordersRefreshSignal = 0;
  WatchRule? _draftRule;
  DateTime? _lastAlertAt;
  StreamSubscription<BackendEvent>? _sseSub;

  @override
  void initState() {
    super.initState();
    _loadInitial();
    widget.sse.start();
    _sseSub = widget.sse.events.listen(_handleEvent);
  }

  Future<void> _loadInitial() async {
    try {
      final results = await Future.wait([
        widget.api.authStatus(),
        widget.api.engineStatus(),
        widget.api.getSettings(),
      ]);
      if (!mounted) return;
      final auth = results[0] as AuthStatus;
      setState(() {
        _account = auth.account;
        _engineStatus = results[1] as EngineStatus;
        _settings = results[2] as AppSettings;
      });
    } catch (_) {}
  }

  @override
  void dispose() {
    _sseSub?.cancel();
    widget.sse.dispose();
    super.dispose();
  }

  Future<void> _handleEvent(BackendEvent ev) async {
    if (!mounted) return;
    switch (ev.type) {
      case 'engine_status':
        if (ev.data is Map) {
          final next = EngineStatus.fromJson(
              Map<String, dynamic>.from(ev.data as Map));
          final activeChanged =
              next.activeRuleCount != _engineStatus.activeRuleCount;
          setState(() {
            _engineStatus = next;
            if (activeChanged) _rulesRefreshSignal++;
          });
        }
        break;
      case 'booking_result':
        setState(() {
          _rulesRefreshSignal++;
          _ordersRefreshSignal++;
        });
        if (ev.data is Map && (ev.data as Map)['success'] == true) {
          _triggerUserAlert();
        }
        break;
      case 'payment_result':
        setState(() {
          _ordersRefreshSignal++;
          _rulesRefreshSignal++;
        });
        if (ev.data is Map) {
          final pay =
              PayResult.fromJson(Map<String, dynamic>.from(ev.data as Map));
          if (pay.passwordNeeded) {
            _triggerUserAlert(force: true);
            if (!_sliderDialogOpen &&
                !_payPinDialogOpen &&
                pay.orderId.isNotEmpty) {
              _payPinDialogOpen = true;
              try {
                final retry = await promptAndPayOrder(
                  context,
                  api: widget.api,
                  orderId: pay.orderId,
                  promptMessage: pay.message,
                );
                if (mounted && retry != null) {
                  setState(() {
                    _ordersRefreshSignal++;
                    _rulesRefreshSignal++;
                  });
                }
              } finally {
                _payPinDialogOpen = false;
              }
            }
          } else if (pay.success) {
            _triggerUserAlert();
          }
        }
        break;
      case 'log':
        if (ev.data is Map) {
          final entry =
              LogEntry.fromJson(Map<String, dynamic>.from(ev.data as Map));
          final updated = [..._engineStatus.recentLogs, entry];
          if (updated.length > 120) {
            updated.removeRange(0, updated.length - 120);
          }
          setState(() {
            _engineStatus = EngineStatus(
              state: _engineStatus.state,
              running: _engineStatus.running,
              pollCount: _engineStatus.pollCount,
              activeRuleCount: _engineStatus.activeRuleCount,
              nextSprint: _engineStatus.nextSprint,
              pending: _engineStatus.pending,
              clockOffsetMs: _engineStatus.clockOffsetMs,
              hasMemoryPassword: _engineStatus.hasMemoryPassword,
              recentLogs: updated,
            );
          });
        }
        break;
      case 'match_ready':
        if (ev.data is Map && !_sliderDialogOpen) {
          final pb = PendingBooking.fromJson(
              Map<String, dynamic>.from(ev.data as Map));
          _triggerUserAlert();
          _sliderDialogOpen = true;
          try {
            final res = await showDialog<BookingResult>(
              context: context,
              barrierDismissible: false,
              builder: (_) => SliderCaptchaDialog(
                api: widget.api,
                initialPending: pb,
              ),
            );
            if (res != null && res.success && mounted) {
              var pay = res.payment;
              if (pay != null && !pay.success && pay.passwordNeeded) {
                final retry = await promptAndPayOrder(
                  context,
                  api: widget.api,
                  orderId: res.orderId,
                  promptMessage: pay.message,
                );
                if (!mounted) return;
                if (retry != null) pay = retry;
              }
              setState(() {
                _rulesRefreshSignal++;
                _ordersRefreshSignal++;
              });
              final toast = pay == null
                  ? '抢场成功！订单号 ${res.orderId}'
                  : (pay.success
                      ? '抢场并自动付款成功！订单号 ${res.orderId}'
                      : '抢场成功（订单号 ${res.orderId}），${pay.message}');
              ScaffoldMessenger.of(context).showSnackBar(
                SnackBar(content: Text(toast)),
              );
            }
          } finally {
            _sliderDialogOpen = false;
          }
        }
        break;
      case 'auth_mfa_required':
        if (_mfaPageOpen) break;
        _triggerUserAlert(force: true);
        final data = ev.data is Map
            ? Map<String, dynamic>.from(ev.data as Map)
            : const <String, dynamic>{};
        _mfaPageOpen = true;
        try {
          await Navigator.of(context).push(
            MaterialPageRoute<bool>(
              builder: (_) => MfaPage(
                api: widget.api,
                native: widget.native,
                isSafetyVerify: (data['isSafetyVerify'] as bool?) ?? false,
                reason: (data['reason'] as String?) ?? '会话续期需要二次验证',
                onVerified: () {},
              ),
            ),
          );
        } finally {
          _mfaPageOpen = false;
        }
        break;
      case 'auth_expired':
        _triggerUserAlert(force: true);
        final msg = ev.data is Map && ev.data['message'] != null
            ? ev.data['message'].toString()
            : '登录态已失效，请重新登录';
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(msg),
            action: SnackBarAction(
              label: '去登录',
              onPressed: _doLogout,
            ),
          ),
        );
        break;
    }
  }

  void _triggerUserAlert({bool force = false}) {
    final now = DateTime.now();
    if (!force &&
        _lastAlertAt != null &&
        now.difference(_lastAlertAt!).inMilliseconds < 900) {
      return;
    }
    _lastAlertAt = now;
    if (_settings.soundEnabled) {
      widget.native.playAlertSound();
    }
    if (_settings.bringToFront) {
      widget.native.windowBringToFront();
    }
  }

  Future<void> _doLogout() async {
    try {
      await widget.api.logout();
    } catch (_) {}
    widget.onLogout();
  }

  static DateTime _beijingToday() {
    final bj = DateTime.now().toUtc().add(const Duration(hours: 8));
    return DateTime.utc(bj.year, bj.month, bj.day);
  }

  static DateTime? _parseIsoDate(String s) {
    final parts = s.trim().split('-');
    if (parts.length != 3) return null;
    final y = int.tryParse(parts[0]);
    final m = int.tryParse(parts[1]);
    final d = int.tryParse(parts[2]);
    if (y == null || m == null || d == null) return null;
    return DateTime.utc(y, m, d);
  }

  static String _formatIsoDate(DateTime d) {
    final m = d.month.toString().padLeft(2, '0');
    final day = d.day.toString().padLeft(2, '0');
    return '${d.year}-$m-$day';
  }

  static bool _isTwoConsecutiveHoursSameCourt(List<AreaSlot> selected) {
    if (selected.length != 2) return false;
    final c0 = selected[0].areaName.trim();
    final c1 = selected[1].areaName.trim();
    if (c0.isEmpty || c0 != c1) return false;
    final hours = <List<int>>[];
    for (final s in selected) {
      final parts = s.timeSlot.split('-');
      if (parts.length != 2) return false;
      final sh = int.tryParse(parts[0].trim().split(':').first);
      final eh = int.tryParse(parts[1].trim().split(':').first);
      if (sh == null || eh == null) return false;
      hours.add([sh, eh]);
    }
    hours.sort((a, b) => a[0].compareTo(b[0]));
    return hours[1][0] == hours[0][1];
  }

  void _quickCreateRule(Venue v, String date, List<AreaSlot> selected) {
    final times = selected.map((s) => s.timeSlot).toSet().toList()..sort();
    final courts = selected
        .map((s) => s.areaName)
        .where((c) => c.isNotEmpty && c != '预订')
        .toSet()
        .toList();
    final today = _beijingToday();
    final target = _parseIsoDate(date);
    final advDay = (v.advanceDay <= 0 ? 4 : v.advanceDay).clamp(1, 14);
    final offsetDays = target != null ? target.difference(today).inDays : 0;
    final isUnreleased = offsetDays > advDay;
    final isConsec2h =
        (v.advanceNum >= 2 || v.advanceNum <= 0) && _isTwoConsecutiveHoursSameCourt(selected);

    String releaseDateStr = '';
    if (isUnreleased && target != null) {
      var rel = target.subtract(Duration(days: advDay));
      if (rel.isBefore(today)) rel = today;
      releaseDateStr = _formatIsoDate(rel);
    }

    setState(() {
      _draftRule = WatchRule(
        name: isUnreleased
            ? '${v.name} ${date.length >= 10 ? date.substring(5) : date} 放号冲刺'
            : '${v.name} 监控',
        enabled: true,
        priority: 1,
        venueId: v.id,
        venueName: v.name,
        dateMode: 'fixed',
        fixedDate: date,
        relativeDays: advDay,
        timeSlots:
            times.isEmpty ? const ['18:00-19:00', '19:00-20:00'] : times,
        consecutiveHours: isConsec2h ? 2 : 1,
        fulfillAllTimeSlots: !isConsec2h,
        courtPolicy: CourtPolicy(
          preferredCourts: courts,
          allowAnyFallback: true,
          sameCourtMode: isConsec2h ? 'require_same' : 'prefer_same',
        ),
        mode: isUnreleased ? 'sprint' : 'watch',
        sprintConfig: isUnreleased
            ? SprintConfig(
                releaseTime: '08:40:00',
                releaseDate: releaseDateStr,
                preWarmSeconds: 60,
                burstSeconds: 60,
                burstIntervalMs: 100,
                afterBurst: 'watch',
              )
            : null,
        stopOnSuccess: true,
      );
      _tabIndex = 1;
    });
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Column(
        children: [
          WindowBar(
            native: widget.native,
            leading: Row(
              children: [
                IconButton(
                  icon: const Icon(Icons.menu_rounded, size: 18),
                  onPressed: () =>
                      setState(() => _sidebarExpanded = !_sidebarExpanded),
                ),
                const Icon(Icons.sports_tennis_rounded,
                    size: 18, color: primaryColor),
                const SizedBox(width: 8),
                const Text(
                  'XJTU Venue Genius',
                  style: TextStyle(fontWeight: FontWeight.w700, fontSize: 14),
                ),
              ],
            ),
            trailing: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Container(
                  margin: const EdgeInsets.only(right: 10),
                  padding:
                      const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                  decoration: BoxDecoration(
                    color: _engineStatus.isRunning
                        ? successColor.withValues(alpha: 0.12)
                        : bgColor,
                    borderRadius: BorderRadius.circular(12),
                  ),
                  child: Text(
                    _engineStatus.isRunning
                        ? '监控运行中 · ${_engineStatus.pollCount}次'
                        : '监控待机',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w600,
                      color:
                          _engineStatus.isRunning ? successColor : textMuted,
                    ),
                  ),
                ),
                if (_account.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: Text(_account,
                        style: const TextStyle(fontSize: 12, color: textMuted)),
                  ),
                IconButton(
                  tooltip: '退出登录',
                  icon: const Icon(Icons.logout_rounded,
                      size: 17, color: textMuted),
                  onPressed: _doLogout,
                ),
              ],
            ),
          ),
          Expanded(
            child: Row(
              children: [
                NavigationRail(
                  extended: _sidebarExpanded,
                  minExtendedWidth: 168,
                  backgroundColor: surfaceColor,
                  selectedIndex: _tabIndex,
                  onDestinationSelected: (i) => setState(() {
                    _tabIndex = i;
                    if (i == 1) _rulesRefreshSignal++;
                    if (i == 2) _ordersRefreshSignal++;
                  }),
                  destinations: const [
                    NavigationRailDestination(
                      icon: Icon(Icons.grid_view_outlined),
                      selectedIcon: Icon(Icons.grid_view_rounded),
                      label: Text('场馆预约'),
                    ),
                    NavigationRailDestination(
                      icon: Icon(Icons.radar_outlined),
                      selectedIcon: Icon(Icons.radar_rounded),
                      label: Text('监控与冲刺'),
                    ),
                    NavigationRailDestination(
                      icon: Icon(Icons.receipt_long_outlined),
                      selectedIcon: Icon(Icons.receipt_long_rounded),
                      label: Text('我的订单'),
                    ),
                  ],
                ),
                const VerticalDivider(width: 1),
                Expanded(
                  child: IndexedStack(
                    index: _tabIndex,
                    children: [
                      VenuesPage(
                        api: widget.api,
                        onQuickCreateRule: _quickCreateRule,
                        onSliderDialogStateChanged: (open) =>
                            _sliderDialogOpen = open,
                        onBookingCreated: () => setState(() {
                          _ordersRefreshSignal++;
                          _rulesRefreshSignal++;
                          _tabIndex = 2;
                        }),
                      ),
                      MonitorPage(
                        api: widget.api,
                        engineStatus: _engineStatus,
                        settings: _settings,
                        onSettingsChanged: (s) =>
                            setState(() => _settings = s),
                        refreshSignal: _rulesRefreshSignal,
                        onStatusChanged: (st) =>
                            setState(() => _engineStatus = st),
                        pendingDraftRule: _draftRule,
                        onDraftConsumed: () =>
                            setState(() => _draftRule = null),
                      ),
                      OrdersPage(
                        api: widget.api,
                        native: widget.native,
                        refreshSignal: _ordersRefreshSignal,
                        onVaultChanged: () =>
                            setState(() => _rulesRefreshSignal++),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

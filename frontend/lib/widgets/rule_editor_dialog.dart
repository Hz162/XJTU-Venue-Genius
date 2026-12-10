import 'package:flutter/material.dart';

import '../models/rule_models.dart';
import '../models/venue_models.dart';
import '../models/booking_slots.dart';
import '../theme/app_theme.dart';

const List<String> defaultTimeSlotPresets = [
  '08:00-09:00',
  '09:00-10:00',
  '10:00-11:00',
  '11:00-12:00',
  '14:00-15:00',
  '15:00-16:00',
  '16:00-17:00',
  '17:00-18:00',
  '18:00-19:00',
  '19:00-20:00',
  '20:00-21:00',
  '21:00-22:00',
];

const List<(String, String)> commonReleaseTimePresets = [
  ('08:40:00', '08:40（体育中心）'),
  ('08:00:00', '08:00'),
  ('00:00:00', '00:00（零点日切）'),
  ('12:00:00', '12:00'),
];

class RuleEditorDialog extends StatefulWidget {
  final List<Venue> venues;
  final WatchRule? initialRule;
  final List<String> knownCourts;
  final Future<List<AreaSlot>> Function(int venueId, String date)? loadSlots;

  const RuleEditorDialog({
    super.key,
    required this.venues,
    this.initialRule,
    this.knownCourts = const [],
    this.loadSlots,
  });

  @override
  State<RuleEditorDialog> createState() => _RuleEditorDialogState();
}

class _RuleEditorDialogState extends State<RuleEditorDialog> {
  late final TextEditingController _nameCtrl;
  late final TextEditingController _fixedDateCtrl;
  late final TextEditingController _courtsCtrl;
  late final TextEditingController _releaseTimeCtrl;
  late final TextEditingController _releaseDateCtrl;

  late int _venueId;
  late String _venueName;
  late int _priority;
  late String _dateMode;
  late int _relativeDays;
  late int _consecutiveHours;
  late String _consecutiveFallback;
  final _scrollController = ScrollController();
  List<String> _actualTimeSlots = [];
  List<String> _actualCourts = [];
  bool _loadingSlots = false;
  String? _slotNotice;
  int _loadSequence = 0;
  late bool _fulfillAllTimeSlots;
  late String _sameCourtMode;
  late bool _allowAnyFallback;
  late String _mode;
  late int _burstIntervalMs;
  late String _afterBurst;
  late int _probeLeadMs;
  late bool _stopOnSuccess;
  late List<String> _selectedTimeSlots;

  @override
  void initState() {
    super.initState();
    final r = widget.initialRule;
    final firstVenue = widget.venues.isNotEmpty
        ? widget.venues.first
        : const Venue(id: 1, name: '场馆');

    final initAdv =
        (firstVenue.advanceDay > 0 ? firstVenue.advanceDay : 3).clamp(1, 7);
    _venueId = r?.venueId ?? firstVenue.id;
    _venueName = r?.venueName ?? firstVenue.name;
    _nameCtrl = TextEditingController(text: r?.name ?? '$_venueName 预约规则');
    _priority = r?.priority ?? 1;
    _dateMode = r?.dateMode ?? 'relative';
    _fixedDateCtrl = TextEditingController(
      text: r?.fixedDate.isNotEmpty == true
          ? r!.fixedDate
          : _beijingDateString(initAdv),
    );
    _relativeDays = r?.relativeDays ?? initAdv;
    _consecutiveHours = r?.consecutiveHours ?? 1;
    _consecutiveFallback = r?.consecutiveFallback ?? 'none';
    _fulfillAllTimeSlots = r?.fulfillAllTimeSlots ?? true;
    _sameCourtMode = r?.courtPolicy.sameCourtMode ?? 'prefer_same';
    _allowAnyFallback = r?.courtPolicy.allowAnyFallback ?? true;
    _courtsCtrl = TextEditingController(
      text: (r?.courtPolicy.preferredCourts ?? const []).join(', '),
    );
    _mode = r?.mode ?? 'watch';
    _releaseTimeCtrl = TextEditingController(
      text: r?.sprintConfig?.releaseTime ?? '08:00:00',
    );
    _releaseDateCtrl = TextEditingController(
      text: r?.sprintConfig?.releaseDate ?? '',
    );
    final initBurst = r?.sprintConfig?.burstIntervalMs ?? 100;
    _burstIntervalMs =
        const [100, 200, 250, 350, 500].contains(initBurst) ? initBurst : 100;
    _afterBurst = r?.sprintConfig?.afterBurst ?? 'watch';
    _probeLeadMs = (r?.sprintConfig?.probeLeadMs ?? 1000).clamp(500, 5000);
    _stopOnSuccess = r?.stopOnSuccess ?? true;
    _selectedTimeSlots = List<String>.from(
      r?.timeSlots.isNotEmpty == true
          ? r!.timeSlots
          : const ['18:00-19:00', '19:00-20:00'],
    );
    _reloadSchedule();
  }

  Venue? get _selectedVenue {
    for (final venue in widget.venues) {
      if (venue.id == _venueId) return venue;
    }
    return null;
  }

  List<String> get _timeOptions => {
        ...(_actualTimeSlots.isEmpty
            ? defaultTimeSlotPresets
            : _actualTimeSlots),
        ..._selectedTimeSlots,
      }.toList();

  int get _maxConsecutive {
    final run = longestConsecutiveRun(
      _actualTimeSlots.isEmpty ? _timeOptions : _actualTimeSlots,
    );
    final limit = _selectedVenue?.advanceNum ?? 0;
    final max = limit > 0 && run > limit ? limit : run;
    return max < 1 ? 1 : max;
  }

  String? get _bookingError {
    if (_consecutiveHours > _maxConsecutive) {
      return '当前场馆最多支持连订 $_maxConsecutive 段，请调整连订段数。';
    }
    if (_actualTimeSlots.isNotEmpty &&
        _selectedTimeSlots.any((s) => !_actualTimeSlots.contains(s))) {
      return '部分已选时段不在当前场馆时段表中，请重新选择。';
    }
    if (_consecutiveHours > 1 &&
        longestConsecutiveRun(_selectedTimeSlots) < _consecutiveHours) {
      return '请至少选择 $_consecutiveHours 个相邻时段，才能尝试完整连订。';
    }
    return null;
  }

  Future<void> _reloadSchedule() async {
    final loader = widget.loadSlots;
    if (loader == null) return;
    final sequence = ++_loadSequence;
    final venueId = _venueId;
    final requested = _dateMode == 'fixed'
        ? _fixedDateCtrl.text.trim()
        : _beijingDateString(_relativeDays);
    final target = _parseDate(requested);
    final latest = _beijingToday().add(Duration(days: _selectedVenueAdvDay));
    final referenceDate = target == null ||
            target.isAfter(latest) ||
            target.isBefore(_beijingToday())
        ? _formatDate(latest)
        : requested;
    setState(() {
      _loadingSlots = true;
      _slotNotice = null;
    });
    try {
      var slots = await loader(venueId, referenceDate);
      if (!mounted || sequence != _loadSequence) return;
      var sourceDate = referenceDate;
      if (slots.isEmpty && referenceDate != _beijingDateString(0)) {
        sourceDate = _beijingDateString(0);
        slots = await loader(venueId, sourceDate);
      }
      if (!mounted || sequence != _loadSequence) return;
      final times = slots
          .map((s) => s.timeSlot)
          .where((s) => parseSlotMinutes(s) != null)
          .toSet()
          .toList()
        ..sort();
      setState(() {
        _actualTimeSlots = times;
        _actualCourts = slots.map((s) => s.areaName).toSet().toList();
        _selectedTimeSlots = reconcileTimeSlots(_selectedTimeSlots, times);
        if (widget.initialRule == null && times.isNotEmpty) {
          _selectedTimeSlots.removeWhere((s) => !times.contains(s));
        }
        _slotNotice = times.isEmpty
            ? '暂未获取场馆时段，以下为参考时段；执行时以场馆实际放号为准。'
            : sourceDate != requested
                ? '目标日尚无时段，参考本场馆 $sourceDate 的时段；以目标日实际放号为准。'
                : null;
      });
    } catch (_) {
      if (!mounted || sequence != _loadSequence) return;
      setState(() => _slotNotice = '场馆时段加载失败，保留当前选择；可重试获取实际时段。');
    } finally {
      if (mounted && sequence == _loadSequence) {
        setState(() => _loadingSlots = false);
      }
    }
  }

  DateTime _beijingToday() {
    final bj = DateTime.now().toUtc().add(const Duration(hours: 8));
    return DateTime.utc(bj.year, bj.month, bj.day);
  }

  static String _formatDate(DateTime d) {
    final m = d.month.toString().padLeft(2, '0');
    final day = d.day.toString().padLeft(2, '0');
    return '${d.year}-$m-$day';
  }

  static DateTime? _parseDate(String s) {
    final parts = s.trim().split('-');
    if (parts.length != 3) return null;
    final y = int.tryParse(parts[0]);
    final m = int.tryParse(parts[1]);
    final d = int.tryParse(parts[2]);
    if (y == null || m == null || d == null) return null;
    return DateTime.utc(y, m, d);
  }

  static String _weekdayLabel(DateTime d) {
    const names = ['周一', '周二', '周三', '周四', '周五', '周六', '周日'];
    return names[(d.weekday - 1).clamp(0, 6)];
  }

  String _beijingDateString(int addDays) =>
      _formatDate(_beijingToday().add(Duration(days: addDays)));

  int get _selectedVenueAdvDay {
    for (final v in widget.venues) {
      if (v.id == _venueId && v.advanceDay > 0) {
        return v.advanceDay.clamp(1, 14);
      }
    }
    return 3;
  }

  String _computeReleaseDateForTarget(String targetDateStr, int advDay) {
    final today = _beijingToday();
    final target = _parseDate(targetDateStr);
    if (target == null) return _formatDate(today);
    var rel = target.subtract(Duration(days: advDay));
    if (rel.isBefore(today)) rel = today;
    return _formatDate(rel);
  }

  void _selectFutureTargetDate(String dateStr) {
    _dateMode = 'fixed';
    _fixedDateCtrl.text = dateStr;
    final today = _beijingToday();
    final target = _parseDate(dateStr);
    if (target == null) return;
    final adv = _selectedVenueAdvDay;
    final offset = target.difference(today).inDays;
    if (offset > adv) {
      _mode = 'sprint';
      _releaseDateCtrl.text = _computeReleaseDateForTarget(dateStr, adv);
    }
    _reloadSchedule();
  }

  Future<void> _pickTargetDateFromCalendar() async {
    final today = _beijingToday();
    final cur = _parseDate(_fixedDateCtrl.text) ??
        today.add(Duration(days: _selectedVenueAdvDay + 1));
    final picked = await showDatePicker(
      context: context,
      initialDate: cur.isBefore(today)
          ? DateTime(today.year, today.month, today.day)
          : DateTime(cur.year, cur.month, cur.day),
      firstDate: DateTime(today.year, today.month, today.day),
      lastDate: DateTime(
        today.year,
        today.month,
        today.day,
      ).add(const Duration(days: 30)),
      helpText: '选择想打球的日期（未放号日期将自动反推放号冲刺日）',
    );
    if (picked == null || !mounted) return;
    setState(() => _selectFutureTargetDate(_formatDate(picked)));
  }

  String _buildSprintPreviewText() {
    final bjNow = DateTime.now().toUtc().add(const Duration(hours: 8));
    final today = DateTime.utc(bjNow.year, bjNow.month, bjNow.day);
    final rawTime = _releaseTimeCtrl.text.trim().isEmpty
        ? '08:00:00'
        : _releaseTimeCtrl.text.trim();
    final normTime = (rawTime.length == 5 && rawTime.contains(':'))
        ? '$rawTime:00'
        : rawTime;

    DateTime relDay = today;
    final relInput = _releaseDateCtrl.text.trim();
    final parsedRel = _parseDate(relInput);
    if (parsedRel != null) {
      relDay = parsedRel;
    } else {
      final tParts = normTime.split(':');
      if (tParts.length >= 2) {
        final hh = int.tryParse(tParts[0]) ?? 8;
        final mm = int.tryParse(tParts[1]) ?? 0;
        final ss = tParts.length >= 3 ? (int.tryParse(tParts[2]) ?? 0) : 0;
        final nowSec = bjNow.hour * 3600 + bjNow.minute * 60 + bjNow.second;
        if (nowSec >= hh * 3600 + mm * 60 + ss) {
          relDay = today.add(const Duration(days: 1));
        }
      }
    }
    final relStr = _formatDate(relDay);
    String targetStr;
    if (_dateMode == 'fixed') {
      targetStr = _fixedDateCtrl.text.trim();
    } else {
      targetStr = _formatDate(relDay.add(Duration(days: _relativeDays)));
    }
    final parsedTarget = _parseDate(targetStr);
    final wk = parsedTarget != null ? '（${_weekdayLabel(parsedTarget)}）' : '';
    return '执行预览：本机放号点 $relStr $normTime，提前60秒验证登录；基础提前 ${_probeLeadMs / 1000} 秒受限探测，并按 HTTP 时间参考适度扩展窗口。目标 $targetStr$wk 的 $_venueName。';
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _fixedDateCtrl.dispose();
    _courtsCtrl.dispose();
    _releaseTimeCtrl.dispose();
    _releaseDateCtrl.dispose();
    _scrollController.dispose();
    super.dispose();
  }

  bool _matchesReleasePreset(String preset) {
    final cur = _releaseTimeCtrl.text.trim();
    return cur == preset || '$cur:00' == preset;
  }

  bool get _isCourtlessSelected {
    final courts =
        _actualCourts.isNotEmpty ? _actualCourts : widget.knownCourts;
    return courts.isNotEmpty && courts.every((c) => c.isEmpty || c == '预订');
  }

  void _save() {
    final courts = _courtsCtrl.text
        .split(RegExp(r'[,，\s]+'))
        .map((e) => e.trim())
        .where((e) => e.isNotEmpty)
        .toList();

    final rule = WatchRule(
      id: widget.initialRule?.id ?? '',
      name: _nameCtrl.text.trim().isEmpty
          ? '$_venueName 预约规则'
          : _nameCtrl.text.trim(),
      enabled: widget.initialRule?.enabled ?? true,
      priority: _priority,
      venueId: _venueId,
      venueName: _venueName,
      dateMode: _dateMode,
      fixedDate: _dateMode == 'fixed' ? _fixedDateCtrl.text.trim() : '',
      relativeDays: _relativeDays,
      timeSlots: _selectedTimeSlots,
      consecutiveHours: _consecutiveHours,
      consecutiveFallback:
          _consecutiveHours > 1 ? _consecutiveFallback : 'none',
      fulfillAllTimeSlots: _fulfillAllTimeSlots,
      courtPolicy: CourtPolicy(
        preferredCourts: _isCourtlessSelected ? const [] : courts,
        allowAnyFallback: _allowAnyFallback,
        sameCourtMode: _sameCourtMode,
      ),
      mode: _mode,
      sprintConfig: _mode == 'sprint'
          ? SprintConfig(
              releaseTime: _releaseTimeCtrl.text.trim().isEmpty
                  ? '08:00:00'
                  : _releaseTimeCtrl.text.trim(),
              releaseDate: _releaseDateCtrl.text.trim(),
              preWarmSeconds: 60,
              burstSeconds: 60,
              burstIntervalMs: _burstIntervalMs,
              afterBurst: _afterBurst,
              probeLeadMs: _probeLeadMs,
            )
          : null,
      stopOnSuccess: _stopOnSuccess,
    );
    Navigator.of(context).pop(rule);
  }

  @override
  Widget build(BuildContext context) {
    final allTimeOptions = _timeOptions;

    return Dialog(
      insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 20),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      child: SizedBox(
        width: 620,
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                widget.initialRule == null ? '新建监控 / 冲刺规则' : '编辑规则',
                style: const TextStyle(
                  fontSize: 17,
                  fontWeight: FontWeight.w700,
                ),
              ),
              const SizedBox(height: 14),
              Flexible(
                child: Scrollbar(
                  controller: _scrollController,
                  thumbVisibility: true,
                  child: SingleChildScrollView(
                    key: const Key('rule-editor-scroll'),
                    controller: _scrollController,
                    padding: const EdgeInsets.fromLTRB(2, 12, 14, 10),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Row(
                          children: [
                            Expanded(
                              flex: 2,
                              child: TextField(
                                key: const Key('rule-name'),
                                controller: _nameCtrl,
                                decoration: const InputDecoration(
                                  labelText: '规则名称',
                                ),
                              ),
                            ),
                            const SizedBox(width: 10),
                            Expanded(
                              child: DropdownButtonFormField<int>(
                                initialValue: _priority,
                                decoration: const InputDecoration(
                                  labelText: '优先级',
                                ),
                                items: [1, 2, 3, 4, 5]
                                    .map(
                                      (p) => DropdownMenuItem(
                                        value: p,
                                        child: Text(p == 1 ? 'P1（最高）' : 'P$p'),
                                      ),
                                    )
                                    .toList(),
                                onChanged: (v) =>
                                    setState(() => _priority = v ?? 1),
                              ),
                            ),
                          ],
                        ),
                        const SizedBox(height: 12),
                        if (widget.venues.isNotEmpty)
                          DropdownButtonFormField<int>(
                            isExpanded: true,
                            initialValue:
                                widget.venues.any((v) => v.id == _venueId)
                                    ? _venueId
                                    : widget.venues.first.id,
                            decoration: const InputDecoration(
                              labelText: '目标场馆',
                            ),
                            items: widget.venues
                                .map(
                                  (v) => DropdownMenuItem(
                                    value: v.id,
                                    child: Text(
                                      v.advanceDay > 0
                                          ? '${v.name}（提前${v.advanceDay}天放号）'
                                          : v.name,
                                      overflow: TextOverflow.ellipsis,
                                    ),
                                  ),
                                )
                                .toList(),
                            onChanged: (v) {
                              if (v == null) return;
                              final found = widget.venues.firstWhere(
                                (e) => e.id == v,
                              );
                              final adv =
                                  (found.advanceDay > 0 ? found.advanceDay : 3)
                                      .clamp(1, 14);
                              setState(() {
                                _venueId = found.id;
                                _venueName = found.name;
                                _actualTimeSlots = [];
                                _actualCourts = [];
                                _selectedTimeSlots = [];
                                _consecutiveHours = 1;
                                _courtsCtrl.clear();
                                if (widget.initialRule == null &&
                                    _dateMode == 'relative') {
                                  _relativeDays = adv.clamp(0, 7);
                                } else if (_dateMode == 'fixed') {
                                  final target = _parseDate(
                                    _fixedDateCtrl.text,
                                  );
                                  if (target != null &&
                                      target
                                              .difference(_beijingToday())
                                              .inDays >
                                          adv) {
                                    _mode = 'sprint';
                                    _releaseDateCtrl.text =
                                        _computeReleaseDateForTarget(
                                      _fixedDateCtrl.text,
                                      adv,
                                    );
                                  }
                                }
                              });
                              _reloadSchedule();
                            },
                          ),
                        const SizedBox(height: 12),
                        Row(
                          children: [
                            Expanded(
                              child: SegmentedButton<String>(
                                segments: const [
                                  ButtonSegment(
                                    value: 'watch',
                                    label: Text('退订捡漏'),
                                  ),
                                  ButtonSegment(
                                    value: 'sprint',
                                    label: Text('定时放号冲刺（单次）'),
                                  ),
                                ],
                                selected: {_mode},
                                onSelectionChanged: (s) =>
                                    setState(() => _mode = s.first),
                              ),
                            ),
                          ],
                        ),
                        if (_mode == 'sprint') ...[
                          const SizedBox(height: 12),
                          Container(
                            padding: const EdgeInsets.all(12),
                            decoration: BoxDecoration(
                              color: primarySoft,
                              borderRadius: BorderRadius.circular(8),
                            ),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                const Text(
                                  '单次放号冲刺配置（北京时间）',
                                  style: TextStyle(
                                    fontWeight: FontWeight.w600,
                                    fontSize: 12,
                                    color: primaryColor,
                                  ),
                                ),
                                const SizedBox(height: 8),
                                Row(
                                  children: [
                                    Expanded(
                                      child: TextField(
                                        controller: _releaseTimeCtrl,
                                        onChanged: (_) => setState(() {}),
                                        decoration: const InputDecoration(
                                          labelText: '放号时间 (HH:MM:SS)',
                                          hintText:
                                              '08:40:00 / 08:00:00 / 00:00:00',
                                        ),
                                      ),
                                    ),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      child: TextField(
                                        controller: _releaseDateCtrl,
                                        onChanged: (_) => setState(() {}),
                                        decoration: const InputDecoration(
                                          labelText: '放号日期（留空=下一次）',
                                          hintText: 'YYYY-MM-DD',
                                        ),
                                      ),
                                    ),
                                  ],
                                ),
                                const SizedBox(height: 6),
                                Wrap(
                                  spacing: 6,
                                  runSpacing: 6,
                                  crossAxisAlignment: WrapCrossAlignment.center,
                                  children: [
                                    const Text(
                                      '常用放号：',
                                      style: TextStyle(
                                        fontSize: 11,
                                        color: textMuted,
                                      ),
                                    ),
                                    for (final entry
                                        in commonReleaseTimePresets)
                                      ChoiceChip(
                                        key: Key('release-preset-${entry.$1}'),
                                        label: Text(
                                          entry.$2,
                                          style: const TextStyle(fontSize: 11),
                                        ),
                                        visualDensity: VisualDensity.compact,
                                        materialTapTargetSize:
                                            MaterialTapTargetSize.shrinkWrap,
                                        selected: _matchesReleasePreset(
                                          entry.$1,
                                        ),
                                        onSelected: (_) => setState(() {
                                          _releaseTimeCtrl.text = entry.$1;
                                        }),
                                      ),
                                  ],
                                ),
                                const SizedBox(height: 8),
                                Row(
                                  children: [
                                    Expanded(
                                      child: DropdownButtonFormField<int>(
                                        initialValue: _burstIntervalMs,
                                        decoration: const InputDecoration(
                                          labelText: '冲刺轮询间隔',
                                        ),
                                        items: const [
                                          DropdownMenuItem(
                                            value: 100,
                                            child: Text('100 ms（极速）'),
                                          ),
                                          DropdownMenuItem(
                                            value: 200,
                                            child: Text('200 ms'),
                                          ),
                                          DropdownMenuItem(
                                            value: 250,
                                            child: Text('250 ms'),
                                          ),
                                          DropdownMenuItem(
                                            value: 350,
                                            child: Text('350 ms'),
                                          ),
                                          DropdownMenuItem(
                                            value: 500,
                                            child: Text('500 ms'),
                                          ),
                                        ],
                                        onChanged: (v) => setState(
                                          () => _burstIntervalMs = v ?? 100,
                                        ),
                                      ),
                                    ),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      child: DropdownButtonFormField<String>(
                                        initialValue: _afterBurst,
                                        decoration: const InputDecoration(
                                          labelText: '冲刺结束后',
                                        ),
                                        items: const [
                                          DropdownMenuItem(
                                            value: 'watch',
                                            child: Text('自动转捡漏监控'),
                                          ),
                                          DropdownMenuItem(
                                            value: 'stop',
                                            child: Text('自动停用规则'),
                                          ),
                                        ],
                                        onChanged: (v) => setState(
                                          () => _afterBurst = v ?? 'watch',
                                        ),
                                      ),
                                    ),
                                  ],
                                ),
                                const SizedBox(height: 14),
                                DropdownButtonFormField<int>(
                                  initialValue: _probeLeadMs,
                                  isExpanded: true,
                                  decoration: const InputDecoration(
                                      labelText: '基础提前探测时间'),
                                  items: {
                                    500,
                                    1000,
                                    1500,
                                    2000,
                                    3000,
                                    5000,
                                    _probeLeadMs
                                  }
                                      .map((ms) => DropdownMenuItem(
                                          value: ms,
                                          child: Text('提前 ${ms / 1000} 秒')))
                                      .toList(),
                                  onChanged: (value) => setState(
                                      () => _probeLeadMs = value ?? 1000),
                                ),
                                const SizedBox(height: 6),
                                const Text(
                                    '提前阶段受共享频率限制；临近放号复核登录。HTTP 时间仅作参考，不会据此延后本机预计放号点前的探测。',
                                    style: TextStyle(
                                        fontSize: 11, color: textMuted)),
                              ],
                            ),
                          ),
                        ],
                        const SizedBox(height: 12),
                        Row(
                          children: [
                            Expanded(
                              child: SegmentedButton<String>(
                                segments: const [
                                  ButtonSegment(
                                    value: 'relative',
                                    label: Text('相对天数'),
                                  ),
                                  ButtonSegment(
                                    value: 'fixed',
                                    label: Text('固定日期'),
                                  ),
                                ],
                                selected: {_dateMode},
                                onSelectionChanged: (s) => setState(() {
                                  _dateMode = s.first;
                                  _reloadSchedule();
                                }),
                              ),
                            ),
                            const SizedBox(width: 10),
                            Expanded(
                              child: _dateMode == 'relative'
                                  ? DropdownButtonFormField<int>(
                                      initialValue: _relativeDays.clamp(0, 7),
                                      decoration: const InputDecoration(
                                        labelText: '预订哪一天',
                                      ),
                                      items: List.generate(
                                        8,
                                        (i) => DropdownMenuItem(
                                          value: i,
                                          child: Text(
                                            i == 0 ? '当天 (+0天)' : '+$i 天',
                                          ),
                                        ),
                                      ),
                                      onChanged: (v) => setState(() {
                                        _relativeDays = v ?? 2;
                                        _reloadSchedule();
                                      }),
                                    )
                                  : TextField(
                                      controller: _fixedDateCtrl,
                                      onChanged: (_) {
                                        setState(() {});
                                        if (RegExp(
                                          r'^\d{4}-\d{2}-\d{2}$',
                                        ).hasMatch(
                                            _fixedDateCtrl.text.trim())) {
                                          _reloadSchedule();
                                        }
                                      },
                                      decoration: InputDecoration(
                                        labelText: '目标日期 (YYYY-MM-DD)',
                                        suffixIcon: IconButton(
                                          key: const Key(
                                            'rule-pick-target-date-btn',
                                          ),
                                          tooltip: '选择打球日期（含未放号日期）',
                                          icon: const Icon(
                                            Icons.calendar_month_rounded,
                                            size: 18,
                                          ),
                                          onPressed:
                                              _pickTargetDateFromCalendar,
                                        ),
                                      ),
                                    ),
                            ),
                          ],
                        ),
                        const SizedBox(height: 6),
                        Wrap(
                          key: const Key('quick-target-date-strip'),
                          spacing: 6,
                          runSpacing: 6,
                          crossAxisAlignment: WrapCrossAlignment.center,
                          children: [
                            const Text(
                              '快捷选日：',
                              style: TextStyle(fontSize: 11, color: textMuted),
                            ),
                            for (var off = _selectedVenueAdvDay;
                                off <= _selectedVenueAdvDay + 3;
                                off++)
                              Builder(
                                builder: (_) {
                                  final d = _beijingDateString(off);
                                  final parsed = _parseDate(d)!;
                                  final unreleased = off > _selectedVenueAdvDay;
                                  final selected = _dateMode == 'fixed' &&
                                      _fixedDateCtrl.text.trim() == d;
                                  return ChoiceChip(
                                    key: Key('rule-target-chip-$d'),
                                    label: Text(
                                      unreleased
                                          ? '${d.substring(5)} ${_weekdayLabel(parsed)}·待放号'
                                          : '${d.substring(5)} ${_weekdayLabel(parsed)}',
                                      style: TextStyle(
                                        fontSize: 11,
                                        color: selected
                                            ? primaryColor
                                            : (unreleased
                                                ? warningColor
                                                : textPrimary),
                                      ),
                                    ),
                                    visualDensity: VisualDensity.compact,
                                    materialTapTargetSize:
                                        MaterialTapTargetSize.shrinkWrap,
                                    selected: selected,
                                    onSelected: (_) => setState(
                                      () => _selectFutureTargetDate(d),
                                    ),
                                  );
                                },
                              ),
                          ],
                        ),
                        if (_mode == 'sprint') ...[
                          const SizedBox(height: 8),
                          Container(
                            key: const Key('rule-schedule-preview'),
                            padding: const EdgeInsets.symmetric(
                              horizontal: 10,
                              vertical: 7,
                            ),
                            decoration: BoxDecoration(
                              color: const Color(0xFFF0FDF4),
                              borderRadius: BorderRadius.circular(6),
                              border: Border.all(
                                color: successColor.withValues(alpha: 0.35),
                              ),
                            ),
                            child: Row(
                              children: [
                                const Icon(
                                  Icons.bolt_rounded,
                                  size: 16,
                                  color: successColor,
                                ),
                                const SizedBox(width: 6),
                                Expanded(
                                  child: Text(
                                    _buildSprintPreviewText(),
                                    style: const TextStyle(
                                      fontSize: 11.5,
                                      color: Color(0xFF166534),
                                    ),
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ] else if (_dateMode == 'fixed' &&
                            (_parseDate(
                                      _fixedDateCtrl.text.trim(),
                                    )?.difference(_beijingToday()).inDays ??
                                    0) >
                                _selectedVenueAdvDay) ...[
                          const SizedBox(height: 8),
                          Container(
                            key: const Key('unreleased-watch-warning'),
                            padding: const EdgeInsets.symmetric(
                              horizontal: 10,
                              vertical: 6,
                            ),
                            decoration: BoxDecoration(
                              color: const Color(0xFFFFFBEB),
                              borderRadius: BorderRadius.circular(6),
                              border: Border.all(
                                color: warningColor.withValues(alpha: 0.45),
                              ),
                            ),
                            child: Row(
                              children: [
                                const Icon(
                                  Icons.schedule_rounded,
                                  size: 16,
                                  color: warningColor,
                                ),
                                const SizedBox(width: 6),
                                Expanded(
                                  child: Text(
                                    '${_fixedDateCtrl.text.trim()} 尚未放号（预计 ${_computeReleaseDateForTarget(_fixedDateCtrl.text.trim(), _selectedVenueAdvDay)} 放号）',
                                    style: const TextStyle(
                                      fontSize: 11.5,
                                      color: Color(0xFF78350F),
                                    ),
                                  ),
                                ),
                                TextButton(
                                  style: TextButton.styleFrom(
                                    visualDensity: VisualDensity.compact,
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 8,
                                    ),
                                  ),
                                  onPressed: () => setState(
                                    () => _selectFutureTargetDate(
                                      _fixedDateCtrl.text.trim(),
                                    ),
                                  ),
                                  child: const Text(
                                    '一键改为放号冲刺',
                                    style: TextStyle(fontSize: 11.5),
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ],
                        const SizedBox(height: 12),
                        const Text(
                          '目标时段（可多选，按勾选先后顺序优先）',
                          style: TextStyle(fontSize: 12, color: textMuted),
                        ),
                        const SizedBox(height: 6),
                        if (_loadingSlots) const LinearProgressIndicator(),
                        if (_slotNotice != null || widget.loadSlots == null)
                          Padding(
                            padding: const EdgeInsets.symmetric(vertical: 8),
                            child: Text(
                              _slotNotice ?? '参考时段，执行时以场馆实际放号为准。',
                              style: const TextStyle(
                                fontSize: 12,
                                color: textMuted,
                              ),
                            ),
                          ),
                        if (_slotNotice != null && widget.loadSlots != null)
                          Align(
                            alignment: Alignment.centerLeft,
                            child: TextButton(
                              onPressed: _loadingSlots ? null : _reloadSchedule,
                              child: const Text('刷新场馆时段'),
                            ),
                          ),
                        Wrap(
                          spacing: 6,
                          runSpacing: 6,
                          children: allTimeOptions.map((ts) {
                            final selected = _selectedTimeSlots.contains(ts);
                            return FilterChip(
                              label: Text(
                                ts,
                                style: const TextStyle(fontSize: 12),
                              ),
                              selected: selected,
                              onSelected: (v) {
                                setState(() {
                                  if (v) {
                                    _selectedTimeSlots.add(ts);
                                  } else {
                                    _selectedTimeSlots.remove(ts);
                                  }
                                });
                              },
                            );
                          }).toList(),
                        ),
                        const SizedBox(height: 12),
                        Row(
                          children: [
                            Expanded(
                              key: const Key('consecutive-count'),
                              child: DropdownButtonFormField<int>(
                                key: ValueKey(
                                  'consecutive-count-$_venueId-$_consecutiveHours',
                                ),
                                initialValue: _consecutiveHours,
                                isExpanded: true,
                                decoration: const InputDecoration(
                                  labelText: '预约段数',
                                ),
                                items: {
                                  for (var count = 1;
                                      count <= _maxConsecutive;
                                      count++)
                                    count,
                                  _consecutiveHours,
                                }
                                    .map(
                                      (count) => DropdownMenuItem(
                                        value: count,
                                        child: Text(
                                          count == 1 ? '单时段' : '连订 $count 段',
                                        ),
                                      ),
                                    )
                                    .toList(),
                                onChanged: (count) => setState(
                                  () => _consecutiveHours = count ?? 1,
                                ),
                              ),
                            ),
                            if (_consecutiveHours > 1 &&
                                !_isCourtlessSelected) ...[
                              const SizedBox(width: 10),
                              Expanded(
                                child: DropdownButtonFormField<String>(
                                  isExpanded: true,
                                  initialValue: _sameCourtMode,
                                  decoration: const InputDecoration(
                                    labelText: '连订场地策略',
                                  ),
                                  items: const [
                                    DropdownMenuItem(
                                      value: 'prefer_same',
                                      child: Text('优先同一场地'),
                                    ),
                                    DropdownMenuItem(
                                      value: 'require_same',
                                      child: Text('必须同一场地'),
                                    ),
                                    DropdownMenuItem(
                                      value: 'allow_split',
                                      child: Text('允许跨场地拼接'),
                                    ),
                                  ],
                                  onChanged: (v) => setState(
                                    () => _sameCourtMode = v ?? 'prefer_same',
                                  ),
                                ),
                              ),
                            ],
                          ],
                        ),
                        Padding(
                          padding: const EdgeInsets.only(top: 8),
                          child: Text(
                            '每段时长以时段标签为准；${(_selectedVenue?.advanceNum ?? 0) > 0 ? '场馆单次预约上限 ${_selectedVenue!.advanceNum} 段，' : ''}当前时段表最多可连订 $_maxConsecutive 段。',
                            style: const TextStyle(
                              fontSize: 12,
                              color: textMuted,
                            ),
                          ),
                        ),
                        if (_consecutiveHours > 1) ...[
                          const SizedBox(height: 16),
                          DropdownButtonFormField<String>(
                            key: const Key('consecutive-fallback'),
                            initialValue: _consecutiveFallback,
                            isExpanded: true,
                            decoration: const InputDecoration(
                              labelText: '连订失败时',
                            ),
                            items: const [
                              DropdownMenuItem(
                                value: 'none',
                                child: Text('仅等完整连订'),
                              ),
                              DropdownMenuItem(
                                value: 'single',
                                child: Text('连订失败后尝试单段'),
                              ),
                            ],
                            onChanged: (value) => setState(
                              () => _consecutiveFallback = value ?? 'none',
                            ),
                          ),
                          const SizedBox(height: 6),
                          Text(
                            _consecutiveFallback == 'single'
                                ? '先尝试完整连订；没有可用组合或提交失败后，按所选时段顺序尝试单段。回退可能只订到部分时段。'
                                : '只接受完整的连续时段，不自动减少预约段数。',
                            style: const TextStyle(
                              fontSize: 12,
                              color: textMuted,
                            ),
                          ),
                        ],
                        if (_bookingError != null)
                          Padding(
                            padding: const EdgeInsets.only(top: 8),
                            child: Text(
                              _bookingError!,
                              style: const TextStyle(
                                fontSize: 12,
                                color: dangerColor,
                              ),
                            ),
                          ),
                        if (_selectedTimeSlots.length > 1) ...[
                          const SizedBox(height: 10),
                          SegmentedButton<bool>(
                            segments: const [
                              ButtonSegment(
                                value: true,
                                label: Text('所选时段全部都要抢（多时段需求）'),
                              ),
                              ButtonSegment(
                                value: false,
                                label: Text('抢到一组即完成（连订或回退单段）'),
                              ),
                            ],
                            selected: {_fulfillAllTimeSlots},
                            onSelectionChanged: (s) =>
                                setState(() => _fulfillAllTimeSlots = s.first),
                          ),
                        ],
                        if (!_isCourtlessSelected) ...[
                          const SizedBox(height: 12),
                          TextField(
                            controller: _courtsCtrl,
                            decoration: const InputDecoration(
                              labelText: '偏好场地顺序（逗号分隔，留空表示任意）',
                              hintText: '例如：场地1, 场地2（或 3号场, 4号场）',
                            ),
                          ),
                          CheckboxListTile(
                            value: _allowAnyFallback,
                            onChanged: (v) =>
                                setState(() => _allowAnyFallback = v ?? true),
                            title: const Text(
                              '首选场地不可选时，自动抢同时间同场馆其他同类场地（直到抢到为止）',
                              style: TextStyle(fontSize: 13),
                            ),
                            contentPadding: EdgeInsets.zero,
                            controlAffinity: ListTileControlAffinity.leading,
                            dense: true,
                          ),
                        ],
                        CheckboxListTile(
                          value: _stopOnSuccess,
                          onChanged: (v) =>
                              setState(() => _stopOnSuccess = v ?? true),
                          title: const Text(
                            '预订成功后自动停用此规则',
                            style: TextStyle(fontSize: 13),
                          ),
                          contentPadding: EdgeInsets.zero,
                          controlAffinity: ListTileControlAffinity.leading,
                          dense: true,
                        ),
                      ],
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 12),
              Row(
                mainAxisAlignment: MainAxisAlignment.end,
                children: [
                  TextButton(
                    onPressed: () => Navigator.of(context).pop(),
                    child: const Text('取消'),
                  ),
                  const SizedBox(width: 8),
                  FilledButton(
                    onPressed: _selectedTimeSlots.isEmpty ||
                            _bookingError != null ||
                            _loadingSlots
                        ? null
                        : _save,
                    child: const Text('保存规则'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

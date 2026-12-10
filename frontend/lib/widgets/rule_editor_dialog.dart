import 'package:flutter/material.dart';

import '../models/rule_models.dart';
import '../models/venue_models.dart';
import '../models/booking_slots.dart';
import '../services/api_service.dart' show SlotsResponse;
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
  final Future<SlotsResponse> Function(int venueId, String date)? loadSchedule;
  final Future<BookingLimitInfo> Function(int venueId)? loadBookingLimit;
  final Future<BookingLimitInfo> Function(int venueId, String venueName)?
      loadNamedBookingLimit;

  const RuleEditorDialog({
    super.key,
    required this.venues,
    this.initialRule,
    this.knownCourts = const [],
    this.loadSlots,
    this.loadSchedule,
    this.loadBookingLimit,
    this.loadNamedBookingLimit,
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
  late final TextEditingController _fallbackAfterCtrl;

  late int _venueId;
  late String _venueName;
  late int _priority;
  late String _dateMode;
  late int _relativeDays;
  late int _consecutiveHours;
  late int _minConsecutiveSlots;
  late bool _allowPartialBooking;
  final _scrollController = ScrollController();
  List<String> _actualTimeSlots = [];
  List<String> _actualCourts = [];
  bool _loadingSlots = false;
  String? _slotNotice;
  int _loadSequence = 0;
  int _limitSequence = 0;
  BookingLimitInfo? _loadedLimit;
  String? _limitNotice;
  bool _loadingLimit = false;
  late final int _knownCourtsVenueId;
  late bool _fulfillAllTimeSlots;
  late String _sameCourtMode;
  late String _fallbackScope;
  late String _mode;
  late int _burstIntervalMs;
  late String _afterBurst;
  late int _probeLeadMs;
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
    _knownCourtsVenueId = _venueId;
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
    _minConsecutiveSlots = r?.effectiveMinConsecutiveSlots ?? 1;
    _allowPartialBooking = r?.effectiveAllowPartialBooking ?? true;
    _fulfillAllTimeSlots = r == null || r.effectiveBookingGoal == 'all';
    _sameCourtMode = r?.courtPolicy.sameCourtMode == 'allow_split' ||
            r?.courtPolicy.sameCourtMode == 'prefer_same'
        ? 'allow_split'
        : 'require_same';
    _fallbackScope = r?.courtPolicy.effectiveFallbackScope ?? 'any';
    _fallbackAfterCtrl = TextEditingController(text: r?.fallbackAfter ?? '');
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
    _selectedTimeSlots = List<String>.from(
      r?.timeSlots.isNotEmpty == true
          ? r!.timeSlots
          : const ['18:00-19:00', '19:00-20:00'],
    );
    _reloadSchedule();
    _reloadBookingLimit();
  }

  Venue? get _selectedVenue {
    for (final venue in widget.venues) {
      if (venue.id == _venueId) return venue;
    }
    return null;
  }

  List<Venue> get _venueOptions => [
        if (!widget.venues.any((v) => v.id == _venueId))
          Venue(id: _venueId, name: _venueName, advanceDay: 0),
        ...widget.venues,
      ];

  List<String> get _timeOptions {
    final labels = <String, String>{};
    for (final slot in [...defaultTimeSlotPresets, ..._selectedTimeSlots]) {
      labels[normalizedSlotKey(slot)] = slot;
    }
    if (_actualTimeSlots.isNotEmpty) {
      labels.clear();
      for (final slot in [..._selectedTimeSlots, ..._actualTimeSlots]) {
        labels[normalizedSlotKey(slot)] = slot;
      }
    }
    return labels.values.toList()..sort();
  }

  List<String> get _preferredCourts => _courtsCtrl.text
      .split(RegExp(r'[,，]+'))
      .map((c) => c.trim())
      .where((c) => c.isNotEmpty)
      .toSet()
      .toList();
  List<String> get _scopedKnownCourts =>
      _venueId == _knownCourtsVenueId ? widget.knownCourts : const [];
  List<String> get _courtOptions => {
        ..._scopedKnownCourts,
        ..._actualCourts,
      }.where((c) => c.isNotEmpty && c != '预订').toList();
  bool get _allowCourtChange =>
      _fulfillAllTimeSlots &&
      _allowPartialBooking &&
      _sameCourtMode != 'require_same';

  void _setCourts(List<String> values) => _courtsCtrl.text = values.join(', ');

  String get _bookingSummary {
    final total = _selectedTimeSlots.length;
    final court = _preferredCourts.isEmpty
        ? '任意可接受场地'
        : '优先 ${_preferredCourts.join('、')}';
    final range = switch (_fallbackScope) {
      'selected' => '仅限已选场地',
      'same_category' => '也接受可识别的同类场地',
      _ => '也接受本场馆其他场地',
    };
    if (_fulfillAllTimeSlots) {
      return '所选全部 $total 段都需要。$court，$range。'
          '${_allowPartialBooking ? '优先整组，允许分单补齐；已订时段不重复预约。' : '只接受同场地完整一单，缺段不下单。'}'
          '${_allowCourtChange ? '允许中途换场，尽量减少换场。' : '所有订单必须保持同一场地。'}'
          '全部确认预约后结束；分单可能只成功一部分。';
    }
    final fallback = _minConsecutiveSlots < _consecutiveHours
        ? '${_fallbackAfterCtrl.text.trim().isEmpty ? '完整方案不可得时立即' : '${_fallbackAfterCtrl.text.trim()}（北京时间）后才'}考虑较短方案，最低连续 $_minConsecutiveSlots 段。'
        : '不缩短目标段数。';
    return '从所选 $total 个候选时段中，预约同一场地连续 $_consecutiveHours 段即可。$court，$range。$fallback'
        '按段数从多到少、时间从早到晚、场地偏好排序；一个符合条件的方案确认预约后结束。';
  }

  int get _maxConsecutive {
    final run = longestConsecutiveRun(
      _actualTimeSlots.isEmpty ? _timeOptions : _actualTimeSlots,
    );
    final limit = _bookingLimit.submissionLimit;
    final max = run > limit ? limit : run;
    return max < 1 ? 1 : max;
  }

  BookingLimitInfo get _bookingLimit {
    if (_loadedLimit?.venueId == _venueId) return _loadedLimit!;
    final venue = _selectedVenue;
    return venue == null
        ? BookingLimitInfo(venueId: _venueId)
        : BookingLimitInfo.fromVenue(venue);
  }

  String get _bookingLimitDescription {
    final info = _bookingLimit;
    return '每段时长以场馆实际标签为准。${info.description}${_fulfillAllTimeSlots ? '；不限制“全部需要”的总段数' : ''}。';
  }

  Future<void> _reloadBookingLimit() async {
    final loader = widget.loadBookingLimit;
    if (loader == null && widget.loadNamedBookingLimit == null) return;
    final sequence = ++_limitSequence;
    final venueId = _venueId;
    final venueName = _venueName;
    setState(() {
      _loadingLimit = true;
      _limitNotice = null;
    });
    try {
      final info = widget.loadNamedBookingLimit != null
          ? await widget.loadNamedBookingLimit!(venueId, venueName)
          : await loader!(venueId);
      if (!mounted || sequence != _limitSequence || venueId != _venueId) return;
      if (info.venueId != venueId) throw StateError('返回的上限不属于当前场馆');
      setState(() {
        _loadedLimit = info;
        _limitNotice = info.notice.isEmpty ? null : info.notice;
      });
    } catch (error) {
      if (!mounted || sequence != _limitSequence || venueId != _venueId) return;
      setState(() => _limitNotice = '上限查询失败：$error');
    } finally {
      if (mounted && sequence == _limitSequence) {
        setState(() => _loadingLimit = false);
      }
    }
  }

  String? get _bookingError {
    if (!_fulfillAllTimeSlots && _consecutiveHours > _maxConsecutive) {
      return '按当前单笔上限和时段表，最多可选连续 $_maxConsecutive 段，请调整理想段数。';
    }
    if (_actualTimeSlots.isNotEmpty &&
        _selectedTimeSlots.any((s) => !_actualTimeSlots.contains(s))) {
      return '部分已选时段不在当前场馆时段表中，请重新选择。';
    }
    if (!_fulfillAllTimeSlots &&
        _consecutiveHours > 1 &&
        longestConsecutiveRun(_selectedTimeSlots) < _consecutiveHours) {
      return '请至少选择 $_consecutiveHours 个相邻时段，才能尝试完整连订。';
    }
    if (_fulfillAllTimeSlots &&
        !_allowPartialBooking &&
        (_selectedTimeSlots.length > _maxConsecutive ||
            longestConsecutiveRun(_selectedTimeSlots) !=
                _selectedTimeSlots.length)) {
      return '完整一单要求所选时段全部相邻且不超过单笔上限；请允许分单补齐或调整时段。';
    }
    if (!_isCourtlessSelected &&
        _fallbackScope != 'any' &&
        _preferredCourts.isEmpty) {
      return '请先选择至少一个场地，或将场地范围改为本场馆任意场地。';
    }
    if (!_fulfillAllTimeSlots &&
        _minConsecutiveSlots < _consecutiveHours &&
        _fallbackAfterCtrl.text.trim().isNotEmpty) {
      final raw = _fallbackAfterCtrl.text.trim();
      final date = DateTime.tryParse(raw.replaceFirst(' ', 'T'));
      if (!RegExp(r'^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$').hasMatch(raw) ||
          date == null ||
          '${_formatDate(date)} ${date.hour.toString().padLeft(2, '0')}:${date.minute.toString().padLeft(2, '0')}:${date.second.toString().padLeft(2, '0')}' !=
              raw) {
        return '放宽时间格式需为 YYYY-MM-DD HH:MM:SS（北京时间）。';
      }
    }
    return null;
  }

  Future<void> _reloadSchedule() async {
    if (widget.loadSchedule == null && widget.loadSlots == null) return;
    Future<SlotsResponse> loader(int venueId, String date) async =>
        widget.loadSchedule != null
            ? await widget.loadSchedule!(venueId, date)
            : SlotsResponse(slots: await widget.loadSlots!(venueId, date));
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
      _actualTimeSlots = [];
      _actualCourts = [];
    });
    try {
      var response = await loader(venueId, referenceDate);
      if (!mounted || sequence != _loadSequence) return;
      var sourceDate = referenceDate;
      // Only a successful empty response permits a bounded reference lookup.
      // A school notice (including not-yet-open) must not start more requests.
      final referenceDates = <String>{
        _beijingDateString(1),
        _beijingDateString(0),
      }..remove(referenceDate);
      for (final candidate in referenceDates) {
        if (response.slots.isNotEmpty || response.notice?.isNotEmpty == true) {
          break;
        }
        sourceDate = candidate;
        response = await loader(venueId, sourceDate);
        if (!mounted || sequence != _loadSequence) return;
      }
      if (!mounted || sequence != _loadSequence) return;
      final slots = response.slots;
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
        _slotNotice = response.notice?.isNotEmpty == true
            ? '学校服务提示：${response.notice}。暂未取得场地列表，以下为参考时段；这不代表目标日没有场地。'
            : times.isEmpty
                ? '场馆接口本次返回空列表，不能据此判断是否未放号。以下为参考时段；执行时以目标日实际库存为准。'
                : sourceDate != requested
                    ? '当前使用本场馆 $sourceDate 的场地与时段作参考；目标日 $requested 的场地和放号情况以实际查询为准。'
                    : null;
      });
    } catch (error) {
      if (!mounted || sequence != _loadSequence) return;
      setState(() => _slotNotice = '场馆时段加载失败：$error。保留当前选择，参考时段不代表实际放号。');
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
    _fallbackAfterCtrl.dispose();
    _scrollController.dispose();
    super.dispose();
  }

  bool _matchesReleasePreset(String preset) {
    final cur = _releaseTimeCtrl.text.trim();
    return cur == preset || '$cur:00' == preset;
  }

  bool get _isCourtlessSelected {
    final courts =
        _actualCourts.isNotEmpty ? _actualCourts : _scopedKnownCourts;
    return courts.isNotEmpty && courts.every((c) => c.isEmpty || c == '预订');
  }

  void _save() {
    final courts = _preferredCourts;
    final timeSlots = List<String>.from(_selectedTimeSlots);
    if (widget.initialRule?.progress == null) {
      timeSlots.sort((a, b) {
        final aStart = parseSlotMinutes(a)?.$1;
        final bStart = parseSlotMinutes(b)?.$1;
        return aStart != null && bStart != null
            ? aStart.compareTo(bStart)
            : a.compareTo(b);
      });
    }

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
      timeSlots: timeSlots,
      consecutiveHours: _consecutiveHours,
      consecutiveFallback: !_fulfillAllTimeSlots &&
              _minConsecutiveSlots == 1 &&
              _consecutiveHours > 1
          ? 'single'
          : 'none',
      fulfillAllTimeSlots: _fulfillAllTimeSlots,
      bookingGoal: _fulfillAllTimeSlots ? 'all' : 'any',
      allowPartialBooking: _fulfillAllTimeSlots && _allowPartialBooking,
      minConsecutiveSlots: _fulfillAllTimeSlots ? 1 : _minConsecutiveSlots,
      fallbackAfter:
          !_fulfillAllTimeSlots && _minConsecutiveSlots < _consecutiveHours
              ? _fallbackAfterCtrl.text.trim()
              : '',
      progress: widget.initialRule?.progress,
      courtPolicy: CourtPolicy(
        preferredCourts: _isCourtlessSelected ? const [] : courts,
        allowAnyFallback: _fallbackScope != 'selected',
        fallbackScope: _isCourtlessSelected ? 'any' : _fallbackScope,
        sameCourtMode: _allowCourtChange ? 'allow_split' : 'require_same',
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
      stopOnSuccess: true,
    );
    Navigator.of(context).pop(rule);
  }

  List<Widget> _goalSelector() => [
        DropdownButtonFormField<bool>(
          key: const Key('booking-goal'),
          borderRadius: BorderRadius.circular(12),
          initialValue: _fulfillAllTimeSlots,
          decoration: const InputDecoration(labelText: '预约目标'),
          isExpanded: true,
          items: const [
            DropdownMenuItem(value: true, child: Text('指定时段全部需要')),
            DropdownMenuItem(value: false, child: Text('找一组连续时间即可')),
          ],
          onChanged: (value) =>
              setState(() => _fulfillAllTimeSlots = value ?? true),
        ),
        const SizedBox(height: 12),
      ];

  List<Widget> _bookingControls() => [
        if (_fulfillAllTimeSlots) ...[
          Text('目标：全部 ${_selectedTimeSlots.length} 段，每个时段都需要',
              style: const TextStyle(fontWeight: FontWeight.w600)),
          CheckboxListTile(
            key: const Key('allow-partial-booking'),
            value: _allowPartialBooking,
            onChanged: (value) =>
                setState(() => _allowPartialBooking = value ?? false),
            title: const Text('允许分单补齐'),
            subtitle: const Text('优先整组；缺少完整组合时先订可用部分，再补剩余时段。可能只成功一部分。'),
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
          ),
          if (_allowPartialBooking && !_isCourtlessSelected)
            CheckboxListTile(
              key: const Key('allow-court-change'),
              value: _allowCourtChange,
              onChanged: (value) => setState(() => _sameCourtMode =
                  value == true ? 'allow_split' : 'require_same'),
              title: const Text('允许中途换场'),
              subtitle: const Text('每笔订单仍为同一场地；关闭时，第一笔成功后其余时段只补同一场地。'),
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
            ),
        ] else ...[
          DropdownButtonFormField<int>(
            key: ValueKey('consecutive-count-$_venueId-$_consecutiveHours'),
            borderRadius: BorderRadius.circular(12),
            initialValue: _consecutiveHours,
            decoration: const InputDecoration(labelText: '理想连续段数'),
            items: {
              for (var i = 1; i <= _maxConsecutive; i++) i,
              _consecutiveHours
            }
                .map((n) => DropdownMenuItem(value: n, child: Text('连订 $n 段')))
                .toList(),
            onChanged: (value) => setState(() {
              final wasStrict = _minConsecutiveSlots == _consecutiveHours;
              _consecutiveHours = value ?? 1;
              if (wasStrict || _minConsecutiveSlots > _consecutiveHours) {
                _minConsecutiveSlots = _consecutiveHours;
              }
            }),
          ),
          const SizedBox(height: 12),
          DropdownButtonFormField<int>(
            key: ValueKey(
                'minimum-slots-$_minConsecutiveSlots-$_consecutiveHours'),
            borderRadius: BorderRadius.circular(12),
            initialValue: _minConsecutiveSlots.clamp(1, _consecutiveHours),
            decoration: const InputDecoration(labelText: '最低接受连续段数'),
            items: List.generate(_consecutiveHours, (i) => i + 1)
                .map((n) => DropdownMenuItem(
                    value: n,
                    child: Text(n == _consecutiveHours ? '$n 段（不缩短）' : '$n 段')))
                .toList(),
            onChanged: (value) => setState(
                () => _minConsecutiveSlots = value ?? _consecutiveHours),
          ),
          if (_minConsecutiveSlots < _consecutiveHours) ...[
            const SizedBox(height: 12),
            TextField(
              key: const Key('fallback-after'),
              controller: _fallbackAfterCtrl,
              decoration: const InputDecoration(
                labelText: '允许缩短的时间（北京时间，可留空）',
                hintText: 'YYYY-MM-DD HH:MM:SS',
                helperText: '留空：完整方案不可得时立即考虑较短方案。',
                helperMaxLines: 2,
              ),
              onChanged: (_) => setState(() {}),
            ),
          ],
          const Padding(
            padding: EdgeInsets.only(top: 8),
            child: Text('一次预约必须同场地且连续；需要分单或中途换场，请使用“指定时段全部需要”。',
                style: TextStyle(fontSize: 12, color: textMuted)),
          ),
        ],
        Padding(
          padding: const EdgeInsets.symmetric(vertical: 8),
          child: Text(_bookingLimitDescription,
              style: const TextStyle(fontSize: 12, color: textMuted)),
        ),
        if (_loadingLimit)
          const Text('正在查询场馆连订上限…',
              style: TextStyle(fontSize: 12, color: textMuted)),
        if (_limitNotice != null)
          Text(_limitNotice!,
              style: const TextStyle(fontSize: 12, color: textMuted)),
        if (_bookingLimit.provenance.isNotEmpty)
          Text(_bookingLimit.provenance,
              style: const TextStyle(fontSize: 12, color: textMuted)),
        if (!_isCourtlessSelected) ...[
          const SizedBox(height: 8),
          const Text('场地偏好（点击选择，按下方顺序优先）',
              style: TextStyle(fontWeight: FontWeight.w600)),
          if (_courtOptions.isNotEmpty)
            Wrap(
                spacing: 6,
                runSpacing: 4,
                children: _courtOptions
                    .map((court) => FilterChip(
                          label: Text(court),
                          selected: _preferredCourts.contains(court),
                          onSelected: (selected) => setState(() {
                            final courts = _preferredCourts;
                            if (selected) {
                              courts.add(court);
                            } else {
                              courts.remove(court);
                            }
                            _setCourts(courts);
                          }),
                        ))
                    .toList())
          else
            TextField(
              controller: _courtsCtrl,
              decoration: const InputDecoration(labelText: '场地名称（暂未取得列表，逗号分隔）'),
              onChanged: (_) => setState(() {}),
            ),
          for (var i = 0; i < _preferredCourts.length; i++)
            Row(children: [
              Expanded(child: Text('${i + 1}. ${_preferredCourts[i]}')),
              IconButton(
                tooltip: '提高 ${_preferredCourts[i]} 优先级',
                onPressed: i == 0
                    ? null
                    : () => setState(() {
                          final courts = _preferredCourts;
                          final item = courts.removeAt(i);
                          courts.insert(i - 1, item);
                          _setCourts(courts);
                        }),
                icon: const Icon(Icons.arrow_upward, size: 18),
              ),
              IconButton(
                tooltip: '移除 ${_preferredCourts[i]}',
                onPressed: () => setState(() {
                  final courts = _preferredCourts;
                  courts.removeAt(i);
                  _setCourts(courts);
                }),
                icon: const Icon(Icons.close, size: 18),
              ),
            ]),
          const SizedBox(height: 8),
          DropdownButtonFormField<String>(
            key: const Key('court-fallback-scope'),
            borderRadius: BorderRadius.circular(12),
            initialValue: _fallbackScope,
            isExpanded: true,
            decoration: const InputDecoration(labelText: '可接受的场地范围'),
            items: const [
              DropdownMenuItem(value: 'selected', child: Text('仅限已选场地')),
              DropdownMenuItem(
                  value: 'same_category', child: Text('已选场地及可识别的同类场地')),
              DropdownMenuItem(value: 'any', child: Text('本场馆任意场地')),
            ],
            onChanged: (value) =>
                setState(() => _fallbackScope = value ?? 'any'),
          ),
          if (_fallbackScope == 'same_category')
            const Padding(
                padding: EdgeInsets.only(top: 6),
                child: Text('类别无法可靠识别时只使用已选场地，不猜测室内／室外等类别。',
                    style: TextStyle(fontSize: 12, color: textMuted))),
        ],
        if (_bookingError != null)
          Padding(
              padding: const EdgeInsets.only(top: 10),
              child: Text(_bookingError!,
                  style: const TextStyle(color: dangerColor))),
        const SizedBox(height: 14),
        Container(
          key: const Key('booking-summary'),
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
              color: primarySoft, borderRadius: BorderRadius.circular(10)),
          child: Text(_bookingSummary,
              style: const TextStyle(fontSize: 12.5, height: 1.6)),
        ),
        if (widget.initialRule?.progress != null)
          const Padding(
              padding: EdgeInsets.only(top: 8),
              child: Text('此规则已有订单记录。修改预约目标时请新建规则；暂停、启用不会清空已有进度。',
                  style: TextStyle(fontSize: 12, color: warningColor))),
      ];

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
                                borderRadius: BorderRadius.circular(12),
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
                        if (_venueOptions.isNotEmpty)
                          DropdownButtonFormField<int>(
                            key: const Key('target-venue'),
                            borderRadius: BorderRadius.circular(12),
                            isExpanded: true,
                            initialValue: _venueId,
                            decoration: const InputDecoration(
                              labelText: '目标场馆',
                            ),
                            items: _venueOptions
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
                              final found = _venueOptions.firstWhere(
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
                              _reloadBookingLimit();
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
                                        borderRadius: BorderRadius.circular(12),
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
                                        borderRadius: BorderRadius.circular(12),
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
                                  borderRadius: BorderRadius.circular(12),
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
                                      borderRadius: BorderRadius.circular(12),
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
                        ..._goalSelector(),
                        Text(
                          _fulfillAllTimeSlots
                              ? '必需时段（每个勾选时段都要预约）'
                              : '候选时段（从中选择一个连续方案）',
                          style:
                              const TextStyle(fontSize: 12, color: textMuted),
                        ),
                        const SizedBox(height: 6),
                        if (_loadingSlots) const LinearProgressIndicator(),
                        if (_slotNotice != null ||
                            (widget.loadSlots == null &&
                                widget.loadSchedule == null))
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
                        if (_slotNotice != null &&
                            (widget.loadSlots != null ||
                                widget.loadSchedule != null))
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
                        ..._bookingControls(),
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
                            _loadingSlots ||
                            _loadingLimit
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

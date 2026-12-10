import 'package:flutter/material.dart';

import '../models/venue_models.dart';
import '../models/booking_slots.dart';
import '../services/api_service.dart';
import '../theme/app_theme.dart';
import '../widgets/pay_password_dialog.dart';
import '../widgets/rule_editor_dialog.dart' show defaultTimeSlotPresets;
import '../widgets/slider_captcha_dialog.dart';
import '../widgets/slot_matrix.dart';

class VenuesPage extends StatefulWidget {
  final ApiService api;
  final void Function(Venue venue, String date, List<AreaSlot> selected)?
      onQuickCreateRule;
  final VoidCallback? onBookingCreated;
  final ValueChanged<bool>? onSliderDialogStateChanged;

  const VenuesPage({
    super.key,
    required this.api,
    this.onQuickCreateRule,
    this.onBookingCreated,
    this.onSliderDialogStateChanged,
  });

  @override
  State<VenuesPage> createState() => _VenuesPageState();
}

class _VenuesPageState extends State<VenuesPage> {
  List<Venue> _venues = [];
  Venue? _selectedVenue;
  final Map<int, BookingLimitInfo> _bookingLimits = {};
  BookingLimitInfo get _selectedLimit =>
      _bookingLimits[_selectedVenue?.id] ??
      (_selectedVenue == null
          ? const BookingLimitInfo(venueId: 0)
          : BookingLimitInfo.fromVenue(_selectedVenue!));
  String _selectedDate = _beijingDate(0);
  String _search = '';
  bool _loadingVenues = true;
  bool _loadingSlots = false;
  bool _preparing = false;
  int _slotLoadSeq = 0;
  String? _error;
  String? _notice;
  List<AreaSlot> _slots = [];
  final Map<String, AreaSlot> _selectedSlots = {};
  final Map<int, List<String>> _venueKnownCourts = {};
  final Map<int, double> _venueKnownPrice = {};
  final Map<int, List<String>> _venueKnownTimes = {};
  double _venueListWidth = 280;

  static DateTime _beijingToday() {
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

  static String _beijingDate(int offsetDays) =>
      _formatDate(_beijingToday().add(Duration(days: offsetDays)));

  int get _currentAdvDay {
    final raw = _selectedVenue?.advanceDay ?? 4;
    return (raw <= 0 ? 4 : raw).clamp(1, 14);
  }

  int _dayOffset(String dateStr) {
    final parsed = _parseDate(dateStr);
    if (parsed == null) return 0;
    return parsed.difference(_beijingToday()).inDays;
  }

  bool get _isSelectedDateUnreleased =>
      _dayOffset(_selectedDate) > _currentAdvDay;

  String _estimatedReleaseDate(String targetDateStr, int advDay) {
    final today = _beijingToday();
    final target = _parseDate(targetDateStr);
    if (target == null) return _formatDate(today);
    var rel = target.subtract(Duration(days: advDay));
    if (rel.isBefore(today)) rel = today;
    return _formatDate(rel);
  }

  List<AreaSlot> _buildPreviewTemplateSlots(Venue v, String date) {
    final courts = _venueKnownCourts[v.id]?.isNotEmpty == true
        ? _venueKnownCourts[v.id]!
        : const ['场地1', '场地2', '场地3', '场地4'];
    final price = _venueKnownPrice[v.id] ?? 0;
    final times = _venueKnownTimes[v.id] ?? defaultTimeSlotPresets;
    final out = <AreaSlot>[];
    for (var ti = 0; ti < times.length; ti++) {
      final ts = times[ti];
      for (var ci = 0; ci < courts.length; ci++) {
        out.add(
          AreaSlot(
            areaDetailId: ci + 1,
            areaName: courts[ci],
            stockId: 9000 + ti,
            timeSlot: ts,
            price: price,
            date: date,
            surplus: 1,
            allCount: 1,
          ),
        );
      }
    }
    return out;
  }

  Future<void> _pickFutureDate() async {
    final today = _beijingToday();
    final current = _parseDate(_selectedDate) ?? today;
    final picked = await showDatePicker(
      context: context,
      initialDate: current.isBefore(today)
          ? DateTime(today.year, today.month, today.day)
          : DateTime(current.year, current.month, current.day),
      firstDate: DateTime(today.year, today.month, today.day),
      lastDate: DateTime(
        today.year,
        today.month,
        today.day,
      ).add(const Duration(days: 30)),
      helpText: '选择预约日期（未放号日期可提前挂放号冲刺规则）',
    );
    if (picked == null || !mounted) return;
    final nextDate = _formatDate(picked);
    if (nextDate != _selectedDate) {
      setState(() => _selectedDate = nextDate);
      await _loadSlots();
    }
  }

  @override
  void initState() {
    super.initState();
    _loadVenues();
  }

  Future<void> _loadVenues() async {
    setState(() {
      _loadingVenues = true;
      _error = null;
    });
    try {
      final list = List<Venue>.of(await widget.api.listVenues());
      list.sort((a, b) {
        if (a.favorite != b.favorite) return a.favorite ? -1 : 1;
        return a.id.compareTo(b.id);
      });
      if (!mounted) return;
      setState(() {
        _venues = list;
        _loadingVenues = false;
        if (_selectedVenue == null && list.isNotEmpty) {
          _selectedVenue = list.first;
        } else if (_selectedVenue != null) {
          for (final venue in list) {
            if (venue.id == _selectedVenue!.id) {
              _selectedVenue = venue;
              break;
            }
          }
        }
      });
      if (_selectedVenue != null) {
        await _loadSlots();
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loadingVenues = false;
        _error = e.toString();
      });
    }
  }

  Future<void> _loadSlots() async {
    final v = _selectedVenue;
    if (v == null) return;
    final targetDate = _selectedDate;
    final unreleased = _dayOffset(targetDate) >
        ((v.advanceDay <= 0 ? 4 : v.advanceDay).clamp(1, 14));
    final reqSeq = ++_slotLoadSeq;
    setState(() {
      _loadingSlots = true;
      _error = null;
      _notice = null;
      _selectedSlots.clear();
    });
    try {
      final limitFuture = widget.api
          .fetchBookingLimit(v.id, venueName: v.name)
          .catchError(
              (_) => _bookingLimits[v.id] ?? BookingLimitInfo.fromVenue(v));
      final resp = await widget.api.fetchSlots(v.id, targetDate);
      final limit = await limitFuture;
      if (!mounted || reqSeq != _slotLoadSeq) return;
      if (limit.venueId == v.id) _bookingLimits[v.id] = limit;
      if (resp.slots.isNotEmpty) {
        _venueKnownTimes[v.id] =
            resp.slots.map((s) => s.timeSlot).toSet().toList()..sort();
        final courts = <String>[];
        double samplePrice = 0;
        for (final s in resp.slots) {
          if (s.areaName.trim().isNotEmpty && !courts.contains(s.areaName)) {
            courts.add(s.areaName);
          }
          if (samplePrice <= 0 && s.price > 0) samplePrice = s.price;
        }
        if (courts.isNotEmpty) _venueKnownCourts[v.id] = courts;
        if (samplePrice > 0) _venueKnownPrice[v.id] = samplePrice;
      }
      setState(() {
        if (unreleased && resp.slots.isEmpty) {
          _slots = _buildPreviewTemplateSlots(v, targetDate);
          _notice = resp.notice;
        } else {
          _slots = resp.slots;
          _notice = resp.notice;
        }
        _loadingSlots = false;
      });
    } catch (e) {
      if (!mounted || reqSeq != _slotLoadSeq) return;
      if (unreleased) {
        setState(() {
          _slots = _buildPreviewTemplateSlots(v, targetDate);
          _notice = '场馆查询失败：$e；下方仅为参考预选';
          _error = null;
          _loadingSlots = false;
        });
        return;
      }
      setState(() {
        _loadingSlots = false;
        _error = e.toString();
      });
    }
  }

  Future<void> _toggleFav(Venue v) async {
    try {
      final fav = await widget.api.toggleFavorite(v.id);
      if (!mounted) return;
      setState(() {
        _venues = _venues
            .map((e) => e.id == v.id ? e.copyWith(favorite: fav) : e)
            .toList()
          ..sort((a, b) {
            if (a.favorite != b.favorite) return a.favorite ? -1 : 1;
            return a.id.compareTo(b.id);
          });
      });
    } catch (_) {}
  }

  void _toggleSlot(AreaSlot slot) {
    final knownLimit = _selectedLimit.limit;
    final maxNum = _selectedLimit.submissionLimit;
    setState(() {
      if (_selectedSlots.containsKey(slot.uniqueKey)) {
        _selectedSlots.remove(slot.uniqueKey);
      } else {
        if (!_isSelectedDateUnreleased && _selectedSlots.length >= maxNum) {
          ScaffoldMessenger.of(
            context,
          ).showSnackBar(SnackBar(
              content: Text(knownLimit > 0
                  ? '该场馆单次最多选择 $maxNum 个时段'
                  : '未取得上限，暂按单段提交；多时段需求可转为监控规则')));
          return;
        }
        _selectedSlots[slot.uniqueKey] = slot;
      }
    });
  }

  String? _validateDirectBookingSlots(List<AreaSlot> list) {
    if (list.length <= 1) return null;
    final firstCourt = list.first.areaName.trim();
    for (final s in list.skip(1)) {
      if (s.areaName.trim() != firstCourt) {
        return '交大场馆系统单笔订单仅支持同一场地；如需多场地同时抢或分单预订，请点击「转为监控规则」';
      }
    }
    if (longestConsecutiveRun(list.map((s) => s.timeSlot)) != list.length) {
      return '交大场馆系统单笔订单要求连续时段；非连续多时段需求请点击「转为监控规则」自动分笔预订并付款';
    }
    return null;
  }

  Future<void> _bookNow() async {
    final v = _selectedVenue;
    if (v == null || _selectedSlots.isEmpty || _preparing) return;
    final chosen = _selectedSlots.values.toList();
    final boundaryErr = _validateDirectBookingSlots(chosen);
    if (boundaryErr != null) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(boundaryErr),
          action: widget.onQuickCreateRule != null
              ? SnackBarAction(
                  label: '转为监控规则',
                  onPressed: () =>
                      widget.onQuickCreateRule!(v, _selectedDate, chosen),
                )
              : null,
        ),
      );
      return;
    }
    setState(() => _preparing = true);
    try {
      final pb = await widget.api.prepareBooking(
        v.id,
        v.name,
        _selectedDate,
        _selectedSlots.values.toList(),
      );
      if (!mounted) return;
      setState(() => _preparing = false);
      widget.onSliderDialogStateChanged?.call(true);
      BookingResult? res;
      try {
        res = await showDialog<BookingResult>(
          context: context,
          barrierDismissible: false,
          builder: (_) =>
              SliderCaptchaDialog(api: widget.api, initialPending: pb),
        );
      } finally {
        widget.onSliderDialogStateChanged?.call(false);
      }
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
        final toast = pay == null
            ? '预订成功！订单号 ${res.orderId}'
            : (pay.success
                ? '预订并自动付款成功！订单号 ${res.orderId}'
                : '已生成订单 ${res.orderId}，${pay.message}');
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(toast)));
        widget.onBookingCreated?.call();
        await _loadSlots();
      }
    } catch (e) {
      if (!mounted) return;
      setState(() => _preparing = false);
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  @override
  Widget build(BuildContext context) {
    final filtered = _venues
        .where(
          (v) =>
              _search.isEmpty ||
              v.name.toLowerCase().contains(_search.toLowerCase()) ||
              v.address.toLowerCase().contains(_search.toLowerCase()),
        )
        .toList();
    final advDay = _currentAdvDay;
    final selOffset = _dayOffset(_selectedDate);
    final isUnreleased = selOffset > advDay;
    final estReleaseDate = _estimatedReleaseDate(_selectedDate, advDay);
    final relOffset = _dayOffset(estReleaseDate);
    final relDayTag = relOffset == 0
        ? '今天'
        : relOffset == 1
            ? '明天'
            : relOffset == 2
                ? '后天'
                : _weekdayLabel(_parseDate(estReleaseDate) ?? _beijingToday());
    final selParsed = _parseDate(_selectedDate);
    final selWeekday = selParsed != null ? '（${_weekdayLabel(selParsed)}）' : '';
    final totalPrice = _selectedSlots.values.fold<double>(
      0,
      (sum, s) => sum + s.price,
    );

    return LayoutBuilder(
      builder: (context, constraints) {
        final maxListWidth = (constraints.maxWidth - 480).clamp(200.0, 520.0);
        final listWidth = _venueListWidth.clamp(200.0, maxListWidth);
        return Row(
          children: [
            Container(
              key: const Key('venue-list-pane'),
              width: listWidth,
              decoration: const BoxDecoration(
                border: Border(right: BorderSide(color: borderColor)),
              ),
              child: Material(
                color: surfaceColor,
                child: Column(
                  children: [
                    Padding(
                      padding: const EdgeInsets.all(10),
                      child: TextField(
                        decoration: const InputDecoration(
                          hintText: '搜索场馆...',
                          prefixIcon: Icon(Icons.search_rounded, size: 18),
                        ),
                        onChanged: (v) => setState(() => _search = v.trim()),
                      ),
                    ),
                    Expanded(
                      child: _loadingVenues
                          ? const Center(child: CircularProgressIndicator())
                          : ListView.builder(
                              itemCount: filtered.length,
                              itemBuilder: (ctx, i) {
                                final v = filtered[i];
                                final active = _selectedVenue?.id == v.id;
                                return ListTile(
                                  dense: true,
                                  selected: active,
                                  selectedTileColor: primarySoft,
                                  title: Tooltip(
                                    message: v.name,
                                    child: Text(
                                      v.name,
                                      softWrap: true,
                                      style: TextStyle(
                                        fontSize: 13,
                                        fontWeight: active
                                            ? FontWeight.w700
                                            : FontWeight.w500,
                                      ),
                                    ),
                                  ),
                                  subtitle: v.address.isNotEmpty
                                      ? Text(
                                          v.address,
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                          style: const TextStyle(fontSize: 11),
                                        )
                                      : null,
                                  trailing: IconButton(
                                    icon: Icon(
                                      v.favorite
                                          ? Icons.star_rounded
                                          : Icons.star_border_rounded,
                                      size: 18,
                                      color:
                                          v.favorite ? warningColor : textMuted,
                                    ),
                                    onPressed: () => _toggleFav(v),
                                  ),
                                  onTap: () {
                                    setState(() {
                                      _selectedVenue = v;
                                      if (_dayOffset(_selectedDate) < 0) {
                                        _selectedDate = _beijingDate(0);
                                      }
                                    });
                                    _loadSlots();
                                  },
                                );
                              },
                            ),
                    ),
                  ],
                ),
              ),
            ),
            MouseRegion(
              cursor: SystemMouseCursors.resizeColumn,
              child: GestureDetector(
                key: const Key('venue-list-resize-handle'),
                behavior: HitTestBehavior.opaque,
                onHorizontalDragUpdate: (details) => setState(() {
                  _venueListWidth = (listWidth + details.delta.dx).clamp(
                    200.0,
                    maxListWidth,
                  );
                }),
                onDoubleTap: () => setState(() => _venueListWidth = 280),
                child: Tooltip(
                  message: '拖动调整场馆列表宽度，双击恢复',
                  child: Container(
                    width: 8,
                    color: bgColor,
                    alignment: Alignment.center,
                    child: Container(
                      width: 3,
                      height: 32,
                      decoration: BoxDecoration(
                        color: borderColor,
                        borderRadius: BorderRadius.circular(3),
                      ),
                    ),
                  ),
                ),
              ),
            ),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 14,
                      vertical: 10,
                    ),
                    decoration: const BoxDecoration(
                      color: surfaceColor,
                      border: Border(bottom: BorderSide(color: borderColor)),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: SingleChildScrollView(
                            scrollDirection: Axis.horizontal,
                            child: Row(
                              children: [
                                ...List.generate(advDay + 1, (i) {
                                  final d = _beijingDate(i);
                                  final selected = _selectedDate == d;
                                  return Padding(
                                    padding: const EdgeInsets.only(right: 6),
                                    child: ChoiceChip(
                                      key: Key('released-date-$d'),
                                      label: Text(
                                        i == 0
                                            ? '今天 ${d.substring(5)}'
                                            : d.substring(5),
                                        style: const TextStyle(fontSize: 12),
                                      ),
                                      selected: selected,
                                      onSelected: (_) {
                                        setState(() => _selectedDate = d);
                                        _loadSlots();
                                      },
                                    ),
                                  );
                                }),
                                Container(
                                  width: 1,
                                  height: 20,
                                  margin: const EdgeInsets.symmetric(
                                    horizontal: 6,
                                  ),
                                  color: borderColor,
                                ),
                                ...List.generate(3, (idx) {
                                  final d = _beijingDate(advDay + 1 + idx);
                                  final selected = _selectedDate == d;
                                  return Padding(
                                    padding: const EdgeInsets.only(right: 6),
                                    child: ChoiceChip(
                                      key: Key('unreleased-date-$d'),
                                      avatar: Icon(
                                        Icons.schedule_rounded,
                                        size: 14,
                                        color: selected
                                            ? primaryColor
                                            : warningColor,
                                      ),
                                      label: Text(
                                        '${d.substring(5)} 待放号',
                                        style: TextStyle(
                                          fontSize: 12,
                                          color: selected
                                              ? primaryColor
                                              : warningColor,
                                        ),
                                      ),
                                      selected: selected,
                                      onSelected: (_) {
                                        setState(() => _selectedDate = d);
                                        _loadSlots();
                                      },
                                    ),
                                  );
                                }),
                                if (selOffset > advDay + 3)
                                  Padding(
                                    padding: const EdgeInsets.only(right: 6),
                                    child: ChoiceChip(
                                      key: Key(
                                        'unreleased-date-$_selectedDate',
                                      ),
                                      avatar: const Icon(
                                        Icons.schedule_rounded,
                                        size: 14,
                                        color: primaryColor,
                                      ),
                                      label: Text(
                                        '${_selectedDate.substring(5)} 待放号',
                                        style: const TextStyle(
                                          fontSize: 12,
                                          color: primaryColor,
                                        ),
                                      ),
                                      selected: true,
                                      onSelected: (_) {},
                                    ),
                                  ),
                                ActionChip(
                                  key: const Key('pick-future-date-btn'),
                                  avatar: const Icon(
                                    Icons.calendar_month_rounded,
                                    size: 15,
                                    color: primaryColor,
                                  ),
                                  label: const Text(
                                    '选更远日期',
                                    style: TextStyle(fontSize: 12),
                                  ),
                                  onPressed: _pickFutureDate,
                                ),
                              ],
                            ),
                          ),
                        ),
                        IconButton(
                          tooltip: '刷新余量',
                          onPressed: _loadingSlots ? null : _loadSlots,
                          icon: const Icon(Icons.refresh_rounded, size: 18),
                        ),
                      ],
                    ),
                  ),
                  if (_selectedVenue != null)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(14, 8, 14, 0),
                      child: Text(
                        [
                          _selectedLimit.description,
                          _selectedLimit.provenance,
                          _selectedLimit.notice,
                        ].where((text) => text.isNotEmpty).join('\n'),
                        style: const TextStyle(fontSize: 12, color: textMuted),
                      ),
                    ),
                  if (isUnreleased)
                    Container(
                      key: const Key('unreleased-date-banner'),
                      margin: const EdgeInsets.fromLTRB(12, 10, 12, 0),
                      padding: const EdgeInsets.symmetric(
                        horizontal: 14,
                        vertical: 10,
                      ),
                      decoration: BoxDecoration(
                        color: const Color(0xFFFFFBEB),
                        borderRadius: BorderRadius.circular(8),
                        border: Border.all(
                          color: warningColor.withValues(alpha: 0.45),
                        ),
                      ),
                      child: Row(
                        children: [
                          const Icon(
                            Icons.bolt_rounded,
                            color: warningColor,
                            size: 20,
                          ),
                          const SizedBox(width: 10),
                          Expanded(
                            child: Text(
                              '$_selectedDate$selWeekday 尚未到放号时间：本场馆提前 $advDay 天放号，预计将于 $estReleaseDate（$relDayTag）放号。您可在下方直接点选期望的时段与场地，点击右下角「预约放号冲刺」提前挂好准点抢场任务！',
                              style: const TextStyle(
                                fontSize: 12.5,
                                color: Color(0xFF78350F),
                                fontWeight: FontWeight.w500,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  Expanded(
                    child: _loadingSlots
                        ? const Center(child: CircularProgressIndicator())
                        : _error != null
                            ? Center(
                                child: Column(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    Text(
                                      _error!,
                                      style:
                                          const TextStyle(color: dangerColor),
                                    ),
                                    const SizedBox(height: 8),
                                    TextButton(
                                      onPressed: _selectedVenue == null
                                          ? _loadVenues
                                          : _loadSlots,
                                      child: const Text('重试'),
                                    ),
                                  ],
                                ),
                              )
                            : _notice != null
                                ? Center(
                                    child: Text(
                                      _notice!,
                                      style:
                                          const TextStyle(color: warningColor),
                                    ),
                                  )
                                : SlotMatrix(
                                    slots: _slots,
                                    selectedKeys: _selectedSlots.keys.toSet(),
                                    onToggleSlot: _toggleSlot,
                                    preselectMode: isUnreleased,
                                  ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 16,
                      vertical: 10,
                    ),
                    decoration: const BoxDecoration(
                      color: surfaceColor,
                      border: Border(top: BorderSide(color: borderColor)),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(
                            isUnreleased
                                ? (_selectedSlots.isEmpty
                                    ? '当前日期尚未放号：可在上方预选想抢的时段/场地，或直接点击右侧按钮预约准点放号冲刺'
                                    : '已预选 ${_selectedSlots.length} 个期望时段/场地 · 将自动配置 $estReleaseDate（$relDayTag）准点放号冲刺')
                                : (_selectedSlots.isEmpty
                                    ? '点击绿色时段多选；按场馆实际时段和单次预约上限合并提交'
                                    : '已选 ${_selectedSlots.length} 个时段 · 合计 ¥${totalPrice.toStringAsFixed(0)}'),
                            style: const TextStyle(
                              fontSize: 13,
                              color: textMuted,
                            ),
                          ),
                        ),
                        if (isUnreleased) ...[
                          if (_selectedVenue != null &&
                              widget.onQuickCreateRule != null)
                            FilledButton.icon(
                              key: const Key('schedule-sprint-btn'),
                              onPressed: () => widget.onQuickCreateRule!(
                                _selectedVenue!,
                                _selectedDate,
                                _selectedSlots.values.toList(),
                              ),
                              icon: const Icon(Icons.bolt_rounded, size: 17),
                              label: Text(
                                _selectedSlots.isEmpty
                                    ? '预约放号冲刺（预计 ${estReleaseDate.substring(5)} 放号）'
                                    : '预约放号冲刺（已预选 ${_selectedSlots.length} 项 · ${estReleaseDate.substring(5)} 放号）',
                              ),
                            ),
                        ] else ...[
                          if (_selectedVenue != null &&
                              widget.onQuickCreateRule != null)
                            OutlinedButton.icon(
                              onPressed: () => widget.onQuickCreateRule!(
                                _selectedVenue!,
                                _selectedDate,
                                _selectedSlots.values.toList(),
                              ),
                              icon: const Icon(Icons.radar_rounded, size: 16),
                              label: const Text('转为监控规则'),
                            ),
                          const SizedBox(width: 10),
                          FilledButton(
                            onPressed: (_selectedSlots.isEmpty || _preparing)
                                ? null
                                : _bookNow,
                            child: Text(
                              _preparing
                                  ? '拉取滑块中...'
                                  : _selectedSlots.isEmpty
                                      ? '立即预订'
                                      : '立即预订（${_selectedSlots.length}个时段 · ¥${totalPrice.toStringAsFixed(0)}）',
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ],
        );
      },
    );
  }
}

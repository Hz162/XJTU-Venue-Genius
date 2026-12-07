import 'package:flutter/material.dart';

import '../models/venue_models.dart';
import '../theme/app_theme.dart';

class SlotMatrix extends StatelessWidget {
  final List<AreaSlot> slots;
  final Set<String> selectedKeys;
  final void Function(AreaSlot slot) onToggleSlot;
  final DateTime? nowBeijingOverride;
  final bool preselectMode;

  const SlotMatrix({
    super.key,
    required this.slots,
    required this.selectedKeys,
    required this.onToggleSlot,
    this.nowBeijingOverride,
    this.preselectMode = false,
  });

  static bool isSlotEnded(AreaSlot slot, DateTime nowBeijing) {
    final dateParts = slot.date.split('-');
    if (dateParts.length != 3) return false;
    final y = int.tryParse(dateParts[0]);
    final m = int.tryParse(dateParts[1]);
    final d = int.tryParse(dateParts[2]);
    if (y == null || m == null || d == null) return false;

    final slotDay = DateTime.utc(y, m, d);
    final today = DateTime.utc(nowBeijing.year, nowBeijing.month, nowBeijing.day);
    if (slotDay.isBefore(today)) return true;
    if (slotDay.isAfter(today)) return false;

    final range = slot.timeSlot.split('-');
    if (range.length < 2) return false;
    final hm = range[1].trim().split(':');
    if (hm.length < 2) return false;
    final endH = int.tryParse(hm[0].trim());
    final minStr = hm[1].trim();
    final endM = int.tryParse(minStr.length > 2 ? minStr.substring(0, 2) : minStr);
    if (endH == null || endM == null) return false;
    return endH * 60 + endM <= nowBeijing.hour * 60 + nowBeijing.minute;
  }

  DateTime get _nowBeijing =>
      nowBeijingOverride ?? DateTime.now().toUtc().add(const Duration(hours: 8));

  bool get _isCourtless =>
      slots.isNotEmpty &&
      slots.every((s) => s.areaName.trim().isEmpty || s.areaName == '预订');

  @override
  Widget build(BuildContext context) {
    if (slots.isEmpty) {
      return const Center(
        child: Text('当天暂无开放时段', style: TextStyle(color: textMuted)),
      );
    }

    final nowBJ = _nowBeijing;
    final times = <String>[];
    final courts = <String>[];
    final grid = <String, AreaSlot>{};

    for (final s in slots) {
      if (!times.contains(s.timeSlot)) times.add(s.timeSlot);
      if (!courts.contains(s.areaName)) courts.add(s.areaName);
      grid['${s.timeSlot}|${s.areaName}'] = s;
    }

    if (_isCourtless) {
      return ListView.separated(
        padding: const EdgeInsets.all(12),
        itemCount: slots.length,
        separatorBuilder: (_, __) => const SizedBox(height: 8),
        itemBuilder: (context, idx) {
          final slot = slots[idx];
          final ended = isSlotEnded(slot, nowBJ);
          final selected = selectedKeys.contains(slot.uniqueKey);
          return _SlotCellCard(
            slot: slot,
            ended: ended,
            selected: selected,
            showTimeLabel: true,
            preselectMode: preselectMode,
            onTap: (!ended && (preselectMode || slot.isAvailable))
                ? () => onToggleSlot(slot)
                : null,
          );
        },
      );
    }

    return SingleChildScrollView(
      scrollDirection: Axis.vertical,
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.all(12),
        child: DataTable(
          headingRowHeight: 40,
          dataRowMinHeight: 48,
          dataRowMaxHeight: 54,
          columnSpacing: 10,
          horizontalMargin: 12,
          border: TableBorder.all(color: borderColor, width: 0.8),
          columns: [
            const DataColumn(
              label: Text('时段', style: TextStyle(fontWeight: FontWeight.w700)),
            ),
            ...courts.map((c) => DataColumn(
                  label: Text(c,
                      style: const TextStyle(fontWeight: FontWeight.w700)),
                )),
          ],
          rows: times.map((ts) {
            return DataRow(
              cells: [
                DataCell(Text(
                  ts,
                  style: const TextStyle(
                      fontSize: 12, fontWeight: FontWeight.w600),
                )),
                ...courts.map((c) {
                  final slot = grid['$ts|$c'];
                  if (slot == null) {
                    return const DataCell(Center(
                        child: Text('—', style: TextStyle(color: textMuted))));
                  }
                  final ended = isSlotEnded(slot, nowBJ);
                  final selected = selectedKeys.contains(slot.uniqueKey);
                  return DataCell(
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 4),
                      child: _SlotCellCard(
                        slot: slot,
                        ended: ended,
                        selected: selected,
                        showTimeLabel: false,
                        preselectMode: preselectMode,
                        onTap: (!ended && (preselectMode || slot.isAvailable))
                            ? () => onToggleSlot(slot)
                            : null,
                      ),
                    ),
                  );
                }),
              ],
            );
          }).toList(),
        ),
      ),
    );
  }
}

class _SlotCellCard extends StatelessWidget {
  final AreaSlot slot;
  final bool ended;
  final bool selected;
  final bool showTimeLabel;
  final bool preselectMode;
  final VoidCallback? onTap;

  const _SlotCellCard({
    required this.slot,
    required this.ended,
    required this.selected,
    required this.showTimeLabel,
    this.preselectMode = false,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    final canPreselect = preselectMode && !ended;
    final avail = !ended && (preselectMode || slot.isAvailable);
    final bg = !avail
        ? const Color(0xFFF8FAFC)
        : selected
            ? primaryColor
            : canPreselect
                ? const Color(0xFFFFFBEB)
                : primarySoft;
    final fg = !avail
        ? textMuted
        : selected
            ? Colors.white
            : canPreselect
                ? warningColor
                : primaryColor;
    final unavailableText = ended ? '已结束' : '已满';
    final cellLabel = canPreselect
        ? (selected
            ? (slot.price > 0
                ? '已预选 ¥${slot.price.toStringAsFixed(0)}'
                : '已预选')
            : (slot.price > 0
                ? '预选 ¥${slot.price.toStringAsFixed(0)}'
                : '可预选'))
        : (avail ? '¥${slot.price.toStringAsFixed(0)}' : unavailableText);

    return InkWell(
      key: Key('slot-${slot.uniqueKey}'),
      onTap: onTap,
      borderRadius: BorderRadius.circular(6),
      child: Container(
        constraints: const BoxConstraints(minWidth: 74, minHeight: 36),
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
        decoration: BoxDecoration(
          color: bg,
          borderRadius: BorderRadius.circular(6),
          border: Border.all(
            color: !avail
                ? borderColor
                : selected
                    ? primaryColor
                    : canPreselect
                        ? warningColor.withValues(alpha: 0.45)
                        : primaryColor.withValues(alpha: 0.35),
          ),
        ),
        child: showTimeLabel
            ? Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(slot.timeSlot,
                      style:
                          TextStyle(fontWeight: FontWeight.w600, color: fg)),
                  Text(
                    canPreselect
                        ? (selected ? '已预选（待放号冲刺）' : '待放号可预选')
                        : (avail
                            ? '余 ${slot.surplus} · ¥${slot.price.toStringAsFixed(0)}'
                            : unavailableText),
                    style: TextStyle(fontSize: 12, color: fg),
                  ),
                ],
              )
            : Center(
                child: Text(
                  cellLabel,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: avail ? FontWeight.w600 : FontWeight.w400,
                    color: fg,
                  ),
                ),
              ),
      ),
    );
  }
}

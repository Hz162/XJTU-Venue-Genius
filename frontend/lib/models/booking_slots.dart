// A booking unit is an actual venue time slot, not necessarily one hour.
(int, int)? parseSlotMinutes(String value) {
  final match = RegExp(
    r'^\s*(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})\s*$',
  ).firstMatch(value);
  if (match == null) return null;
  final sh = int.parse(match[1]!);
  final sm = int.parse(match[2]!);
  final eh = int.parse(match[3]!);
  final em = int.parse(match[4]!);
  if (sh > 23 || eh > 24 || sm > 59 || em > 59 || (eh == 24 && em != 0)) {
    return null;
  }
  final start = sh * 60 + sm;
  final end = eh * 60 + em;
  return end > start ? (start, end) : null;
}

String normalizedSlotKey(String value) {
  final range = parseSlotMinutes(value);
  if (range == null) return value.trim();
  final start = range.$1 % 60 == 1 ? range.$1 - 1 : range.$1;
  return '$start-${range.$2}';
}

List<String> reconcileTimeSlots(List<String> selected, List<String> actual) {
  final labels = {for (final slot in actual) normalizedSlotKey(slot): slot};
  return {
    for (final slot in selected) labels[normalizedSlotKey(slot)] ?? slot,
  }.toList();
}

int longestConsecutiveRun(Iterable<String> slots) {
  final ranges = slots
      .toSet()
      .map(parseSlotMinutes)
      .whereType<(int, int)>()
      .toList()
    ..sort((a, b) => a.$1.compareTo(b.$1));
  final lengths = List.filled(ranges.length, 1);
  var longest = 0;
  for (var i = 0; i < ranges.length; i++) {
    for (var j = 0; j < i; j++) {
      final gap = ranges[i].$1 - ranges[j].$2;
      if (gap >= 0 && gap <= 1 && lengths[j] + 1 > lengths[i]) {
        lengths[i] = lengths[j] + 1;
      }
    }
    if (lengths[i] > longest) longest = lengths[i];
  }
  return longest;
}

import 'package:flutter_test/flutter_test.dart';
import 'package:xjtu_venue_genius/models/booking_slots.dart';

void main() {
  test('uses real half-hour and multi-hour slot boundaries', () {
    expect(
      longestConsecutiveRun(['18:00-18:30', '18:30-19:00', '19:01-20:00']),
      3,
    );
    expect(
      longestConsecutiveRun(['08:00-10:00', '10:01-12:00', '14:00-16:00']),
      2,
    );
    expect(longestConsecutiveRun(['18:00-18:30', '18:45-19:00']), 1);
    expect(longestConsecutiveRun(['bad', '24:30-25:00']), 0);
  });

  test(
    'maps legacy hour presets to actual venue labels without duplicates',
    () {
      expect(
        reconcileTimeSlots(
          ['18:00-19:00', '18:01-19:00', '19:00-20:00'],
          ['18:01-19:00', '19:01-20:00'],
        ),
        ['18:01-19:00', '19:01-20:00'],
      );
      expect(reconcileTimeSlots(['18:00-19:00'], ['18:00-18:30']), [
        '18:00-19:00',
      ]);
    },
  );
}

import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';

import 'package:xjtu_venue_genius/services/slider_solver.dart';

typedef PixelFn = List<int> Function(int x, int y);

Uint8List makePng(int width, int height, PixelFn pixel) {
  final raw = BytesBuilder();
  for (var y = 0; y < height; y++) {
    raw.addByte(0);
    for (var x = 0; x < width; x++) {
      raw.add(pixel(x, y));
    }
  }
  final idat = zlib.encode(raw.toBytes());

  final out = BytesBuilder();
  out.add([137, 80, 78, 71, 13, 10, 26, 10]);
  void writeChunk(String type, List<int> data) {
    final len = ByteData(4)..setUint32(0, data.length);
    out.add(len.buffer.asUint8List());
    final typeBytes = ascii.encode(type);
    out.add(typeBytes);
    out.add(data);
    final crcBuf = ByteData(4)..setUint32(0, _crc32([...typeBytes, ...data]));
    out.add(crcBuf.buffer.asUint8List());
  }

  final ihdr = ByteData(13)
    ..setUint32(0, width)
    ..setUint32(4, height)
    ..setUint8(8, 8)
    ..setUint8(9, 6)
    ..setUint8(10, 0)
    ..setUint8(11, 0)
    ..setUint8(12, 0);
  writeChunk('IHDR', ihdr.buffer.asUint8List());
  writeChunk('IDAT', idat);
  writeChunk('IEND', const []);
  return out.toBytes();
}

int _crc32(List<int> bytes) {
  var crc = 0xFFFFFFFF;
  for (final b in bytes) {
    crc ^= b;
    for (var i = 0; i < 8; i++) {
      crc = (crc & 1) != 0 ? (crc >> 1) ^ 0xEDB88320 : (crc >> 1);
    }
  }
  return crc ^ 0xFFFFFFFF;
}

const _bgW = 520;
const _bgH = 300;

List<int> _gradient(int x, int y) => [
      45 + (x * 140) ~/ _bgW,
      95 + (y * 110) ~/ _bgH,
      165 + ((x + y) * 70) ~/ (_bgW + _bgH),
      255,
    ];

Uint8List _bgWithNotch(int? notchLeft) => makePng(_bgW, _bgH, (x, y) {
      if (notchLeft != null &&
          x >= notchLeft &&
          x <= notchLeft + 84 &&
          y >= 95 &&
          y <= 179) {
        return const [25, 35, 55, 255];
      }
      return _gradient(x, y);
    });

void main() {
  group('solveNotchTarget260', () {
    testWidgets('finds notch on the left side', (tester) async {
      final png = _bgWithNotch(120);
      final result = await tester.runAsync(() => solveNotchTarget260(png));
      expect(result, 120 * 260 ~/ 520);
      expect(result, 60);
    });

    testWidgets('finds notch on the right side', (tester) async {
      final png = _bgWithNotch(390);
      final result = await tester.runAsync(() => solveNotchTarget260(png));
      expect(result, 195);
    });

    testWidgets('returns null when there is no notch', (tester) async {
      final png = _bgWithNotch(null);
      final result = await tester.runAsync(() => solveNotchTarget260(png));
      expect(result, isNull);
    });

    testWidgets('returns null for undecodable bytes', (tester) async {
      final result = await tester.runAsync(
          () => solveNotchTarget260(Uint8List.fromList([1, 2, 3, 4])));
      expect(result, isNull);
    });

    testWidgets(
        'solves light jigsaw notch over dark-cluttered background and subtracts opaque slider margin tx',
        (tester) async {
      const bw = 590, bh = 360;
      const sw = 110, sh = 360;
      const tx = 13, ty = 140, tw = 80, th = 80;
      const notchX = 343; // true slider shift dx = 343 - 13 = 330 -> 145 in 260-space

      bool inJigsaw(int lx, int ly) {
        if (lx < 0 || lx >= tw || ly < 0 || ly >= th) return false;
        final dx = lx.toDouble();
        final dy = (ly - th ~/ 2).toDouble();
        if (dx * dx + dy * dy < 144.0) return false;
        return true;
      }

      List<int> basePhoto(int x, int y) {
        // Dark region on left (x < 100) that would fool v1 dark-column into returning 0
        if (x < 100) return const [20, 25, 40, 255];
        final r = 90 + ((x * 13 + y * 7) % 110);
        final g = 110 + ((x * 5 + y * 19) % 100);
        final b = 130 + ((x * 11 + y * 3) % 90);
        return [r, g, b, 255];
      }

      final bgPng = makePng(bw, bh, (x, y) {
        final base = basePhoto(x, y);
        if (inJigsaw(x - notchX, y - ty)) {
          // Light semi-transparent mask on notch
          return [
            (base[0] + 235) ~/ 2,
            (base[1] + 240) ~/ 2,
            (base[2] + 245) ~/ 2,
            255,
          ];
        }
        return base;
      });

      final slPng = makePng(sw, sh, (x, y) {
        final lx = x - tx;
        final ly = y - ty;
        if (inJigsaw(lx, ly)) {
          final orig = basePhoto(notchX + lx, ty + ly);
          return [orig[0], orig[1], orig[2], 255];
        }
        // Faint drop shadow at x=2..12 that must NOT count as piece body margin
        if (x >= 2 && x < tx && y >= ty && y < ty + th) {
          return const [0, 0, 0, 45];
        }
        return const [0, 0, 0, 0];
      });

      final result = await tester.runAsync(
        () => solveNotchTarget260(bgPng, slBytes: slPng, bgWidth: bw),
      );
      final expected = ((notchX - tx) * 260 / bw).round(); // 145
      expect(result, isNotNull);
      expect(result!, inInclusiveRange(expected - 2, expected + 2));
    });

    testWidgets(
        'v3 solver defeats identical-shape decoy notch and arbitrary circle/diamond cutouts via RGB boundary seam continuity',
        (tester) async {
      const bw = 590, bh = 360, sw = 110, sh = 360;
      const tx = 12, ty = 130, tw = 80, th = 80;
      const decoyX = 170;
      const trueX = 418;

      bool inDiamond(int lx, int ly) {
        final dx = (lx - tw / 2).abs();
        final dy = (ly - th / 2).abs();
        return dx + dy <= tw / 2 - 2;
      }

      List<int> richPhoto(int x, int y) => [
            40 + (x * 170) ~/ bw + ((x * 7 + y * 13) % 35),
            190 - (x * 120) ~/ bw + ((x * 11 + y * 5) % 30),
            70 + (y * 140) ~/ bh + ((x * 3 + y * 17) % 35),
            255,
          ];

      final bgPng = makePng(bw, bh, (x, y) {
        final p = richPhoto(x, y);
        if (inDiamond(x - trueX, y - ty)) {
          return [(p[0] + 235) ~/ 2, (p[1] + 235) ~/ 2, (p[2] + 240) ~/ 2, 255];
        }
        if (inDiamond(x - decoyX, y - ty)) {
          // Stronger-contrast decoy of the exact same diamond shape on the same Y row!
          return [
            (p[0] * 2 + 750) ~/ 5,
            (p[1] * 2 + 750) ~/ 5,
            (p[2] * 2 + 765) ~/ 5,
            255,
          ];
        }
        return p;
      });

      final slPng = makePng(sw, sh, (x, y) {
        final lx = x - tx;
        final ly = y - ty;
        if (inDiamond(lx, ly)) {
          final onRim = !inDiamond(lx - 1, ly) ||
              !inDiamond(lx + 1, ly) ||
              !inDiamond(lx, ly - 1) ||
              !inDiamond(lx, ly + 1);
          if (onRim) return const [250, 250, 255, 255];
          return richPhoto(trueX + lx, ty + ly);
        }
        return const [0, 0, 0, 0];
      });

      final result = await tester.runAsync(
        () => solveNotchTarget260(bgPng, slBytes: slPng, bgWidth: bw),
      );
      final expected = ((trueX - tx) * 260 / bw).round();
      expect(result, isNotNull);
      expect(result!, inInclusiveRange(expected - 2, expected + 2));
    });

    testWidgets('detects 100% of real server captcha corpus when present',
        (tester) async {
      final dir = Directory('../backend/.captchatest/real-images');
      if (!dir.existsSync()) {
        return;
      }
      final result = await tester.runAsync(() async {
        var total = 0;
        var solved = 0;
        for (var i = 1; i <= 40; i++) {
          final idx = i.toString().padLeft(3, '0');
          final bgFile = File('${dir.path}/$idx-bg.png');
          final slFile = File('${dir.path}/$idx-sl.png');
          if (!bgFile.existsSync() || !slFile.existsSync()) continue;
          total++;
          final bgBytes = await bgFile.readAsBytes();
          final slBytes = await slFile.readAsBytes();
          final x = await solveNotchTarget260(bgBytes, slBytes: slBytes);
          if (x != null && x > 0 && x < 255) {
            solved++;
          }
        }
        return [solved, total];
      });
      expect(result, isNotNull);
      expect(result![1], greaterThan(0));
      expect(result[0], equals(result[1]));
    });
  });

  group('generateTrack', () {
    for (final seed in [1, 7, 42, 2026]) {
      test('produces a valid down/move/up track (seed $seed)', () {
        final track = generateTrack(137, seed: seed);
        expect(track.length, greaterThan(2));
        expect(track.first.type, 'down');
        expect(track.first.x, 0);
        expect(track.last.type, 'up');
        expect(track.last.x, 137);
        for (final p in track.sublist(1, track.length - 1)) {
          expect(p.type, 'move');
        }
        for (var i = 1; i < track.length; i++) {
          expect(track[i].t, greaterThanOrEqualTo(track[i - 1].t));
        }
        final duration = track.last.t - track.first.t;
        expect(duration, inInclusiveRange(160, 280));
      });
    }

    test('honours explicit viewDelayMs and durationMs', () {
      final track =
          generateTrack(60, viewDelayMs: 900, durationMs: 450, seed: 3);
      expect(track.first.t, 900);
      expect(track.last.t, 900 + 450);
    });

    test('is reproducible for the same seed', () {
      final a = generateTrack(195, seed: 99);
      final b = generateTrack(195, seed: 99);
      expect(a.map((p) => p.toJson()).toList(),
          b.map((p) => p.toJson()).toList());
    });
  });

  group('buildSliderResult', () {
    test('maps fields like SliderTrackRecorder.finish()', () {
      final track = generateTrack(100, seed: 5);
      final res = buildSliderResult(track, serverSliderHeight: 52);
      expect(res.bgImageWidth, 260);
      expect(res.bgImageHeight, 0);
      expect(res.sliderImageWidth, 0);
      expect(res.sliderImageHeight, 52);
      expect(res.trackList.length, track.length);
      expect(() => res.trackList.add(track.first), throwsUnsupportedError);
      final start = DateTime.parse(res.startSlidingTime);
      final end = DateTime.parse(res.entSlidingTime);
      expect(start.isUtc, isTrue);
      expect(end.isUtc, isTrue);
      expect(end.difference(start).inMilliseconds,
          track.last.t - track.first.t);
    });
  });
}

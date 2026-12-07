import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:xjtu_venue_genius/models/rule_models.dart';
import 'package:xjtu_venue_genius/models/venue_models.dart';
import 'package:xjtu_venue_genius/services/api_service.dart';
import 'package:xjtu_venue_genius/widgets/slider_captcha_dialog.dart';

String makePngDataUri(int width, int height) {
  final raw = BytesBuilder();
  for (var y = 0; y < height; y++) {
    raw.addByte(0);
    for (var x = 0; x < width; x++) {
      raw.add([60, 120, 200, 255]);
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
    final crc = _crc32([...typeBytes, ...data]);
    final crcBuf = ByteData(4)..setUint32(0, crc);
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

  return 'data:image/png;base64,${base64Encode(out.toBytes())}';
}

String makePixelPngDataUri(
    int width, int height, List<int> Function(int x, int y) pixel) {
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
  return 'data:image/png;base64,${base64Encode(out.toBytes())}';
}

String notchBgDataUri(int? notchLeft) => makePixelPngDataUri(260, 150, (x, y) {
      if (notchLeft != null &&
          x >= notchLeft &&
          x < notchLeft + 42 &&
          y >= 50 &&
          y < 92) {
        return const [25, 35, 55, 255];
      }
      return [80 + x ~/ 4, 130 + y ~/ 5, 200, 255];
    });

PendingBooking autoSolvePending(String bgDataUri) {
  final base = samplePending();
  return PendingBooking(
    pendingId: base.pendingId,
    source: base.source,
    ruleId: base.ruleId,
    ruleName: base.ruleName,
    venueId: base.venueId,
    venueName: base.venueName,
    date: base.date,
    slots: base.slots,
    totalPrice: base.totalPrice,
    captcha: CaptchaData(
      id: 'cap-auto',
      backgroundImage: bgDataUri,
      sliderImage: makePngDataUri(42, 150),
      bgWidth: 260,
      bgHeight: 150,
      sliderWidth: 42,
      sliderHeight: 150,
    ),
    backupCount: base.backupCount,
    expiresAt: base.expiresAt,
  );
}

MockClient gateClient({
  required bool autoSolve,
  void Function(Map<String, dynamic> payload)? onSubmit,
  Completer<void>? submitGate,
  bool failRefresh = false,
}) {
  return MockClient((req) async {
    if (failRefresh && req.url.path == '/api/booking/pend-1/refresh-captcha') {
      return http.Response(jsonEncode({'error': '刷新失败'}), 500,
          headers: {'content-type': 'application/json; charset=utf-8'});
    }
    if (req.url.path == '/api/health') {
      return http.Response(jsonEncode({'ok': true, 'mock': true}), 200);
    }
    if (req.url.path == '/api/settings') {
      return http.Response(
          jsonEncode(AppSettings(autoSolveCaptcha: autoSolve).toJson()), 200);
    }
    if (req.url.path == '/api/booking/pend-1/submit') {
      onSubmit?.call(jsonDecode(req.body) as Map<String, dynamic>);
      if (submitGate != null) await submitGate.future;
      return http.Response(
        jsonEncode({
          'result': {
            'success': true,
            'orderId': 'ORD-AUTO',
            'price': 40,
            'message': '预订成功',
          },
        }),
        200,
        headers: {'content-type': 'application/json; charset=utf-8'},
      );
    }
    return http.Response('{}', 200);
  });
}

Future<bool Function()> openDialog(
    WidgetTester tester, ApiService api, PendingBooking pending) async {
  var closed = false;
  await tester.pumpWidget(MaterialApp(
    home: Builder(
      builder: (context) => Scaffold(
        body: ElevatedButton(
          onPressed: () async {
            await showDialog<void>(
              context: context,
              builder: (_) =>
                  SliderCaptchaDialog(api: api, initialPending: pending),
            );
            closed = true;
          },
          child: const Text('open'),
        ),
      ),
    ),
  ));
  await tester.tap(find.text('open'));
  await tester.pump();
  return () => closed;
}

Future<void> settleWithRealAsync(WidgetTester tester) async {
  for (var i = 0; i < 5; i++) {
    await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 50)));
    await tester.pump(const Duration(milliseconds: 100));
  }
}

double thumbLeft(WidgetTester tester) {
  final positioned = tester.widget<Positioned>(find
      .ancestor(
          of: find.byKey(const Key('slider-thumb')),
          matching: find.byType(Positioned))
      .first);
  return positioned.left!;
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

PendingBooking samplePending({
  String pendingId = 'pend-1',
  String source = 'engine',
  String captchaId = 'cap-1',
  int bgW = 0,
  int bgH = 0,
  int slW = 0,
  int slH = 0,
  int backupCount = 1,
  DateTime? expiresAt,
}) {
  return PendingBooking(
    pendingId: pendingId,
    source: source,
    ruleId: source == 'engine' ? 'r1' : '',
    ruleName: source == 'engine' ? '思源晚间羽毛球' : '',
    venueId: 101,
    venueName: '思源羽毛球馆',
    date: '2026-12-05',
    slots: const [
      AreaSlot(
        areaDetailId: 1,
        areaName: '3号场',
        stockId: 10,
        timeSlot: '18:00-19:00',
        price: 20,
        date: '2026-12-05',
        surplus: 1,
      ),
      AreaSlot(
        areaDetailId: 2,
        areaName: '3号场',
        stockId: 11,
        timeSlot: '19:00-20:00',
        price: 20,
        date: '2026-12-05',
        surplus: 1,
      ),
    ],
    totalPrice: 40,
    captcha: CaptchaData(
      id: captchaId,
      backgroundImage: makePngDataUri(52, 30),
      sliderImage: makePngDataUri(10, 30),
      bgWidth: bgW,
      bgHeight: bgH,
      sliderWidth: slW,
      sliderHeight: slH,
    ),
    backupCount: backupCount,
    expiresAt: expiresAt ?? DateTime.now().add(const Duration(seconds: 90)),
  );
}

void main() {
  testWidgets(
      'zero server dimensions fall back to decoded bitmap and submit valid 260-based SliderResult',
      (tester) async {
    Map<String, dynamic>? submittedPayload;
    final client = MockClient((req) async {
      if (req.url.path == '/api/booking/pend-1/submit') {
        submittedPayload = jsonDecode(req.body) as Map<String, dynamic>;
        return http.Response(
          jsonEncode({
            'result': {
              'success': true,
              'orderId': 'ORD-99',
              'price': 40,
              'message': '预订成功',
            },
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: SliderCaptchaDialog(
          api: ApiService('http://127.0.0.1:18722', client: client),
          initialPending: samplePending(bgW: 0, bgH: 0, slW: 0, slH: 0),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    final thumb = find.byKey(const Key('slider-thumb'));
    expect(thumb, findsOneWidget);
    await tester.drag(thumb, const Offset(110, 4));
    await tester.pumpAndSettle();

    expect(submittedPayload, isNotNull);
    expect(submittedPayload!['bgImageWidth'], 260);
    expect(submittedPayload!['sliderImageHeight'], 150);
    expect(submittedPayload!.containsKey('entSlidingTime'), isTrue);
    final tracks = submittedPayload!['trackList'] as List;
    expect(tracks.first['type'], 'down');
    expect(tracks.last['type'], 'up');
  });

  testWidgets('account_block error displays raw server message without looping',
      (tester) async {
    final client = MockClient((req) async {
      if (req.url.path == '/api/booking/pend-1/submit') {
        return http.Response(
          jsonEncode({
            'result': {
              'success': false,
              'message': '您有未支付订单，请先支付',
              'errorKind': 'account_block',
            },
            'enginePaused': true,
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: SliderCaptchaDialog(
          api: ApiService('http://127.0.0.1:18722', client: client),
          initialPending: samplePending(),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    await tester.drag(find.byKey(const Key('slider-thumb')), const Offset(80, 0));
    await tester.pumpAndSettle();

    expect(find.textContaining('您有未支付订单'), findsOneWidget);
    expect(find.byKey(const Key('slider-thumb')), findsNothing);
  });

  testWidgets('unknown error offers try-backup and pause-monitor buttons',
      (tester) async {
    final client = MockClient((req) async {
      if (req.url.path == '/api/booking/pend-1/submit') {
        return http.Response(
          jsonEncode({
            'result': {
              'success': false,
              'message': '系统繁忙，请稍后再试',
              'errorKind': 'unknown',
            },
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: SliderCaptchaDialog(
          api: ApiService('http://127.0.0.1:18722', client: client),
          initialPending: samplePending(backupCount: 2),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    await tester.drag(find.byKey(const Key('slider-thumb')), const Offset(80, 0));
    await tester.pumpAndSettle();

    expect(find.textContaining('系统繁忙'), findsOneWidget);
    expect(find.text('尝试下一个备选'), findsOneWidget);
    expect(find.text('暂停监控'), findsOneWidget);
  });

  testWidgets('refresh button updates captcha and drops stale submissions',
      (tester) async {
    var refreshed = false;
    final client = MockClient((req) async {
      if (req.url.path == '/api/booking/pend-1/refresh-captcha') {
        refreshed = true;
        final next = samplePending(captchaId: 'cap-2', bgW: 52, bgH: 30, slW: 10, slH: 30);
        return http.Response(
          jsonEncode({
            'pendingId': next.pendingId,
            'source': next.source,
            'venueId': next.venueId,
            'venueName': next.venueName,
            'date': next.date,
            'slots': next.slots.map((e) => e.toJson()).toList(),
            'totalPrice': next.totalPrice,
            'captcha': {
              'id': next.captcha.id,
              'backgroundImage': next.captcha.backgroundImage,
              'sliderImage': next.captcha.sliderImage,
              'bgWidth': next.captcha.bgWidth,
              'bgHeight': next.captcha.bgHeight,
              'sliderWidth': next.captcha.sliderWidth,
              'sliderHeight': next.captcha.sliderHeight,
            },
            'backupCount': 1,
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: SliderCaptchaDialog(
          api: ApiService('http://127.0.0.1:18722', client: client),
          initialPending: samplePending(captchaId: 'cap-1'),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    await tester.tap(find.text('换一张'));
    await tester.pumpAndSettle();
    expect(refreshed, isTrue);
  });

  testWidgets('manual booking unknown error does NOT show pause-monitor or try-backup',
      (tester) async {
    final client = MockClient((req) async {
      if (req.url.path == '/api/booking/pend-m/submit') {
        return http.Response(
          jsonEncode({
            'result': {
              'success': false,
              'message': '系统繁忙',
              'errorKind': 'unknown',
            },
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      return http.Response('{}', 200);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: SliderCaptchaDialog(
          api: ApiService('http://127.0.0.1:18722', client: client),
          initialPending: samplePending(
            pendingId: 'pend-m',
            source: 'manual',
            backupCount: 0,
          ),
        ),
      ),
    ));
    await tester.pumpAndSettle();

    await tester.drag(find.byKey(const Key('slider-thumb')), const Offset(80, 0));
    await tester.pumpAndSettle();

    expect(find.text('暂停监控'), findsNothing);
    expect(find.text('尝试下一个备选'), findsNothing);
    expect(find.text('换一张'), findsOneWidget);
    expect(find.text('关闭'), findsOneWidget);
  });

  testWidgets('expired pending booking auto-dismisses dialog', (tester) async {
    final client = MockClient((req) async => http.Response('{}', 200));
    var dialogClosed = false;

    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(
          body: ElevatedButton(
            onPressed: () async {
              await showDialog<void>(
                context: context,
                builder: (_) => SliderCaptchaDialog(
                  api: ApiService('http://127.0.0.1:18722', client: client),
                  initialPending: samplePending(
                    expiresAt: DateTime.now().add(const Duration(milliseconds: 200)),
                  ),
                ),
              );
              dialogClosed = true;
            },
            child: const Text('open'),
          ),
        ),
      ),
    ));

    await tester.tap(find.text('open'));
    await tester.pump();
    await tester.pump(const Duration(seconds: 2));
    await tester.pumpAndSettle();

    expect(dialogClosed, isTrue);
  });

  group('auto-solve', () {
    testWidgets('gate on + notch: animates to target and submits without gesture',
        (tester) async {
      Map<String, dynamic>? payload;
      final submitGate = Completer<void>();
      final api = ApiService('http://127.0.0.1:18722',
          client: gateClient(
            autoSolve: true,
            onSubmit: (p) => payload = p,
            submitGate: submitGate,
          ));
      final closed =
          await openDialog(tester, api, autoSolvePending(notchBgDataUri(130)));

      await settleWithRealAsync(tester);
      await tester.pump(const Duration(milliseconds: 500));

      expect(payload, isNotNull);
      expect(thumbLeft(tester), closeTo(130 * 260 / 260, 0.01));
      final tracks = payload!['trackList'] as List;
      expect(tracks.first['type'], 'down');
      expect(tracks.last['type'], 'up');
      expect(tracks.last['x'], 130);
      expect(payload!['bgImageWidth'], 260);
      expect(payload!['sliderImageHeight'], 150);

      submitGate.complete();
      await tester.pumpAndSettle();
      expect(closed(), isTrue);
    });

    testWidgets('gate off: no auto submit, manual drag still works',
        (tester) async {
      Map<String, dynamic>? payload;
      final api = ApiService('http://127.0.0.1:18722',
          client: gateClient(autoSolve: false, onSubmit: (p) => payload = p));
      await openDialog(tester, api, autoSolvePending(notchBgDataUri(130)));

      await settleWithRealAsync(tester);
      await tester.pump(const Duration(milliseconds: 500));
      expect(payload, isNull);
      expect(thumbLeft(tester), 0);

      await tester.drag(
          find.byKey(const Key('slider-thumb')), const Offset(80, 0));
      await tester.pumpAndSettle();
      expect(payload, isNotNull);
    });

    testWidgets('gate on + no notch: stays in manual mode without errors',
        (tester) async {
      Map<String, dynamic>? payload;
      final api = ApiService('http://127.0.0.1:18722',
          client: gateClient(autoSolve: true, onSubmit: (p) => payload = p));
      final closed =
          await openDialog(tester, api, autoSolvePending(notchBgDataUri(null)));

      await settleWithRealAsync(tester);
      await tester.pump(const Duration(milliseconds: 500));

      expect(payload, isNull);
      expect(closed(), isFalse);
      expect(tester.takeException(), isNull);
      expect(find.byKey(const Key('slider-thumb')), findsOneWidget);
      expect(thumbLeft(tester), 0);
      expect(find.text('向右拖动滑块对齐拼图'), findsOneWidget);
    });

    testWidgets('refresh failing mid-animation leaves the thumb draggable',
        (tester) async {
      Map<String, dynamic>? payload;
      final api = ApiService('http://127.0.0.1:18722',
          client: gateClient(
            autoSolve: true,
            onSubmit: (p) => payload = p,
            failRefresh: true,
          ));
      await openDialog(tester, api, autoSolvePending(notchBgDataUri(130)));

      var started = false;
      for (var i = 0; i < 40 && !started; i++) {
        await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)));
        await tester.pump(const Duration(milliseconds: 16));
        started = find.byKey(const Key('slider-thumb')).evaluate().isNotEmpty &&
            thumbLeft(tester) > 0;
      }
      expect(started, isTrue);
      expect(thumbLeft(tester), lessThan(130));

      await tester.tap(find.text('换一张'));
      await tester.pumpAndSettle();

      expect(payload, isNull);
      expect(thumbLeft(tester), 0);
      final thumb = tester.widget<GestureDetector>(
          find.byKey(const Key('slider-thumb')));
      expect(thumb.onPanStart, isNotNull);
      expect(thumb.onPanUpdate, isNotNull);
      expect(thumb.onPanEnd, isNotNull);

      await tester.drag(
          find.byKey(const Key('slider-thumb')), const Offset(80, 0));
      await tester.pumpAndSettle();
      expect(payload, isNotNull);
      expect((payload!['trackList'] as List).last['x'], greaterThan(0));
    });

    testWidgets(
        'real backend (mock=false) + jigsaw slider with margin: auto-solves to (notchX - tx) scaled to 260',
        (tester) async {
      const bw = 520, bh = 300, sw = 104, sh = 300;
      const tx = 12, ty = 100, tw = 80, th = 80;
      const notchX = 320; // (320 - 12) * 260 / 520 = 154

      bool inPiece(int lx, int ly) {
        if (lx < 0 || lx >= tw || ly < 0 || ly >= th) return false;
        final dx = lx.toDouble();
        final dy = (ly - th ~/ 2).toDouble();
        return dx * dx + dy * dy >= 100.0;
      }

      final bgUri = makePixelPngDataUri(bw, bh, (x, y) {
        if (x < 90) return const [15, 20, 35, 255]; // dark left area
        final r = 100 + ((x * 11 + y * 7) % 90);
        final g = 120 + ((x * 7 + y * 13) % 80);
        final b = 140 + ((x * 5 + y * 17) % 70);
        if (inPiece(x - notchX, y - ty)) {
          return [(r + 235) ~/ 2, (g + 240) ~/ 2, (b + 245) ~/ 2, 255];
        }
        return [r, g, b, 255];
      });

      final slUri = makePixelPngDataUri(sw, sh, (x, y) {
        final lx = x - tx, ly = y - ty;
        if (inPiece(lx, ly)) {
          final bx = notchX + lx, by = ty + ly;
          return [
            100 + ((bx * 11 + by * 7) % 90),
            120 + ((bx * 7 + by * 13) % 80),
            140 + ((bx * 5 + by * 17) % 70),
            255,
          ];
        }
        return const [0, 0, 0, 0];
      });

      final base = samplePending();
      final pending = PendingBooking(
        pendingId: base.pendingId,
        source: base.source,
        ruleId: base.ruleId,
        ruleName: base.ruleName,
        venueId: base.venueId,
        venueName: base.venueName,
        date: base.date,
        slots: base.slots,
        totalPrice: base.totalPrice,
        captcha: CaptchaData(
          id: 'cap-real-jigsaw',
          backgroundImage: bgUri,
          sliderImage: slUri,
          bgWidth: bw,
          bgHeight: bh,
          sliderWidth: sw,
          sliderHeight: sh,
        ),
        backupCount: base.backupCount,
        expiresAt: base.expiresAt,
      );

      Map<String, dynamic>? payload;
      final client = MockClient((req) async {
        if (req.url.path == '/api/health') {
          return http.Response(jsonEncode({'ok': true, 'mock': false}), 200);
        }
        if (req.url.path == '/api/settings') {
          return http.Response(
              jsonEncode(const AppSettings(autoSolveCaptcha: true).toJson()),
              200);
        }
        if (req.url.path == '/api/booking/pend-1/submit') {
          payload = jsonDecode(req.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'result': {
                'success': true,
                'orderId': 'ORD-REAL-1',
                'price': 40,
                'message': '预订成功',
              },
            }),
            200,
            headers: {'content-type': 'application/json; charset=utf-8'},
          );
        }
        return http.Response('{}', 404);
      });

      final api = ApiService('http://127.0.0.1:18722', client: client);
      final closed = await openDialog(tester, api, pending);

      await settleWithRealAsync(tester);
      await tester.pump(const Duration(milliseconds: 500));
      await tester.pumpAndSettle();

      expect(payload, isNotNull);
      final tracks = payload!['trackList'] as List;
      expect(tracks.last['x'], closeTo(154, 2));
      expect(closed(), isTrue);
    });

    testWidgets(
        'auto-solve automatically refreshes captcha and retries when attempt 1 returns captcha mismatch',
        (tester) async {
      var submitAttempts = 0;
      var refreshCalls = 0;
      final bg1 = notchBgDataUri(120);
      final bg2 = notchBgDataUri(150);
      final initial = autoSolvePending(bg1);

      final client = MockClient((req) async {
        const headers = {'content-type': 'application/json; charset=utf-8'};
        if (req.url.path == '/api/health') {
          return http.Response(jsonEncode({'ok': true, 'mock': false}), 200, headers: headers);
        }
        if (req.url.path == '/api/settings') {
          return http.Response(
              jsonEncode(const AppSettings(autoSolveCaptcha: true).toJson()),
              200,
              headers: headers);
        }
        if (req.url.path == '/api/booking/${initial.pendingId}/refresh-captcha') {
          refreshCalls++;
          final refreshed = autoSolvePending(bg2);
          return http.Response(
            jsonEncode({
              'pendingId': initial.pendingId,
              'source': initial.source,
              'venueId': initial.venueId,
              'venueName': initial.venueName,
              'date': initial.date,
              'slots': initial.slots.map((e) => e.toJson()).toList(),
              'totalPrice': initial.totalPrice,
              'captcha': {
                'id': 'cap-retry-2',
                'backgroundImage': refreshed.captcha.backgroundImage,
                'sliderImage': refreshed.captcha.sliderImage,
                'bgWidth': refreshed.captcha.bgWidth,
                'bgHeight': refreshed.captcha.bgHeight,
                'sliderWidth': refreshed.captcha.sliderWidth,
                'sliderHeight': refreshed.captcha.sliderHeight,
              },
              'backupCount': initial.backupCount,
            }),
            200,
            headers: headers,
          );
        }
        if (req.url.path == '/api/booking/${initial.pendingId}/submit') {
          submitAttempts++;
          if (submitAttempts == 1) {
            return http.Response(
              jsonEncode({
                'result': {
                  'success': false,
                  'message': '验证码有误，请重试',
                  'errorKind': 'captcha',
                },
              }),
              200,
              headers: headers,
            );
          }
          return http.Response(
            jsonEncode({
              'result': {
                'success': true,
                'orderId': 'ORD-RETRY-OK',
                'price': 40,
                'message': '预订成功',
              },
            }),
            200,
            headers: headers,
          );
        }
        return http.Response('{}', 404);
      });

      final api = ApiService('http://127.0.0.1:18722', client: client);
      final closed = await openDialog(tester, api, initial);

      for (var i = 0; i < 16 && !closed(); i++) {
        await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 60)));
        await tester.pump(const Duration(milliseconds: 120));
      }
      await tester.pumpAndSettle();

      expect(refreshCalls, 1);
      expect(submitAttempts, 2);
      expect(closed(), isTrue);
    });
  });
}

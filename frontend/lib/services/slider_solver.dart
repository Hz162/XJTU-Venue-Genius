import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' as ui;

import '../models/venue_models.dart';

const int kServerBgWidth = 260;

class _DecodedRgba {
  final int width;
  final int height;
  final Uint8List pixels;

  const _DecodedRgba(this.width, this.height, this.pixels);
}

class _SeamPair {
  final int inX;
  final int inY;
  final int outX;
  final int outY;
  const _SeamPair(this.inX, this.inY, this.outX, this.outY);
}

class _Peak {
  final int cx;
  final int cy;
  final double zncc;
  const _Peak(this.cx, this.cy, this.zncc);
}

Future<_DecodedRgba?> _decodeRgba(Uint8List bytes) async {
  ui.Image? image;
  try {
    final codec = await ui.instantiateImageCodec(bytes);
    final frame = await codec.getNextFrame();
    codec.dispose();
    image = frame.image;
    final w = image.width;
    final h = image.height;
    if (w <= 0 || h <= 0) return null;
    final data = await image.toByteData(format: ui.ImageByteFormat.rawRgba);
    if (data == null) return null;
    final copy = Uint8List.fromList(
      data.buffer.asUint8List(data.offsetInBytes, data.lengthInBytes),
    );
    return _DecodedRgba(w, h, copy);
  } catch (_) {
    return null;
  } finally {
    image?.dispose();
  }
}

Float64List _grayLuma(_DecodedRgba img) {
  final n = img.width * img.height;
  final out = Float64List(n);
  final px = img.pixels;
  for (var i = 0, p = 0; i < n; i++, p += 4) {
    out[i] = 0.299 * px[p] + 0.587 * px[p + 1] + 0.114 * px[p + 2];
  }
  return out;
}

Float64List _gradMag(Float64List g, int w, int h) {
  final out = Float64List(w * h);
  for (var y = 1; y < h - 1; y++) {
    final row = y * w;
    for (var x = 1; x < w - 1; x++) {
      final i = row + x;
      final gx = -g[i - w - 1] -
          2.0 * g[i - 1] -
          g[i + w - 1] +
          g[i - w + 1] +
          2.0 * g[i + 1] +
          g[i + w + 1];
      final gy = -g[i - w - 1] -
          2.0 * g[i - w] -
          g[i - w + 1] +
          g[i + w - 1] +
          2.0 * g[i + w] +
          g[i + w + 1];
      out[i] = math.sqrt(gx * gx + gy * gy);
    }
  }
  return out;
}

List<_SeamPair> _buildSeamPairs(
  Uint8List solidMask,
  int sw,
  int sh,
  int px0,
  int py0,
  int pw,
  int ph,
) {
  bool isIn(int sx, int sy) {
    if (sx < 0 || sy < 0 || sx >= sw || sy >= sh) return false;
    return solidMask[sy * sw + sx] != 0;
  }

  const dirs = [
    [-1, 0],
    [1, 0],
    [0, -1],
    [0, 1],
    [-1, -1],
    [1, -1],
    [-1, 1],
    [1, 1],
  ];

  final pairs = <_SeamPair>[];
  for (var ly = 0; ly < ph; ly += 2) {
    final sy = py0 + ly;
    for (var lx = 0; lx < pw; lx += 2) {
      final sx = px0 + lx;
      if (!isIn(sx, sy)) continue;
      for (final d in dirs) {
        if (isIn(sx + d[0], sy + d[1])) continue;
        var inSX = sx - 3 * d[0];
        var inSY = sy - 3 * d[1];
        if (!isIn(inSX, inSY)) {
          inSX = sx - 2 * d[0];
          inSY = sy - 2 * d[1];
          if (!isIn(inSX, inSY)) continue;
        }
        final outSX = sx + 3 * d[0];
        final outSY = sy + 3 * d[1];
        if (isIn(outSX, outSY)) continue;
        final inLX = inSX - px0;
        final inLY = inSY - py0;
        if (inLX < 0 || inLY < 0 || inLX >= pw || inLY >= ph) continue;
        pairs.add(_SeamPair(inLX, inLY, outSX - px0, outSY - py0));
        break;
      }
    }
  }
  return pairs;
}

int? _solveArbitraryShapeV3(
  _DecodedRgba bg,
  _DecodedRgba sl, {
  required int bgWidthHint,
  required int serverBgWidth,
}) {
  final bw = bg.width;
  final bh = bg.height;
  final sw = sl.width;
  final sh = sl.height;
  if (bw <= 8 || bh <= 8 || sw <= 4 || sh <= 4) return null;

  final alphaFloat = Float64List(sw * sh);
  final solidMask = Uint8List(sw * sh);
  final slPx = sl.pixels;
  var minX = -1, minY = -1, maxX = -1, maxY = -1;
  for (var y = 0; y < sh; y++) {
    final row = y * sw;
    for (var x = 0; x < sw; x++) {
      final a = slPx[(row + x) * 4 + 3];
      if (a >= 180) {
        alphaFloat[row + x] = 255.0;
        solidMask[row + x] = 1;
      }
      if (a >= 200) {
        if (minX < 0 || x < minX) minX = x;
        if (x > maxX) maxX = x;
        if (minY < 0 || y < minY) minY = y;
        if (y > maxY) maxY = y;
      }
    }
  }
  if (minX < 0) return null;
  final tx = minX, ty = minY, tw = maxX - minX + 1, th = maxY - minY + 1;
  if (tw <= 4 || th <= 4 || tx + tw > sw || ty + th > sh) return null;

  final bgE = _gradMag(_grayLuma(bg), bw, bh);
  final slE = _gradMag(_grayLuma(sl), sw, sh);
  final aE = _gradMag(alphaFloat, sw, sh);

  var px0 = math.max(0, tx - 2);
  var py0 = math.max(0, ty - 2);
  final px1 = math.min(sw, tx + tw + 2);
  final py1 = math.min(sh, ty + th + 2);
  var pw = px1 - px0;
  var ph = py1 - py0;
  if (pw > bw || ph > bh) {
    if (tw > bw || th > bh) return null;
    px0 = tx;
    py0 = ty;
    pw = tw;
    ph = th;
  }

  var maxAE = 0.0;
  var maxSE = 0.0;
  for (var y = 0; y < ph; y++) {
    final row = (py0 + y) * sw;
    for (var x = 0; x < pw; x++) {
      final va = aE[row + px0 + x];
      if (va > maxAE) maxAE = va;
      final vs = slE[row + px0 + x];
      if (vs > maxSE) maxSE = vs;
    }
  }

  final tplLen = pw * ph;
  final tplE = Float64List(tplLen);
  var tSum = 0.0;
  for (var y = 0; y < ph; y++) {
    final row = (py0 + y) * sw;
    final tRow = y * pw;
    for (var x = 0; x < pw; x++) {
      final idx = row + px0 + x;
      double v;
      if (maxAE > 1e-6 && maxSE > 1e-6) {
        v = (aE[idx] / maxAE) + 0.5 * (slE[idx] / maxSE);
      } else if (maxAE > 1e-6) {
        v = aE[idx] / maxAE;
      } else {
        v = slE[idx];
      }
      tplE[tRow + x] = v;
      tSum += v;
    }
  }
  final tMean = tSum / tplLen;
  var tNorm = 0.0;
  for (var i = 0; i < tplLen; i++) {
    final d = tplE[i] - tMean;
    tplE[i] = d;
    tNorm += d * d;
  }
  if (tNorm < 1e-9) return null;

  final invArea = 1.0 / tplLen;
  double evalZNCC(int cx, int cy) {
    var sSum = 0.0;
    for (var y = 0; y < ph; y++) {
      final row = (cy + y) * bw + cx;
      for (var x = 0; x < pw; x++) {
        sSum += bgE[row + x];
      }
    }
    final sMean = sSum * invArea;
    var num = 0.0;
    var sNorm = 0.0;
    for (var y = 0; y < ph; y++) {
      final row = (cy + y) * bw + cx;
      final tRow = y * pw;
      for (var x = 0; x < pw; x++) {
        final d = bgE[row + x] - sMean;
        num += d * tplE[tRow + x];
        sNorm += d * d;
      }
    }
    if (sNorm < 1e-9) return -2.0;
    return num / math.sqrt(sNorm * tNorm);
  }

  final seams = _buildSeamPairs(solidMask, sw, sh, px0, py0, pw, ph);
  final bgPx = bg.pixels;
  double evalSeamScore(int cx, int cy) {
    if (seams.length < 6) return 0.0;
    var diffSum = 0.0;
    var valid = 0;
    for (final sp in seams) {
      final bx = cx + sp.outX;
      final by = cy + sp.outY;
      if (bx < 0 || by < 0 || bx >= bw || by >= bh) continue;
      final sIdx = ((py0 + sp.inY) * sw + (px0 + sp.inX)) * 4;
      final bIdx = (by * bw + bx) * 4;
      final dr = (slPx[sIdx] - bgPx[bIdx]).abs();
      final dg = (slPx[sIdx + 1] - bgPx[bIdx + 1]).abs();
      final db = (slPx[sIdx + 2] - bgPx[bIdx + 2]).abs();
      diffSum += (dr + dg + db) / (3.0 * 255.0);
      valid++;
    }
    if (valid < 6) return 0.0;
    return 1.0 - (diffSum / valid);
  }

  final yGuided = sh >= (bh * 4) ~/ 5;
  final effBgW = bgWidthHint > 0 ? bgWidthHint : bw;
  var x0 = 0;
  if (yGuided && bw >= 320) {
    x0 = math.max(0, px0 + 16);
  } else {
    final minXGuess = (tx * serverBgWidth) ~/ effBgW;
    if (minXGuess > 12) x0 = minXGuess - 12;
  }
  if (x0 + pw > bw) x0 = 0;

  final peaks = <_Peak>[];
  if (yGuided) {
    const minThreshold = 0.16;
    final expY = (py0 * bh / sh).round();
    var cyMin = math.max(0, expY - 6);
    var cyMax = math.min(bh - ph, expY + 6);
    if (cyMin > cyMax) {
      cyMin = math.max(0, math.min(bh - ph, expY));
      cyMax = cyMin;
    }
    final bestByX = <_Peak>[];
    for (var cx = x0; cx + pw <= bw; cx++) {
      var bestY = cyMin;
      var bestZ = -2.0;
      for (var cy = cyMin; cy <= cyMax; cy++) {
        final z = evalZNCC(cx, cy);
        if (z > bestZ) {
          bestZ = z;
          bestY = cy;
        }
      }
      bestByX.add(_Peak(cx, bestY, bestZ));
    }
    bestByX.sort((a, b) => b.zncc.compareTo(a.zncc));
    for (final cand in bestByX) {
      if (cand.zncc < minThreshold) break;
      final minSep = math.max(10, pw ~/ 3);
      if (peaks.any((k) => (cand.cx - k.cx).abs() < minSep)) continue;
      peaks.add(cand);
      if (peaks.length >= 8) break;
    }
  } else {
    const minThreshold = 0.22;
    final step = bw <= 320 ? 1 : 2;
    final coarse = <_Peak>[];
    for (var cy = 0; cy + ph <= bh; cy += step) {
      for (var cx = x0; cx + pw <= bw; cx += step) {
        final z = evalZNCC(cx, cy);
        if (z >= minThreshold * 0.85) {
          coarse.add(_Peak(cx, cy, z));
        }
      }
    }
    coarse.sort((a, b) => b.zncc.compareTo(a.zncc));
    final distinct = <_Peak>[];
    final sepX = math.max(10, pw ~/ 3);
    final sepY = math.max(10, ph ~/ 3);
    for (final cand in coarse) {
      if (distinct.any((k) =>
          (cand.cx - k.cx).abs() < sepX && (cand.cy - k.cy).abs() < sepY)) {
        continue;
      }
      distinct.add(cand);
      if (distinct.length >= 10) break;
    }
    for (final cp in distinct) {
      var bestP = cp;
      for (var cy = math.max(0, cp.cy - 2);
          cy <= math.min(bh - ph, cp.cy + 2);
          cy++) {
        for (var cx = math.max(x0, cp.cx - 2);
            cx <= math.min(bw - pw, cp.cx + 2);
            cx++) {
          final z = evalZNCC(cx, cy);
          if (z > bestP.zncc) {
            bestP = _Peak(cx, cy, z);
          }
        }
      }
      if (bestP.zncc >= minThreshold) {
        peaks.add(bestP);
      }
    }
  }

  if (peaks.isEmpty) return null;

  var bestScore = -1e9;
  var bestCX = peaks.first.cx;
  final topZNCC = peaks.first.zncc;
  for (final p in peaks) {
    if (p.zncc < topZNCC - 0.22) continue;
    final seamSim = evalSeamScore(p.cx, p.cy);
    final combined = p.zncc + 0.45 * seamSim;
    if (combined > bestScore) {
      bestScore = combined;
      bestCX = p.cx;
    }
  }

  final notchLeftX = bestCX + (tx - px0);
  final shiftBgPx = math.max(0, notchLeftX - tx);
  return ((shiftBgPx * serverBgWidth) / bw).round();
}

int? _solveDarkColumnFallback(_DecodedRgba bg, int serverBgWidth) {
  final width = bg.width;
  final height = bg.height;
  final px = bg.pixels;
  final counts = List<int>.filled(width, 0);
  for (var y = 0; y < height; y++) {
    final row = y * width * 4;
    for (var x = 0; x < width; x++) {
      final i = row + x * 4;
      if (px[i] < 60 && px[i + 1] < 60 && px[i + 2] < 90) {
        counts[x]++;
      }
    }
  }
  final threshold = math.max(1, height ~/ 4);
  for (var x = 0; x < width; x++) {
    if (counts[x] >= threshold) {
      return x * serverBgWidth ~/ width;
    }
  }
  return null;
}

Future<int?> solveNotchTarget260(
  Uint8List bgBytes, {
  Uint8List? slBytes,
  int bgWidth = 0,
  int serverBgWidth = kServerBgWidth,
}) async {
  final bg = await _decodeRgba(bgBytes);
  if (bg == null) return null;

  if (slBytes != null && slBytes.isNotEmpty) {
    final sl = await _decodeRgba(slBytes);
    if (sl != null) {
      final solved = _solveArbitraryShapeV3(
        bg,
        sl,
        bgWidthHint: bgWidth,
        serverBgWidth: serverBgWidth,
      );
      if (solved != null) return solved;
    }
  }

  return _solveDarkColumnFallback(bg, serverBgWidth);
}

List<TrackPoint> generateTrack(
  int target260, {
  int? viewDelayMs,
  int? durationMs,
  int? seed,
}) {
  final rnd = seed == null ? math.Random() : math.Random(seed);
  final delay = (viewDelayMs ?? 220 + rnd.nextInt(140)).clamp(150, 3000);
  final duration = (durationMs ?? 180 + rnd.nextInt(70)).clamp(160, 600);
  final target = math.max(0, target260);

  final points = <TrackPoint>[
    TrackPoint(x: 0, y: 0, type: 'down', t: delay),
  ];

  final steps = math.max(10, duration ~/ 14);
  var lastT = delay;
  var lastX = 0;
  var y = 0;
  for (var i = 1; i < steps; i++) {
    final p = i / steps;
    final eased = 1 - math.pow(1 - p, 3).toDouble();
    final jitter = rnd.nextInt(3) - 1;
    var x = (target * eased).round() + jitter;
    x = x.clamp(lastX, target);
    if (rnd.nextInt(4) == 0) {
      y = (y + rnd.nextInt(3) - 1).clamp(-2, 2);
    }
    final tNoise = rnd.nextInt(5) - 2;
    var t = delay + (duration * p).round() + tNoise;
    t = t.clamp(lastT, delay + duration);
    points.add(TrackPoint(x: x, y: y, type: 'move', t: t));
    lastT = t;
    lastX = x;
  }

  points.add(TrackPoint(x: target, y: y, type: 'up', t: delay + duration));
  return points;
}

SliderResult buildSliderResult(
  List<TrackPoint> track, {
  required int serverSliderHeight,
}) {
  final end = DateTime.now().toUtc();
  final durationMs = track.isEmpty ? 0 : track.last.t - track.first.t;
  final start = end.subtract(Duration(milliseconds: durationMs));
  return SliderResult(
    bgImageWidth: kServerBgWidth,
    bgImageHeight: 0,
    sliderImageWidth: 0,
    sliderImageHeight: serverSliderHeight,
    startSlidingTime: start.toIso8601String(),
    entSlidingTime: end.toIso8601String(),
    trackList: List<TrackPoint>.unmodifiable(track),
  );
}

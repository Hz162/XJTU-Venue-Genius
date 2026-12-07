import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';
import 'dart:ui' as ui;
import 'package:flutter/material.dart';

import '../models/venue_models.dart';
import '../services/api_service.dart';
import '../services/auto_solve_policy.dart';
import '../services/slider_solver.dart';
import '../theme/app_theme.dart';

class SliderTrackRecorder {
  static const int serverBgWidth = 260;

  final double displayWidth;
  final int serverSliderHeight;
  DateTime? _startTime;
  int _viewDelayMs = 800;
  double _offsetX = 0;
  double _cumulativeY = 0;
  final List<TrackPoint> _points = [];

  SliderTrackRecorder({
    required this.displayWidth,
    required this.serverSliderHeight,
  });

  double get offsetX => _offsetX;

  void start(int viewDelayMs) {
    _viewDelayMs = viewDelayMs.clamp(200, 3000);
    _startTime = DateTime.now().toUtc();
    _offsetX = 0;
    _cumulativeY = 0;
    _points
      ..clear()
      ..add(TrackPoint(x: 0, y: 0, type: 'down', t: _viewDelayMs));
  }

  void update(double dx, double dy, double maxSlideX) {
    if (_startTime == null) return;
    _offsetX = (_offsetX + dx).clamp(0.0, maxSlideX);
    _cumulativeY += dy;
    final displayX = (_offsetX * serverBgWidth / displayWidth).round();
    final displayY = (_cumulativeY * serverBgWidth / displayWidth).round();
    final elapsed =
        DateTime.now().toUtc().difference(_startTime!).inMilliseconds;
    _points.add(TrackPoint(
      x: displayX,
      y: displayY,
      type: 'move',
      t: _viewDelayMs + elapsed,
    ));
  }

  SliderResult finish() {
    final start = _startTime ?? DateTime.now().toUtc();
    final end = DateTime.now().toUtc();
    final displayX = (_offsetX * serverBgWidth / displayWidth).round();
    final displayY = (_cumulativeY * serverBgWidth / displayWidth).round();
    final elapsed = end.difference(start).inMilliseconds;
    _points.add(TrackPoint(
      x: displayX,
      y: displayY,
      type: 'up',
      t: _viewDelayMs + elapsed,
    ));
    return SliderResult(
      bgImageWidth: serverBgWidth,
      bgImageHeight: 0,
      sliderImageWidth: 0,
      sliderImageHeight: serverSliderHeight,
      startSlidingTime: start.toIso8601String(),
      entSlidingTime: end.toIso8601String(),
      trackList: List<TrackPoint>.unmodifiable(_points),
    );
  }

  void reset() {
    _startTime = null;
    _offsetX = 0;
    _cumulativeY = 0;
    _points.clear();
  }
}

class SliderCaptchaDialog extends StatefulWidget {
  final ApiService api;
  final PendingBooking initialPending;
  final void Function(BookingResult result)? onBookingSuccess;
  final VoidCallback? onEnginePaused;

  const SliderCaptchaDialog({
    super.key,
    required this.api,
    required this.initialPending,
    this.onBookingSuccess,
    this.onEnginePaused,
  });

  @override
  State<SliderCaptchaDialog> createState() => _SliderCaptchaDialogState();
}

class _SliderCaptchaDialogState extends State<SliderCaptchaDialog>
    with SingleTickerProviderStateMixin {
  static const double _displayWidth = 260.0;

  late final AnimationController _autoAnim;
  bool _autoSolving = false;
  int _autoRetryCount = 0;
  bool _lastSubmitWasAuto = false;

  bool _userInteracted = false;

  late PendingBooking _pending;
  int _captchaToken = 0;
  int _dragToken = -1;
  DateTime _captchaLoadedAt = DateTime.now();

  Uint8List? _bgBytes;
  Uint8List? _slBytes;
  int _bgW = 0;
  int _bgH = 0;
  int _slW = 0;
  bool _decoding = true;
  bool _submitting = false;
  bool _refreshing = false;
  String? _errorMsg;
  String _errorKind = '';
  bool _blockedAccount = false;
  bool _autoDismissed = false;

  SliderTrackRecorder? _recorder;
  double _dragX = 0;
  bool _dragging = false;
  Timer? _countdownTimer;
  int _remainingSec = 90;

  @override
  void initState() {
    super.initState();
    _pending = widget.initialPending;
    _autoAnim = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 160),
    );
    _updateRemaining(allowAutoPop: false);
    _countdownTimer = Timer.periodic(const Duration(seconds: 1), (_) {
      if (!mounted) return;
      _updateRemaining(allowAutoPop: true);
    });
    _loadCaptchaImages(_pending.captcha);
  }

  void _updateRemaining({required bool allowAutoPop}) {
    final exp = _pending.expiresAt;
    if (exp == null) return;
    final left = exp.difference(DateTime.now()).inSeconds;
    final clamped = left > 0 ? left : 0;
    if (clamped != _remainingSec && mounted) {
      setState(() => _remainingSec = clamped);
    }
    if (allowAutoPop &&
        clamped == 0 &&
        !_submitting &&
        !_blockedAccount &&
        !_autoDismissed) {
      _autoDismissed = true;
      _countdownTimer?.cancel();
      if (mounted && Navigator.of(context).canPop()) {
        Navigator.of(context).pop();
      }
    }
  }

  @override
  void dispose() {
    _countdownTimer?.cancel();
    _autoAnim.dispose();
    super.dispose();
  }

  Uint8List? _decodeDataUri(String dataUri) {
    try {
      final idx = dataUri.indexOf('base64,');
      final raw = idx >= 0 ? dataUri.substring(idx + 7) : dataUri;
      return base64Decode(raw.trim());
    } catch (_) {
      return null;
    }
  }

  static ui.Size? parseImageHeaderSize(Uint8List bytes) {
    if (bytes.length >= 24 &&
        bytes[0] == 0x89 &&
        bytes[1] == 0x50 &&
        bytes[2] == 0x4E &&
        bytes[3] == 0x47) {
      final bd = ByteData.sublistView(bytes);
      final w = bd.getUint32(16);
      final h = bd.getUint32(20);
      if (w > 0 && h > 0) return ui.Size(w.toDouble(), h.toDouble());
    }
    if (bytes.length >= 4 && bytes[0] == 0xFF && bytes[1] == 0xD8) {
      var i = 2;
      while (i + 1 < bytes.length) {
        if (bytes[i] != 0xFF) {
          i++;
          continue;
        }
        while (i < bytes.length && bytes[i] == 0xFF) {
          i++;
        }
        if (i >= bytes.length) break;
        final marker = bytes[i++];
        if (marker == 0x00 ||
            marker == 0x01 ||
            (marker >= 0xD0 && marker <= 0xD9)) {
          if (marker == 0xD9) break;
          continue;
        }
        if (i + 1 >= bytes.length) break;
        final segLen = (bytes[i] << 8) | bytes[i + 1];
        if (segLen < 2) break;
        if (marker == 0xC0 ||
            marker == 0xC1 ||
            marker == 0xC2 ||
            marker == 0xC3) {
          if (i + 7 >= bytes.length) break;
          final h = (bytes[i + 3] << 8) | bytes[i + 4];
          final w = (bytes[i + 5] << 8) | bytes[i + 6];
          if (w > 0 && h > 0) return ui.Size(w.toDouble(), h.toDouble());
          break;
        }
        i += segLen;
      }
    }
    return null;
  }

  Future<ui.Size?> _decodeImageSize(Uint8List bytes) async {
    final fast = parseImageHeaderSize(bytes);
    if (fast != null) return fast;
    try {
      final codec = await ui.instantiateImageCodec(bytes);
      final frame = await codec.getNextFrame();
      final size =
          ui.Size(frame.image.width.toDouble(), frame.image.height.toDouble());
      frame.image.dispose();
      codec.dispose();
      return size;
    } catch (_) {
      return null;
    }
  }

  Future<void> _loadCaptchaImages(CaptchaData cap) async {
    final token = ++_captchaToken;
    _autoAnim.stop();
    _userInteracted = false;
    setState(() {
      _decoding = true;
      _autoSolving = false;
      _dragX = 0;
      _dragging = false;
      _errorMsg = null;
      _errorKind = '';
    });

    final bgBytes = _decodeDataUri(cap.backgroundImage);
    final slBytes = _decodeDataUri(cap.sliderImage);
    if (bgBytes == null || slBytes == null) {
      if (!mounted || token != _captchaToken) return;
      setState(() {
        _decoding = false;
        _errorMsg = '验证码图片解码失败，请点击「换一张」';
      });
      return;
    }

    final bgSize = await _decodeImageSize(bgBytes);
    final slSize = await _decodeImageSize(slBytes);
    if (!mounted || token != _captchaToken) return;

    final resolvedBgW = cap.bgWidth > 0 ? cap.bgWidth : (bgSize?.width.round() ?? 0);
    final resolvedBgH = cap.bgHeight > 0 ? cap.bgHeight : (bgSize?.height.round() ?? 0);
    final resolvedSlW = cap.sliderWidth > 0 ? cap.sliderWidth : (slSize?.width.round() ?? 0);
    final resolvedSlH = cap.sliderHeight > 0 ? cap.sliderHeight : (slSize?.height.round() ?? 0);

    if (resolvedBgW <= 0 || resolvedBgH <= 0 || resolvedSlW <= 0) {
      setState(() {
        _decoding = false;
        _errorMsg = '验证码尺寸异常，请点击「换一张」';
      });
      return;
    }

    final serverSliderH =
        (resolvedSlH * SliderTrackRecorder.serverBgWidth / resolvedBgW).round();
    setState(() {
      _bgBytes = bgBytes;
      _slBytes = slBytes;
      _bgW = resolvedBgW;
      _bgH = resolvedBgH;
      _slW = resolvedSlW;
      _decoding = false;
      _captchaLoadedAt = DateTime.now();
      _recorder = SliderTrackRecorder(
        displayWidth: _displayWidth,
        serverSliderHeight: serverSliderH,
      );
    });
    unawaited(_maybeAutoSolve(token, bgBytes, slBytes, serverSliderH));
  }

  Future<void> _maybeAutoSolve(int token, Uint8List bgBytes, Uint8List slBytes,
      int serverSliderH) async {
    bool stale() =>
        !mounted ||
        token != _captchaToken ||
        _submitting ||
        _dragging ||
        _userInteracted;

    if (!await AutoSolvePolicy.enabled(widget.api) || stale()) return;
    final target260 =
        await solveNotchTarget260(bgBytes, slBytes: slBytes, bgWidth: _bgW);
    if (target260 == null || stale()) return;

    final sliderDisplayWidth =
        _slW > 0 ? _displayWidth * _slW / _bgW : 48.0;
    final maxSlideX =
        (_displayWidth - sliderDisplayWidth).clamp(1.0, _displayWidth);
    final endX = (target260 * _displayWidth / SliderTrackRecorder.serverBgWidth)
        .clamp(0.0, maxSlideX);
    final viewDelayMs =
        DateTime.now().difference(_captchaLoadedAt).inMilliseconds;

    final curve = CurvedAnimation(parent: _autoAnim, curve: Curves.easeOut);
    void onTick() {
      if (mounted && token == _captchaToken) {
        setState(() => _dragX = endX * curve.value);
      }
    }

    setState(() => _autoSolving = true);
    _autoAnim.addListener(onTick);
    try {
      await _autoAnim.forward(from: 0).orCancel;
    } on TickerCanceled {
      return;
    } finally {
      _autoAnim.removeListener(onTick);
      curve.dispose();
      if (mounted && token == _captchaToken) {
        setState(() => _autoSolving = false);
      }
    }
    if (!mounted || token != _captchaToken) return;

    try {
      _lastSubmitWasAuto = true;
      final track = generateTrack(target260, viewDelayMs: viewDelayMs);
      final result =
          buildSliderResult(track, serverSliderHeight: serverSliderH);
      await _submitSlide(result, token);
    } catch (_) {
      if (mounted && token == _captchaToken && !_submitting) {
        setState(() => _dragX = 0);
      }
    }
  }

  void _cancelAutoSolve() {
    _autoAnim.stop();
    if (_autoSolving || _dragX != 0) {
      setState(() {
        _autoSolving = false;
        _dragX = 0;
      });
    }
  }

  Future<void> _refreshCaptcha({bool isAutoRetry = false}) async {
    if (_refreshing || _submitting) return;
    if (!isAutoRetry) {
      _autoRetryCount = 0;
    }
    setState(() {
      _refreshing = true;
      _errorMsg = null;
      _errorKind = '';
    });
    final token = ++_captchaToken;
    _cancelAutoSolve();
    try {
      final updated = await widget.api.refreshBookingCaptcha(_pending.pendingId);
      if (!mounted || token != _captchaToken) return;
      setState(() {
        _pending = updated;
        _refreshing = false;
      });
      _updateRemaining(allowAutoPop: false);
      await _loadCaptchaImages(updated.captcha);
    } catch (e) {
      if (!mounted || token != _captchaToken) return;
      setState(() {
        _refreshing = false;
        _errorMsg = e.toString();
      });
    }
  }

  Future<void> _submitSlide(SliderResult result, int tokenAtStart) async {
    if (_submitting || tokenAtStart != _captchaToken) return;
    setState(() {
      _submitting = true;
      _errorMsg = null;
      _errorKind = '';
    });
    try {
      final outcome = await widget.api.submitBooking(_pending.pendingId, result);
      if (!mounted || tokenAtStart != _captchaToken) return;

      if (outcome.result.success) {
        final enriched = outcome.result.copyWith(payment: outcome.payment);
        widget.onBookingSuccess?.call(enriched);
        Navigator.of(context).pop(enriched);
        return;
      }

      if (outcome.nextPending != null) {
        _autoRetryCount = 0;
        setState(() {
          _pending = outcome.nextPending!;
          _submitting = false;
          _errorMsg = outcome.nextPending!.notice.isNotEmpty
              ? outcome.nextPending!.notice
              : '原场地已被抢，已切换至备选场地';
        });
        _updateRemaining(allowAutoPop: false);
        await _loadCaptchaImages(_pending.captcha);
        return;
      }

      if (outcome.result.errorKind == 'account_block' || outcome.enginePaused) {
        widget.onEnginePaused?.call();
        setState(() {
          _submitting = false;
          _blockedAccount = true;
          _errorKind = 'account_block';
          _errorMsg = outcome.result.message;
        });
        return;
      }

      final shouldAutoRetry = outcome.result.errorKind == 'captcha' &&
          _lastSubmitWasAuto &&
          !_userInteracted &&
          _autoRetryCount < 2;
      setState(() {
        _submitting = false;
        _dragX = 0;
        _recorder?.reset();
        _errorKind = outcome.result.errorKind;
        _errorMsg = outcome.result.message.isNotEmpty
            ? outcome.result.message
            : '提交失败，请重试';
      });
      if (shouldAutoRetry) {
        _autoRetryCount++;
        unawaited(_refreshCaptcha(isAutoRetry: true));
      }
    } catch (e) {
      if (!mounted || tokenAtStart != _captchaToken) return;
      setState(() {
        _submitting = false;
        _dragX = 0;
        _recorder?.reset();
        _errorMsg = e.toString();
      });
    }
  }

  Future<void> _cancelOrSkip({required bool tryBackup}) async {
    if (_submitting || _refreshing) return;
    final token = ++_captchaToken;
    _cancelAutoSolve();
    try {
      final next = await widget.api
          .cancelOrSkipPending(_pending.pendingId, tryBackup: tryBackup);
      if (!mounted || token != _captchaToken) return;
      if (tryBackup && next != null) {
        setState(() {
          _pending = next;
          _errorMsg = next.notice.isNotEmpty ? next.notice : '已切换至下一个备选场地';
          _errorKind = '';
        });
        _updateRemaining(allowAutoPop: false);
        await _loadCaptchaImages(next.captcha);
        return;
      }
      Navigator.of(context).pop();
    } catch (_) {
      if (mounted) Navigator.of(context).pop();
    }
  }

  Future<void> _pauseEngineAndClose() async {
    try {
      await widget.api.stopEngine();
      await widget.api.cancelOrSkipPending(_pending.pendingId, tryBackup: false);
    } catch (_) {}
    widget.onEnginePaused?.call();
    if (mounted) Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) {
    final slotSummary = _pending.slots
        .map((s) => '${s.timeSlot} ${s.areaName}')
        .join(' + ');
    final displayHeight =
        (_bgW > 0 && _bgH > 0) ? _displayWidth * _bgH / _bgW : 150.0;
    final sliderDisplayWidth =
        (_bgW > 0 && _slW > 0) ? _displayWidth * _slW / _bgW : 48.0;
    final maxSlideX =
        (_displayWidth - sliderDisplayWidth).clamp(1.0, _displayWidth);

    return Dialog(
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      child: SizedBox(
        width: 360,
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
              Row(
                children: [
                  const Icon(Icons.verified_user_outlined,
                      size: 20, color: primaryColor),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      _pending.source == 'engine'
                          ? '命中空位 · 请手动滑动验证'
                          : '安全验证 · 请手动滑动',
                      style: const TextStyle(
                          fontWeight: FontWeight.w700, fontSize: 15),
                    ),
                  ),
                  if (_pending.expiresAt != null && !_blockedAccount)
                    Container(
                      padding: const EdgeInsets.symmetric(
                          horizontal: 8, vertical: 2),
                      decoration: BoxDecoration(
                        color: primarySoft,
                        borderRadius: BorderRadius.circular(12),
                      ),
                      child: Text(
                        '${_remainingSec}s',
                        style: const TextStyle(
                          fontSize: 12,
                          fontWeight: FontWeight.w600,
                          color: primaryColor,
                        ),
                      ),
                    ),
                ],
              ),
              const SizedBox(height: 12),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: bgColor,
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: borderColor),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            '${_pending.venueName} · ${_pending.date}',
                            style: const TextStyle(
                                fontWeight: FontWeight.w700, fontSize: 13),
                          ),
                        ),
                        if (_pending.slots.length >= 2)
                          Container(
                            padding: const EdgeInsets.symmetric(
                                horizontal: 6, vertical: 2),
                            decoration: BoxDecoration(
                              color: accentColor.withValues(alpha: 0.12),
                              borderRadius: BorderRadius.circular(4),
                            ),
                            child: Text(
                              '连订${_pending.slots.length}h',
                              style: const TextStyle(
                                  fontSize: 11,
                                  color: accentColor,
                                  fontWeight: FontWeight.w600),
                            ),
                          ),
                      ],
                    ),
                    const SizedBox(height: 4),
                    Text(slotSummary,
                        style: const TextStyle(
                            fontSize: 12, color: textPrimary)),
                    const SizedBox(height: 4),
                    Text(
                      '合计 ¥${_pending.totalPrice.toStringAsFixed(0)}'
                      '${_pending.backupCount > 0 ? '  ·  剩余备选 ${_pending.backupCount} 组' : ''}',
                      style: const TextStyle(fontSize: 12, color: textMuted),
                    ),
                  ],
                ),
              ),
              if (_pending.notice.isNotEmpty) ...[
                const SizedBox(height: 8),
                Text(
                  _pending.notice,
                  style: const TextStyle(fontSize: 12, color: warningColor),
                ),
              ],
              const SizedBox(height: 14),
              if (_blockedAccount)
                Container(
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: dangerColor.withValues(alpha: 0.08),
                    borderRadius: BorderRadius.circular(8),
                    border:
                        Border.all(color: dangerColor.withValues(alpha: 0.3)),
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const Text(
                        '账号级限制（监控引擎已暂停）',
                        style: TextStyle(
                            fontWeight: FontWeight.w700,
                            color: dangerColor,
                            fontSize: 13),
                      ),
                      const SizedBox(height: 4),
                      Text(
                        _errorMsg ?? '',
                        style:
                            const TextStyle(fontSize: 12, color: textPrimary),
                      ),
                    ],
                  ),
                )
              else if (_decoding)
                const SizedBox(
                  height: 180,
                  child: Center(child: CircularProgressIndicator()),
                )
              else if (_bgBytes != null && _slBytes != null)
                Center(
                  child: Column(
                    children: [
                      SizedBox(
                        width: _displayWidth,
                        height: displayHeight,
                        child: ClipRRect(
                          borderRadius: BorderRadius.circular(8),
                          child: Stack(
                            children: [
                              Positioned.fill(
                                child: Image.memory(
                                  _bgBytes!,
                                  fit: BoxFit.fill,
                                  gaplessPlayback: true,
                                ),
                              ),
                              Positioned(
                                left: _dragX,
                                top: 0,
                                width: sliderDisplayWidth,
                                height: displayHeight,
                                child: Image.memory(
                                  _slBytes!,
                                  fit: BoxFit.fill,
                                  gaplessPlayback: true,
                                ),
                              ),
                              if (_submitting)
                                Positioned.fill(
                                  child: Container(
                                    color: Colors.black38,
                                    child: const Center(
                                      child: CircularProgressIndicator(
                                          color: Colors.white),
                                    ),
                                  ),
                                ),
                            ],
                          ),
                        ),
                      ),
                      const SizedBox(height: 12),
                      Container(
                        width: _displayWidth,
                        height: 42,
                        decoration: BoxDecoration(
                          color: bgColor,
                          borderRadius: BorderRadius.circular(21),
                          border: Border.all(color: borderColor),
                        ),
                        child: Stack(
                          alignment: Alignment.centerLeft,
                          children: [
                            if (!_dragging && _dragX == 0)
                              const Center(
                                child: Text(
                                  '向右拖动滑块对齐拼图',
                                  style: TextStyle(
                                      fontSize: 12, color: textMuted),
                                ),
                              ),
                            Positioned(
                              left: _dragX,
                              child: GestureDetector(
                                key: const Key('slider-thumb'),
                                onPanStart:
                                    (_submitting || _refreshing || _decoding || _autoSolving)
                                        ? null
                                        : (_) {
                                            _dragToken = _captchaToken;
                                            _userInteracted = true;
                                            final viewDelay = DateTime.now()
                                                .difference(_captchaLoadedAt)
                                                .inMilliseconds;
                                            _recorder?.start(viewDelay);
                                            setState(() {
                                              _dragging = true;
                                              _dragX = 0;
                                            });
                                          },
                                onPanUpdate:
                                    (_submitting || _refreshing || _decoding || _autoSolving)
                                        ? null
                                        : (details) {
                                            if (_dragToken != _captchaToken) {
                                              return;
                                            }
                                            _recorder?.update(details.delta.dx,
                                                details.delta.dy, maxSlideX);
                                            setState(() {
                                              _dragX = _recorder?.offsetX ?? 0;
                                            });
                                          },
                                onPanEnd:
                                    (_submitting || _refreshing || _decoding || _autoSolving)
                                        ? null
                                        : (_) {
                                            final token = _dragToken;
                                            _dragToken = -1;
                                            setState(() => _dragging = false);
                                            if (token != _captchaToken) {
                                              _recorder?.reset();
                                              setState(() => _dragX = 0);
                                              return;
                                            }
                                            final res = _recorder?.finish();
                                            if (res != null) {
                                              _lastSubmitWasAuto = false;
                                              _submitSlide(res, token);
                                            }
                                          },
                                onPanCancel: () {
                                  _dragToken = -1;
                                  _recorder?.reset();
                                  setState(() {
                                    _dragging = false;
                                    _dragX = 0;
                                  });
                                },
                                child: Container(
                                  width: 42,
                                  height: 42,
                                  decoration: const BoxDecoration(
                                    color: primaryColor,
                                    shape: BoxShape.circle,
                                  ),
                                  child: const Icon(
                                    Icons.arrow_forward_rounded,
                                    color: Colors.white,
                                    size: 20,
                                  ),
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
                ),
              if (!_blockedAccount && _errorMsg != null) ...[
                const SizedBox(height: 10),
                Text(
                  _errorMsg!,
                  style: const TextStyle(color: dangerColor, fontSize: 12),
                ),
              ],
              const SizedBox(height: 16),
              if (_blockedAccount)
                Align(
                  alignment: Alignment.centerRight,
                  child: FilledButton(
                    onPressed: () => Navigator.of(context).pop(),
                    child: const Text('我知道了'),
                  ),
                )
              else if (_errorKind == 'unknown')
                Wrap(
                  alignment: WrapAlignment.end,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    TextButton.icon(
                      onPressed: (_refreshing || _submitting)
                          ? null
                          : _refreshCaptcha,
                      icon: const Icon(Icons.refresh_rounded, size: 16),
                      label: const Text('换一张'),
                    ),
                    if (_pending.source == 'engine')
                      TextButton(
                        onPressed: _pauseEngineAndClose,
                        child: const Text('暂停监控'),
                      ),
                    if (_pending.source == 'engine' &&
                        _pending.backupCount > 0)
                      FilledButton(
                        onPressed: () => _cancelOrSkip(tryBackup: true),
                        child: const Text('尝试下一个备选'),
                      )
                    else
                      FilledButton(
                        onPressed: () => _cancelOrSkip(tryBackup: false),
                        child: const Text('关闭'),
                      ),
                  ],
                )
              else
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    TextButton.icon(
                      onPressed: (_refreshing || _submitting)
                          ? null
                          : _refreshCaptcha,
                      icon: const Icon(Icons.refresh_rounded, size: 16),
                      label: const Text('换一张'),
                    ),
                    Row(
                      children: [
                        if (_pending.source == 'engine' &&
                            _pending.backupCount > 0)
                          TextButton(
                            onPressed: _submitting
                                ? null
                                : () => _cancelOrSkip(tryBackup: true),
                            child: const Text('跳过此场地'),
                          ),
                        TextButton(
                          onPressed: _submitting
                              ? null
                              : () => _cancelOrSkip(tryBackup: false),
                          child: const Text('取消'),
                        ),
                      ],
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

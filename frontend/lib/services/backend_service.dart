import 'dart:async';
import 'dart:io';
import 'package:flutter/foundation.dart';

class BackendService {
  static final BackendService _instance = BackendService._();
  factory BackendService() => _instance;
  BackendService._();

  Process? _process;
  Completer<String>? _baseUrlCompleter;

  String get _exeName =>
      Platform.isWindows ? 'xjtu-venue-genius.exe' : 'xjtu-venue-genius';

  String? _findBackend() {
    final override = Platform.environment['XJTU_VENUE_BACKEND_EXE'];
    if (override != null && override.trim().isNotEmpty) {
      final f = File(override.trim());
      if (f.existsSync()) return f.path;
      return null;
    }

    final flutterDir = File(Platform.resolvedExecutable).parent;
    final sibling = File('${flutterDir.path}${Platform.pathSeparator}$_exeName');
    if (sibling.existsSync()) return sibling.path;

    var dir = flutterDir;
    for (var i = 0; i < 8; i++) {
      final candidate = File(
          '${dir.path}${Platform.pathSeparator}backend${Platform.pathSeparator}$_exeName');
      if (candidate.existsSync()) return candidate.path;
      dir = dir.parent;
    }

    final cwdCandidate = File(
        '${Directory.current.path}${Platform.pathSeparator}..${Platform.pathSeparator}backend${Platform.pathSeparator}$_exeName');
    if (cwdCandidate.existsSync()) return cwdCandidate.path;

    return null;
  }

  Future<String> ensureStarted() async {
    final envUrl = Platform.environment['VENUE_BACKEND_URL']?.trim();
    if (envUrl != null && envUrl.isNotEmpty) {
      return envUrl.replaceAll(RegExp(r'/+$'), '');
    }
    if (_baseUrlCompleter != null) {
      return _baseUrlCompleter!.future;
    }
    _baseUrlCompleter = Completer<String>();
    final path = _findBackend();
    if (path == null) {
      const fallback = 'http://127.0.0.1:18722';
      _baseUrlCompleter!.complete(fallback);
      return fallback;
    }

    try {
      _process = await Process.start(path, [], mode: ProcessStartMode.normal);
      _process!.stdout
          .transform(const SystemEncoding().decoder)
          .listen((chunk) {
        for (final line in chunk.split('\n')) {
          debugPrint('[backend] $line');
          if (!_baseUrlCompleter!.isCompleted && line.startsWith('PORT=')) {
            final port = int.tryParse(line.substring(5).trim());
            if (port != null) {
              _baseUrlCompleter!.complete('http://127.0.0.1:$port');
            }
          }
        }
      });
      _process!.stderr
          .transform(const SystemEncoding().decoder)
          .listen((s) => debugPrint('[backend-err] $s'));
      _process!.exitCode.then((code) {
        debugPrint('[BackendService] exited with code $code');
        if (_baseUrlCompleter != null && !_baseUrlCompleter!.isCompleted) {
          _baseUrlCompleter!
              .completeError('后端进程意外退出（exit code $code）');
        }
        _process = null;
      });
      return _baseUrlCompleter!.future.timeout(
        const Duration(seconds: 10),
        onTimeout: () => 'http://127.0.0.1:18722',
      );
    } catch (e) {
      if (!_baseUrlCompleter!.isCompleted) {
        _baseUrlCompleter!.completeError(e);
      }
      rethrow;
    }
  }

  void stop() {
    if (_process == null) return;
    try {
      _process!.kill(ProcessSignal.sigkill);
    } catch (_) {}
    _process = null;
  }
}

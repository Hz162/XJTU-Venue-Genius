import 'dart:async';
import 'dart:convert';
import 'package:http/http.dart' as http;

import '../models/event_models.dart';

class SseFrameParser {
  String _buffer = '';
  String _eventType = '';
  final List<String> _dataLines = [];

  List<BackendEvent> feed(String chunk) {
    _buffer += chunk.replaceAll('\r\n', '\n');
    final out = <BackendEvent>[];
    while (true) {
      final nl = _buffer.indexOf('\n');
      if (nl < 0) break;
      final line = _buffer.substring(0, nl);
      _buffer = _buffer.substring(nl + 1);

      if (line.isEmpty) {
        if (_dataLines.isNotEmpty) {
          final raw = _dataLines.join('\n');
          _dataLines.clear();
          final evType = _eventType;
          _eventType = '';
          try {
            final parsed = jsonDecode(raw);
            if (parsed is Map) {
              final map = Map<String, dynamic>.from(parsed);
              if ((map['type'] as String?)?.isEmpty ?? true) {
                map['type'] = evType;
              }
              out.add(BackendEvent.fromJson(map));
            }
          } catch (_) {}
        } else {
          _eventType = '';
        }
        continue;
      }
      if (line.startsWith(':')) continue;
      if (line.startsWith('event:')) {
        _eventType = line.substring(6).trim();
      } else if (line.startsWith('data:')) {
        _dataLines.add(line.substring(5).trimLeft());
      }
    }
    return out;
  }
}

class SseService {
  final String baseUrl;
  final _controller = StreamController<BackendEvent>.broadcast();
  http.Client? _client;
  bool _started = false;
  bool _disposed = false;

  SseService(this.baseUrl);

  Stream<BackendEvent> get events => _controller.stream;

  void start() {
    if (_disposed || _started) return;
    _started = true;
    _connectLoop();
  }

  Future<void> _connectLoop() async {
    while (!_disposed) {
      _client = http.Client();
      final parser = SseFrameParser();
      try {
        final req = http.Request('GET', Uri.parse('$baseUrl/api/events'));
        req.headers['Accept'] = 'text/event-stream';
        final resp = await _client!.send(req);
        if (resp.statusCode == 200) {
          await for (final chunk in resp.stream.transform(utf8.decoder)) {
            if (_disposed) break;
            for (final ev in parser.feed(chunk)) {
              if (!_controller.isClosed) {
                _controller.add(ev);
              }
            }
          }
        }
      } catch (_) {
      } finally {
        _client?.close();
        _client = null;
      }
      if (!_disposed) {
        await Future<void>.delayed(const Duration(seconds: 2));
      }
    }
  }

  void dispose() {
    _disposed = true;
    _client?.close();
    _controller.close();
  }
}

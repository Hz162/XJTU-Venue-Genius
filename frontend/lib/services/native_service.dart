import 'package:flutter/services.dart';

class NativeService {
  static const _channel = MethodChannel('com.xjtu.venue/native');

  Future<void> saveCurrentIme() async {
    try {
      await _channel.invokeMethod('saveCurrentIme');
    } catch (_) {}
  }

  Future<void> switchToEnglish() async {
    try {
      await _channel.invokeMethod('switchToEnglish');
    } catch (_) {}
  }

  Future<void> restoreIme() async {
    try {
      await _channel.invokeMethod('restoreIme');
    } catch (_) {}
  }

  Future<void> windowDrag() async {
    try {
      await _channel.invokeMethod('windowDrag');
    } catch (_) {}
  }

  Future<void> windowMinimize() async {
    try {
      await _channel.invokeMethod('windowMinimize');
    } catch (_) {}
  }

  Future<void> windowMaximize() async {
    try {
      await _channel.invokeMethod('windowMaximize');
    } catch (_) {}
  }

  Future<void> windowClose() async {
    try {
      await _channel.invokeMethod('windowClose');
    } catch (_) {}
  }

  Future<void> windowBringToFront() async {
    try {
      await _channel.invokeMethod('windowBringToFront');
    } catch (_) {}
  }

  Future<void> playAlertSound() async {
    try {
      await _channel.invokeMethod('playAlertSound');
    } catch (_) {}
  }

  Future<void> openExternalUrl(String url) async {
    if (url.trim().isEmpty) return;
    try {
      await _channel.invokeMethod('openExternalUrl', {'url': url});
    } catch (_) {}
  }
}

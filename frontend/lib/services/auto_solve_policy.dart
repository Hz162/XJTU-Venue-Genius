import 'api_service.dart';

class AutoSolvePolicy {
  AutoSolvePolicy._();

  static const _loopbackHosts = {'localhost', '127.0.0.1', '::1'};

  static bool isLocalhostUrl(String url) {
    final uri = Uri.tryParse(url);
    if (uri == null) return false;
    return _loopbackHosts.contains(uri.host.toLowerCase());
  }

  static Future<bool> enabled(ApiService api) async {
    if (!isLocalhostUrl(api.baseUrl)) return false;
    try {
      final health = await api.health();
      if (health['ok'] != true) return false;
      final settings = await api.getSettings();
      return settings.autoSolveCaptcha;
    } catch (_) {
      return false;
    }
  }
}

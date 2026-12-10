import 'dart:convert';
import 'dart:typed_data';
import 'package:http/http.dart' as http;

import '../models/event_models.dart';
import '../models/rule_models.dart';
import '../models/venue_models.dart';

class ApiException implements Exception {
  final int statusCode;
  final String message;

  const ApiException(this.statusCode, this.message);

  @override
  String toString() => message;
}

class AuthStatus {
  final bool loggedIn;
  final String account;
  final String rememberedAccount;
  final bool hasMemoryPassword;
  final bool hasSavedCredentials;
  final bool hasPayPassword;
  final int autoLoginFailCount;
  final bool autoLoginFallback;
  final String autoLoginError;
  final bool sessionAlive;
  final String oauthLoginUrl;

  const AuthStatus({
    this.loggedIn = false,
    this.account = '',
    this.rememberedAccount = '',
    this.hasMemoryPassword = false,
    this.hasSavedCredentials = false,
    this.hasPayPassword = false,
    this.autoLoginFailCount = 0,
    this.autoLoginFallback = false,
    this.autoLoginError = '',
    this.sessionAlive = false,
    this.oauthLoginUrl = '',
  });

  factory AuthStatus.fromJson(Map<String, dynamic> j) => AuthStatus(
        loggedIn: (j['loggedIn'] as bool?) ?? false,
        account: (j['account'] as String?) ?? '',
        rememberedAccount: (j['rememberedAccount'] as String?) ?? '',
        hasMemoryPassword: (j['hasMemoryPassword'] as bool?) ?? false,
        hasSavedCredentials: (j['hasSavedCredentials'] as bool?) ?? false,
        hasPayPassword: (j['hasPayPassword'] as bool?) ?? false,
        autoLoginFailCount: (j['autoLoginFailCount'] as num?)?.toInt() ?? 0,
        autoLoginFallback: (j['autoLoginFallback'] as bool?) ?? false,
        autoLoginError: (j['autoLoginError'] as String?) ?? '',
        sessionAlive: (j['sessionAlive'] as bool?) ?? false,
        oauthLoginUrl: (j['oauthLoginUrl'] as String?) ?? '',
      );
}

class VaultStatus {
  final bool hasLoginCredentials;
  final bool hasPayPassword;
  final int autoLoginFailCount;

  const VaultStatus({
    this.hasLoginCredentials = false,
    this.hasPayPassword = false,
    this.autoLoginFailCount = 0,
  });

  factory VaultStatus.fromJson(Map<String, dynamic> j) => VaultStatus(
        hasLoginCredentials: (j['hasLoginCredentials'] as bool?) ?? false,
        hasPayPassword: (j['hasPayPassword'] as bool?) ?? false,
        autoLoginFailCount: (j['autoLoginFailCount'] as num?)?.toInt() ?? 0,
      );
}

class LoginResponse {
  final String status;
  final String message;
  final bool isSafetyVerify;
  final List<Map<String, String>> choices;

  const LoginResponse({
    required this.status,
    this.message = '',
    this.isSafetyVerify = false,
    this.choices = const [],
  });

  factory LoginResponse.fromJson(Map<String, dynamic> j) => LoginResponse(
        status: (j['status'] as String?) ?? 'ok',
        message: (j['message'] as String?) ?? (j['reason'] as String?) ?? '',
        isSafetyVerify: (j['isSafetyVerify'] as bool?) ?? false,
        choices: ((j['choices'] as List?) ?? const [])
            .map((e) => Map<String, String>.from(
                (e as Map).map((k, v) => MapEntry(k.toString(), v.toString()))))
            .toList(),
      );
}

class SlotsResponse {
  final List<AreaSlot> slots;
  final String? notice;

  const SlotsResponse({required this.slots, this.notice});
}

class ApiService {
  final String baseUrl;
  final http.Client _client;
  final void Function(String message)? onUnauthorized;

  ApiService(this.baseUrl, {http.Client? client, this.onUnauthorized})
      : _client = client ?? http.Client();

  Uri _uri(String path, [Map<String, String>? query]) =>
      Uri.parse('$baseUrl$path').replace(queryParameters: query);

  dynamic _decodeOrThrow(http.Response resp, {bool isAuthRoute = false}) {
    final text = utf8.decode(resp.bodyBytes);
    dynamic decoded;
    if (text.trim().isNotEmpty) {
      try {
        decoded = jsonDecode(text);
      } catch (_) {
        decoded = {'message': text};
      }
    }
    if (resp.statusCode < 200 || resp.statusCode >= 300) {
      final msg = decoded is Map && decoded['message'] != null
          ? decoded['message'].toString()
          : '请求失败（HTTP ${resp.statusCode}）';
      final reqPath = resp.request?.url.path ?? '';
      if (resp.statusCode == 401 &&
          !isAuthRoute &&
          !reqPath.startsWith('/api/auth/')) {
        onUnauthorized?.call(msg);
      }
      throw ApiException(resp.statusCode, msg);
    }
    return decoded;
  }

  Future<Map<String, dynamic>> health() async {
    final r = await _client.get(_uri('/api/health'));
    return Map<String, dynamic>.from(_decodeOrThrow(r) as Map);
  }

  Future<AuthStatus> authStatus({bool probe = false}) async {
    final r = await _client
        .get(_uri('/api/auth/status', probe ? {'probe': '1'} : null));
    return AuthStatus.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r, isAuthRoute: true) as Map));
  }

  Future<LoginResponse> login(String account, String password,
      {String captcha = ''}) async {
    final r = await _client.post(
      _uri('/api/auth/login'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({
        'account': account,
        'password': password,
        'captcha': captcha,
      }),
    );
    return LoginResponse.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r, isAuthRoute: true) as Map));
  }

  Future<Uint8List> fetchAuthCaptcha() async {
    final r = await _client.get(_uri('/api/auth/captcha'));
    if (r.statusCode != 200) {
      throw ApiException(r.statusCode, '获取验证码失败');
    }
    return r.bodyBytes;
  }

  Future<Map<String, dynamic>> initMfa(String type) async {
    final r = await _client.post(
      _uri('/api/auth/mfa/init'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'type': type}),
    );
    return Map<String, dynamic>.from(
        _decodeOrThrow(r, isAuthRoute: true) as Map);
  }

  Future<void> sendMfaCode() async {
    final r = await _client.post(_uri('/api/auth/mfa/send'));
    _decodeOrThrow(r, isAuthRoute: true);
  }

  Future<LoginResponse> verifyMfaCode(String code,
      {bool trustDevice = true}) async {
    final r = await _client.post(
      _uri('/api/auth/mfa/verify'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'code': code, 'trustDevice': trustDevice}),
    );
    return LoginResponse.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r, isAuthRoute: true) as Map));
  }

  Future<LoginResponse> chooseAccount(String label) async {
    final r = await _client.post(
      _uri('/api/auth/account-choice'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'label': label}),
    );
    return LoginResponse.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r, isAuthRoute: true) as Map));
  }

  Future<void> logout() async {
    final r = await _client.post(_uri('/api/auth/logout'));
    _decodeOrThrow(r, isAuthRoute: true);
  }

  Future<List<Venue>> listVenues() async {
    final r = await _client.get(_uri('/api/venues'));
    final data = _decodeOrThrow(r);
    if (data is! List) {
      final message = data is Map ? data['notice'] ?? data['message'] : null;
      throw ApiException(
        r.statusCode,
        message is String && message.trim().isNotEmpty
            ? message
            : '场馆列表响应格式异常，请稍后重试',
      );
    }
    return data
        .map((e) => Venue.fromJson(Map<String, dynamic>.from(e as Map)))
        .toList();
  }

  Future<bool> toggleFavorite(int venueId) async {
    final r = await _client.post(_uri('/api/venues/$venueId/favorite'));
    final m = Map<String, dynamic>.from(_decodeOrThrow(r) as Map);
    return (m['favorite'] as bool?) ?? false;
  }

  Future<BookingLimitInfo> fetchBookingLimit(int venueId,
      {String venueName = ''}) async {
    final r = await _client.get(_uri('/api/venues/$venueId/booking-limit',
        venueName.isEmpty ? null : {'venueName': venueName}));
    final data = _decodeOrThrow(r);
    if (data is! Map || data['limit'] is! num) {
      throw const ApiException(502, '场馆连订上限响应格式异常');
    }
    return BookingLimitInfo.fromJson(Map<String, dynamic>.from(data));
  }

  Future<SlotsResponse> fetchSlots(int venueId, String date) async {
    final r =
        await _client.get(_uri('/api/venues/$venueId/slots', {'date': date}));
    final data = _decodeOrThrow(r);
    if (data is Map && data['notice'] != null) {
      return SlotsResponse(slots: const [], notice: data['notice'].toString());
    }
    if (data is! List) {
      throw ApiException(
          r.statusCode,
          data is Map && data['message'] != null
              ? data['message'].toString()
              : '场馆时段响应格式异常，请稍后重试');
    }
    return SlotsResponse(
      slots: data
          .map((e) => AreaSlot.fromJson(Map<String, dynamic>.from(e as Map)))
          .toList(),
    );
  }

  Future<PendingBooking> prepareBooking(
      int venueId, String venueName, String date, List<AreaSlot> slots) async {
    final r = await _client.post(
      _uri('/api/booking/prepare'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({
        'venueId': venueId,
        'venueName': venueName,
        'date': date,
        'slots': slots.map((e) => e.toJson()).toList(),
      }),
    );
    return PendingBooking.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<PendingBooking> refreshBookingCaptcha(String pendingId) async {
    final r =
        await _client.post(_uri('/api/booking/$pendingId/refresh-captcha'));
    return PendingBooking.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<SubmitOutcome> submitBooking(
      String pendingId, SliderResult slider) async {
    final r = await _client.post(
      _uri('/api/booking/$pendingId/submit'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode(slider.toJson()),
    );
    return SubmitOutcome.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<PendingBooking?> cancelOrSkipPending(String pendingId,
      {bool tryBackup = false}) async {
    final r = await _client.post(
      _uri('/api/booking/$pendingId/cancel'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'tryBackup': tryBackup}),
    );
    final m = Map<String, dynamic>.from(_decodeOrThrow(r) as Map);
    if (m['nextPending'] != null) {
      return PendingBooking.fromJson(
          Map<String, dynamic>.from(m['nextPending'] as Map));
    }
    return null;
  }

  Future<List<WatchRule>> listRules() async {
    final r = await _client.get(_uri('/api/rules'));
    final data = _decodeOrThrow(r);
    if (data is! List) return const [];
    return data
        .map((e) => WatchRule.fromJson(Map<String, dynamic>.from(e as Map)))
        .toList();
  }

  Future<WatchRule> createRule(WatchRule rule) async {
    final r = await _client.post(
      _uri('/api/rules'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode(rule.toJson()),
    );
    return WatchRule.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<WatchRule> updateRule(WatchRule rule) async {
    final r = await _client.put(
      _uri('/api/rules/${rule.id}'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode(rule.toJson()),
    );
    return WatchRule.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<void> deleteRule(String id) async {
    final r = await _client.delete(_uri('/api/rules/$id'));
    _decodeOrThrow(r);
  }

  Future<WatchRule> reconcileRule(String id) async {
    final r = await _client.post(_uri('/api/rules/$id/reconcile'));
    return WatchRule.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<WatchRule> confirmRuleNoOrder(String id) async {
    final r = await _client.post(
      _uri('/api/rules/$id/confirm-no-order'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'confirmNoOrder': true}),
    );
    return WatchRule.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<AppSettings> getSettings() async {
    final r = await _client.get(_uri('/api/settings'));
    return AppSettings.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<AppSettings> updateSettings(AppSettings settings) async {
    final r = await _client.put(
      _uri('/api/settings'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode(settings.toJson()),
    );
    return AppSettings.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<EngineStatus> startEngine() async {
    final r = await _client.post(_uri('/api/engine/start'));
    return EngineStatus.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<EngineStatus> stopEngine() async {
    final r = await _client.post(_uri('/api/engine/stop'));
    return EngineStatus.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<EngineStatus> engineStatus() async {
    final r = await _client.get(_uri('/api/engine/status'));
    return EngineStatus.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<OrderPage> listOrders({int page = 1, int pageSize = 20}) async {
    final r = await _client
        .get(_uri('/api/orders', {'page': '$page', 'pageSize': '$pageSize'}));
    return OrderPage.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<Map<String, dynamic>> cancelOrder(String orderId) async {
    final r = await _client.post(_uri('/api/orders/$orderId/cancel'));
    return Map<String, dynamic>.from(_decodeOrThrow(r) as Map);
  }

  Future<PayResult> payOrder(
    String orderId, {
    String payPassword = '',
    bool savePassword = false,
  }) async {
    final r = await _client.post(
      _uri('/api/orders/$orderId/pay'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({
        if (payPassword.isNotEmpty) 'payPassword': payPassword,
        'savePassword': savePassword,
      }),
    );
    return PayResult.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<VaultStatus> vaultStatus() async {
    final r = await _client.get(_uri('/api/vault/status'));
    return VaultStatus.fromJson(
        Map<String, dynamic>.from(_decodeOrThrow(r) as Map));
  }

  Future<bool> setPayPassword(String payPassword) async {
    final r = await _client.put(
      _uri('/api/vault/pay-password'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'payPassword': payPassword}),
    );
    final m = Map<String, dynamic>.from(_decodeOrThrow(r) as Map);
    return (m['hasPayPassword'] as bool?) ?? false;
  }
}

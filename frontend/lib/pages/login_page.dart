import 'dart:typed_data';
import 'package:flutter/material.dart';

import '../services/api_service.dart';
import '../services/native_service.dart';
import '../theme/app_theme.dart';
import '../widgets/window_bar.dart';
import 'mfa_page.dart';

class LoginPage extends StatefulWidget {
  final ApiService api;
  final NativeService native;
  final VoidCallback onLoginSuccess;

  const LoginPage({
    super.key,
    required this.api,
    required this.native,
    required this.onLoginSuccess,
  });

  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  final _accountCtrl = TextEditingController();
  final _passwordCtrl = TextEditingController();
  final _accountFocus = FocusNode();
  final _passwordFocus = FocusNode();

  bool _checkingSession = true;
  bool _submitting = false;
  bool _obscure = true;
  String? _fallbackNotice;
  String? _error;

  @override
  void initState() {
    super.initState();
    _accountFocus.addListener(_onImeFocus);
    _passwordFocus.addListener(_onImeFocus);
    _probeExistingSession();
  }

  void _onImeFocus() {
    if (_accountFocus.hasFocus || _passwordFocus.hasFocus) {
      widget.native.saveCurrentIme();
      widget.native.switchToEnglish();
    } else {
      widget.native.restoreIme();
    }
  }

  @override
  void dispose() {
    _accountCtrl.dispose();
    _passwordCtrl.dispose();
    _accountFocus.dispose();
    _passwordFocus.dispose();
    super.dispose();
  }

  Future<void> _probeExistingSession() async {
    try {
      final st = await widget.api.authStatus(probe: true);
      if (!mounted) return;
      if (st.rememberedAccount.isNotEmpty) {
        _accountCtrl.text = st.rememberedAccount;
      }
      if (st.loggedIn && st.sessionAlive) {
        widget.onLoginSuccess();
        return;
      }
      if (st.autoLoginFallback) {
        _fallbackNotice = st.autoLoginError.isNotEmpty
            ? st.autoLoginError
            : '自动登录未成功，已切换为手动登录';
      }
    } catch (_) {
    } finally {
      if (mounted) setState(() => _checkingSession = false);
    }
  }

  Future<void> _submit({String captcha = ''}) async {
    final acc = _accountCtrl.text.trim();
    final pwd = _passwordCtrl.text;
    if (acc.isEmpty || pwd.isEmpty) {
      setState(() => _error = '请输入学号和密码');
      return;
    }
    setState(() {
      _submitting = true;
      _error = null;
    });

    try {
      final res = await widget.api.login(acc, pwd, captcha: captcha);
      if (!mounted) return;
      switch (res.status) {
        case 'ok':
          widget.onLoginSuccess();
          return;
        case 'mfa_needed':
          setState(() => _submitting = false);
          await Navigator.of(context).push(
            MaterialPageRoute<bool>(
              builder: (_) => MfaPage(
                api: widget.api,
                native: widget.native,
                isSafetyVerify: res.isSafetyVerify,
                reason: res.message,
                onVerified: widget.onLoginSuccess,
              ),
            ),
          );
          return;
        case 'captcha_needed':
          setState(() => _submitting = false);
          final code = await _showCasCaptchaDialog(res.message);
          if (code != null && code.isNotEmpty && mounted) {
            await _submit(captcha: code);
          }
          return;
        case 'account_choice_needed':
          setState(() => _submitting = false);
          final chosen = await _showAccountChoiceDialog(res.choices);
          if (chosen != null && chosen.isNotEmpty && mounted) {
            await widget.api.chooseAccount(chosen);
            widget.onLoginSuccess();
          }
          return;
      }
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = e.toString());
    } finally {
      if (mounted) setState(() => _submitting = false);
    }
  }

  Future<String?> _showCasCaptchaDialog(String message) async {
    Uint8List? imgBytes;
    try {
      imgBytes = await widget.api.fetchAuthCaptcha();
    } catch (_) {}
    if (!mounted) return null;
    final ctrl = TextEditingController();
    return showDialog<String>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => AlertDialog(
          title: const Text('请输入登录验证码'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (message.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Text(message,
                      style: const TextStyle(fontSize: 12, color: textMuted)),
                ),
              Row(
                children: [
                  if (imgBytes != null && imgBytes!.isNotEmpty)
                    ClipRRect(
                      borderRadius: BorderRadius.circular(6),
                      child: Image.memory(imgBytes!,
                          width: 120, height: 42, fit: BoxFit.cover),
                    )
                  else
                    const SizedBox(
                        width: 120,
                        height: 42,
                        child: Center(child: Text('加载失败'))),
                  const SizedBox(width: 8),
                  TextButton(
                    onPressed: () async {
                      try {
                        final fresh = await widget.api.fetchAuthCaptcha();
                        setDialogState(() => imgBytes = fresh);
                      } catch (_) {}
                    },
                    child: const Text('换一张'),
                  ),
                ],
              ),
              const SizedBox(height: 12),
              TextField(
                controller: ctrl,
                autofocus: true,
                decoration: const InputDecoration(labelText: '图形验证码'),
                onSubmitted: (v) => Navigator.pop(ctx, v.trim()),
              ),
            ],
          ),
          actions: [
            TextButton(
                onPressed: () => Navigator.pop(ctx), child: const Text('取消')),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, ctrl.text.trim()),
              child: const Text('提交'),
            ),
          ],
        ),
      ),
    );
  }

  Future<String?> _showAccountChoiceDialog(List<Map<String, String>> choices) {
    return showDialog<String>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => SimpleDialog(
        title: const Text('请选择登录身份'),
        children: choices
            .map((c) => SimpleDialogOption(
                  onPressed: () => Navigator.pop(ctx, c['label'] ?? ''),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(vertical: 6),
                    child: Text(c['name'] ?? c['label'] ?? ''),
                  ),
                ))
            .toList(),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Column(
        children: [
          WindowBar(
            native: widget.native,
            leading: const Padding(
              padding: EdgeInsets.symmetric(horizontal: 14),
              child: Row(
                children: [
                  Icon(Icons.sports_tennis_rounded,
                      size: 18, color: primaryColor),
                  SizedBox(width: 8),
                  Text(
                    'XJTU Venue Genius',
                    style: TextStyle(fontWeight: FontWeight.w700, fontSize: 14),
                  ),
                ],
              ),
            ),
          ),
          Expanded(
            child: Center(
              child: _checkingSession
                  ? const Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        CircularProgressIndicator(),
                        SizedBox(height: 12),
                        Text('正在检查已有登录会话...',
                            style: TextStyle(color: textMuted)),
                      ],
                    )
                  : SizedBox(
                      width: 390,
                      child: Card(
                        child: Padding(
                          padding: const EdgeInsets.all(28),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              const Row(
                                children: [
                                  Icon(Icons.sports_tennis_rounded,
                                      size: 28, color: primaryColor),
                                  SizedBox(width: 10),
                                  Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        '西交体育场馆预约助手',
                                        style: TextStyle(
                                          fontSize: 18,
                                          fontWeight: FontWeight.w700,
                                          color: textPrimary,
                                        ),
                                      ),
                                      Text(
                                        '使用西安交通大学统一身份认证登录',
                                        style: TextStyle(
                                            fontSize: 12, color: textMuted),
                                      ),
                                    ],
                                  ),
                                ],
                              ),
                              const SizedBox(height: 22),
                              if (_fallbackNotice != null) ...[
                                Container(
                                  margin: const EdgeInsets.only(bottom: 12),
                                  padding: const EdgeInsets.all(10),
                                  decoration: BoxDecoration(
                                    color: warningColor.withValues(alpha: 0.12),
                                    borderRadius: BorderRadius.circular(8),
                                    border: Border.all(
                                        color: warningColor.withValues(
                                            alpha: 0.4)),
                                  ),
                                  child: Row(
                                    children: [
                                      const Icon(Icons.warning_amber_rounded,
                                          size: 16, color: warningColor),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Text(
                                          _fallbackNotice!,
                                          style: const TextStyle(
                                              color: textPrimary, fontSize: 12),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ],
                              TextField(
                                key: const Key('login-account'),
                                controller: _accountCtrl,
                                focusNode: _accountFocus,
                                decoration: const InputDecoration(
                                  labelText: 'NetID / 学号 / 手机号',
                                  prefixIcon: Icon(Icons.person_outline,
                                      size: 18),
                                ),
                              ),
                              const SizedBox(height: 12),
                              TextField(
                                key: const Key('login-password'),
                                controller: _passwordCtrl,
                                focusNode: _passwordFocus,
                                obscureText: _obscure,
                                decoration: InputDecoration(
                                  labelText: '密码（本地加密持久化存储）',
                                  prefixIcon:
                                      const Icon(Icons.lock_outline, size: 18),
                                  suffixIcon: IconButton(
                                    icon: Icon(
                                      _obscure
                                          ? Icons.visibility_off_outlined
                                          : Icons.visibility_outlined,
                                      size: 18,
                                    ),
                                    onPressed: () =>
                                        setState(() => _obscure = !_obscure),
                                  ),
                                ),
                                onSubmitted: (_) => _submit(),
                              ),
                              if (_error != null) ...[
                                const SizedBox(height: 10),
                                Container(
                                  padding: const EdgeInsets.all(10),
                                  decoration: BoxDecoration(
                                    color: dangerColor.withValues(alpha: 0.08),
                                    borderRadius: BorderRadius.circular(8),
                                  ),
                                  child: Text(
                                    _error!,
                                    style: const TextStyle(
                                        color: dangerColor, fontSize: 12),
                                  ),
                                ),
                              ],
                              const SizedBox(height: 18),
                              FilledButton(
                                key: const Key('login-submit'),
                                onPressed: _submitting ? null : () => _submit(),
                                child: Text(_submitting ? '登录中...' : '登录'),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
            ),
          ),
        ],
      ),
    );
  }
}

import 'dart:async';
import 'package:flutter/material.dart';

import '../services/api_service.dart';
import '../services/native_service.dart';
import '../theme/app_theme.dart';
import '../widgets/window_bar.dart';

class MfaPage extends StatefulWidget {
  final ApiService api;
  final NativeService native;
  final bool isSafetyVerify;
  final String reason;
  final VoidCallback onVerified;

  const MfaPage({
    super.key,
    required this.api,
    required this.native,
    required this.isSafetyVerify,
    required this.reason,
    required this.onVerified,
  });

  @override
  State<MfaPage> createState() => _MfaPageState();
}

class _MfaPageState extends State<MfaPage> {
  String _mfaType = 'securephone';
  String _target = '';
  bool _loading = true;
  bool _sending = false;
  bool _verifying = false;
  bool _trustDevice = true;
  int _cooldown = 0;
  Timer? _timer;
  String? _error;
  final _codeCtrl = TextEditingController();
  final _focusNode = FocusNode();

  @override
  void initState() {
    super.initState();
    _focusNode.addListener(_onFocusChanged);
    _initMfa();
  }

  void _onFocusChanged() {
    if (_focusNode.hasFocus) {
      widget.native.saveCurrentIme();
      widget.native.switchToEnglish();
    } else {
      widget.native.restoreIme();
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _focusNode.dispose();
    _codeCtrl.dispose();
    super.dispose();
  }

  Future<void> _initMfa() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final res = await widget.api.initMfa(_mfaType);
      if (!mounted) return;
      setState(() {
        _target = (res['target'] as String?) ?? '';
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _sendCode() async {
    if (_sending || _cooldown > 0) return;
    setState(() {
      _sending = true;
      _error = null;
    });
    try {
      await widget.api.sendMfaCode();
      if (!mounted) return;
      setState(() {
        _sending = false;
        _cooldown = 60;
      });
      _timer?.cancel();
      _timer = Timer.periodic(const Duration(seconds: 1), (t) {
        if (!mounted) {
          t.cancel();
          return;
        }
        setState(() {
          if (_cooldown > 1) {
            _cooldown--;
          } else {
            _cooldown = 0;
            t.cancel();
          }
        });
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _sending = false;
        _error = e.toString();
      });
    }
  }

  Future<void> _verify() async {
    final code = _codeCtrl.text.trim();
    if (code.isEmpty) {
      setState(() => _error = '请输入验证码');
      return;
    }
    setState(() {
      _verifying = true;
      _error = null;
    });
    try {
      var res =
          await widget.api.verifyMfaCode(code, trustDevice: _trustDevice);
      if (!mounted) return;
      if (res.status == 'account_choice_needed' && res.choices.isNotEmpty) {
        final chosen = await showDialog<String>(
          context: context,
          barrierDismissible: false,
          builder: (ctx) => SimpleDialog(
            title: const Text('选择账户身份'),
            children: res.choices
                .map((c) => SimpleDialogOption(
                      onPressed: () => Navigator.pop(ctx, c['label'] ?? ''),
                      child: Text(c['name'] ?? c['label'] ?? ''),
                    ))
                .toList(),
          ),
        );
        if (chosen != null && chosen.isNotEmpty) {
          res = await widget.api.chooseAccount(chosen);
          if (!mounted) return;
        } else {
          setState(() => _verifying = false);
          return;
        }
      }
      if (res.status != 'ok') {
        setState(() {
          _verifying = false;
          _error = res.message.isNotEmpty
              ? res.message
              : '二次认证未完成（${res.status}），请重试';
        });
        return;
      }
      widget.onVerified();
      if (mounted && Navigator.canPop(context)) {
        Navigator.pop(context, true);
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _verifying = false;
        _error = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Column(
        children: [
          WindowBar(
            native: widget.native,
            leading: Row(
              children: [
                IconButton(
                  icon: const Icon(Icons.arrow_back_rounded, size: 18),
                  onPressed: () => Navigator.maybePop(context),
                ),
                Text(
                  widget.isSafetyVerify ? '二次安全认证' : 'MFA 两步验证',
                  style: const TextStyle(
                      fontWeight: FontWeight.w700, fontSize: 14),
                ),
              ],
            ),
          ),
          Expanded(
            child: Center(
              child: SizedBox(
                width: 400,
                child: Card(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Text(
                          widget.isSafetyVerify ? '二次安全认证' : '两步验证',
                          style: const TextStyle(
                            fontSize: 20,
                            fontWeight: FontWeight.w700,
                            color: textPrimary,
                          ),
                        ),
                        const SizedBox(height: 6),
                        Text(
                          widget.reason.isNotEmpty
                              ? widget.reason
                              : '请选择验证方式并输入收到的验证码',
                          style: const TextStyle(color: textMuted, fontSize: 13),
                        ),
                        const SizedBox(height: 16),
                        SegmentedButton<String>(
                          segments: const [
                            ButtonSegment(
                                value: 'securephone', label: Text('手机短信')),
                            ButtonSegment(
                                value: 'secureemail', label: Text('安全邮箱')),
                          ],
                          selected: {_mfaType},
                          onSelectionChanged: (s) {
                            setState(() => _mfaType = s.first);
                            _initMfa();
                          },
                        ),
                        const SizedBox(height: 14),
                        if (_loading)
                          const Center(
                            child: Padding(
                              padding: EdgeInsets.all(16),
                              child: CircularProgressIndicator(),
                            ),
                          )
                        else ...[
                          Text(
                            '接收目标：${_target.isEmpty ? '（未获取到）' : _target}',
                            style: const TextStyle(
                                fontSize: 13, color: textPrimary),
                          ),
                          const SizedBox(height: 12),
                          Row(
                            children: [
                              Expanded(
                                child: TextField(
                                  key: const Key('mfa-code'),
                                  controller: _codeCtrl,
                                  focusNode: _focusNode,
                                  decoration: const InputDecoration(
                                    labelText: '验证码',
                                    hintText: '输入 6 位验证码',
                                  ),
                                  onSubmitted: (_) => _verify(),
                                ),
                              ),
                              const SizedBox(width: 8),
                              OutlinedButton(
                                onPressed: (_sending || _cooldown > 0)
                                    ? null
                                    : _sendCode,
                                child: Text(
                                  _cooldown > 0
                                      ? '${_cooldown}s'
                                      : (_sending ? '发送中' : '发送验证码'),
                                ),
                              ),
                            ],
                          ),
                          const SizedBox(height: 8),
                          CheckboxListTile(
                            value: _trustDevice,
                            onChanged: (v) =>
                                setState(() => _trustDevice = v ?? true),
                            title: const Text('信任此设备',
                                style: TextStyle(fontSize: 13)),
                            contentPadding: EdgeInsets.zero,
                            controlAffinity: ListTileControlAffinity.leading,
                            dense: true,
                          ),
                        ],
                        if (_error != null) ...[
                          const SizedBox(height: 8),
                          Text(_error!,
                              style: const TextStyle(
                                  color: dangerColor, fontSize: 12)),
                        ],
                        const SizedBox(height: 14),
                        FilledButton(
                          key: const Key('mfa-submit'),
                          onPressed: (_loading || _verifying) ? null : _verify,
                          child: Text(_verifying ? '验证中...' : '确认验证'),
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

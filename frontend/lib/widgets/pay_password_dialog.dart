import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/venue_models.dart';
import '../services/api_service.dart';
import '../theme/app_theme.dart';

class PayPasswordDialogResult {
  final String pin;
  final bool savePassword;
  final bool cleared;

  const PayPasswordDialogResult({
    this.pin = '',
    this.savePassword = true,
    this.cleared = false,
  });
}

Future<PayPasswordDialogResult?> showPayPasswordDialog(
  BuildContext context, {
  required String title,
  String subtitle = '密码使用 AES-256-GCM 本地加密保存，仅用于校园一卡通自动付款。',
  bool allowClear = false,
  bool showSaveCheckbox = false,
}) {
  return showDialog<PayPasswordDialogResult>(
    context: context,
    builder: (_) => _PayPasswordDialog(
      title: title,
      subtitle: subtitle,
      allowClear: allowClear,
      showSaveCheckbox: showSaveCheckbox,
    ),
  );
}

class _PayPasswordDialog extends StatefulWidget {
  final String title;
  final String subtitle;
  final bool allowClear;
  final bool showSaveCheckbox;

  const _PayPasswordDialog({
    required this.title,
    required this.subtitle,
    required this.allowClear,
    required this.showSaveCheckbox,
  });

  @override
  State<_PayPasswordDialog> createState() => _PayPasswordDialogState();
}

class _PayPasswordDialogState extends State<_PayPasswordDialog> {
  final _ctrl = TextEditingController();
  bool _saveChecked = true;
  bool _obscure = true;
  String? _errText;

  @override
  void dispose() {
    _ctrl.clear();
    _ctrl.dispose();
    super.dispose();
  }

  void _submit() {
    final v = _ctrl.text.trim();
    if (v.length != 6) {
      setState(() => _errText = '请输入完整的 6 位数字密码');
      return;
    }
    Navigator.pop(
      context,
      PayPasswordDialogResult(pin: v, savePassword: _saveChecked),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: Text(
        widget.title,
        style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700),
      ),
      content: SizedBox(
        width: 340,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              widget.subtitle,
              style: const TextStyle(fontSize: 12, color: textMuted),
            ),
            const SizedBox(height: 12),
            TextField(
              key: const Key('pay-password-input'),
              controller: _ctrl,
              obscureText: _obscure,
              autofocus: true,
              maxLength: 6,
              keyboardType: TextInputType.number,
              inputFormatters: [FilteringTextInputFormatter.digitsOnly],
              decoration: InputDecoration(
                labelText: '6 位校园卡交易密码',
                counterText: '',
                errorText: _errText,
                prefixIcon: const Icon(Icons.pin_outlined, size: 18),
                suffixIcon: IconButton(
                  icon: Icon(
                    _obscure
                        ? Icons.visibility_off_outlined
                        : Icons.visibility_outlined,
                    size: 18,
                  ),
                  onPressed: () => setState(() => _obscure = !_obscure),
                ),
              ),
              onSubmitted: (_) => _submit(),
            ),
            if (widget.showSaveCheckbox) ...[
              const SizedBox(height: 6),
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                dense: true,
                controlAffinity: ListTileControlAffinity.leading,
                value: _saveChecked,
                title: const Text(
                  '本地加密保存，后续自动付款免输',
                  style: TextStyle(fontSize: 12),
                ),
                onChanged: (v) => setState(() => _saveChecked = v ?? true),
              ),
            ],
          ],
        ),
      ),
      actions: [
        if (widget.allowClear)
          TextButton(
            onPressed: () => Navigator.pop(
              context,
              const PayPasswordDialogResult(cleared: true),
            ),
            child: const Text(
              '清空已存密码',
              style: TextStyle(color: dangerColor),
            ),
          ),
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          key: const Key('pay-password-confirm'),
          onPressed: _submit,
          child: const Text('确认'),
        ),
      ],
    );
  }
}

/// Interactive helper that prompts for a 6-digit PIN to complete an unpaid order.
Future<PayResult?> promptAndPayOrder(
  BuildContext context, {
  required ApiService api,
  required String orderId,
  required String promptMessage,
}) async {
  final input = await showPayPasswordDialog(
    context,
    title: '输入一卡通支付密码',
    subtitle: promptMessage,
    showSaveCheckbox: true,
  );
  if (input == null || input.pin.length != 6) return null;
  return api.payOrder(
    orderId,
    payPassword: input.pin,
    savePassword: input.savePassword,
  );
}

import 'dart:async';
import 'package:flutter/material.dart';

import '../models/event_models.dart';
import '../models/rule_models.dart';
import '../models/venue_models.dart';
import '../models/booking_slots.dart';
import '../services/api_service.dart';
import '../theme/app_theme.dart';
import '../widgets/pay_password_dialog.dart';
import '../widgets/rule_editor_dialog.dart';

class MonitorPage extends StatefulWidget {
  final ApiService api;
  final EngineStatus engineStatus;
  final void Function(EngineStatus status) onStatusChanged;
  final AppSettings? settings;
  final ValueChanged<AppSettings>? onSettingsChanged;
  final int refreshSignal;
  final WatchRule? pendingDraftRule;
  final VoidCallback? onDraftConsumed;

  const MonitorPage({
    super.key,
    required this.api,
    required this.engineStatus,
    required this.onStatusChanged,
    this.settings,
    this.onSettingsChanged,
    this.refreshSignal = 0,
    this.pendingDraftRule,
    this.onDraftConsumed,
  });

  @override
  State<MonitorPage> createState() => _MonitorPageState();
}

class _MonitorPageState extends State<MonitorPage> {
  List<WatchRule> _rules = [];
  List<Venue> _venues = [];
  AppSettings _settings = const AppSettings();
  bool _hasPayPassword = false;
  bool _loading = true;
  bool _togglingEngine = false;
  String? _reconcilingRuleId;
  Timer? _countdownTicker;
  DateTime _now = DateTime.now();

  @override
  void initState() {
    super.initState();
    if (widget.settings != null) {
      _settings = widget.settings!;
    }
    _loadAll();
    _countdownTicker = Timer.periodic(const Duration(milliseconds: 100), (_) {
      if (!mounted) return;
      if (widget.engineStatus.nextSprint != null) {
        setState(() => _now = DateTime.now());
      }
    });
  }

  @override
  void didUpdateWidget(covariant MonitorPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.settings != null && widget.settings != oldWidget.settings) {
      _settings = widget.settings!;
    }
    if (widget.refreshSignal != oldWidget.refreshSignal) {
      _reloadRules();
    }
    if (widget.pendingDraftRule != null &&
        widget.pendingDraftRule != oldWidget.pendingDraftRule) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && widget.pendingDraftRule != null) {
          final draft = widget.pendingDraftRule!;
          widget.onDraftConsumed?.call();
          _openEditor(initial: draft, isNew: true);
        }
      });
    }
  }

  Future<void> _reloadRules() async {
    try {
      final results = await Future.wait([
        widget.api.listRules(),
        widget.api.vaultStatus().catchError(
              (_) => VaultStatus(hasPayPassword: _hasPayPassword),
            ),
      ]);
      if (mounted) {
        setState(() {
          _rules = results[0] as List<WatchRule>;
          _hasPayPassword = (results[1] as VaultStatus).hasPayPassword;
        });
      }
    } catch (_) {}
  }

  @override
  void dispose() {
    _countdownTicker?.cancel();
    super.dispose();
  }

  Future<void> _loadAll() async {
    setState(() => _loading = true);
    try {
      final results = await Future.wait([
        widget.api.listRules(),
        // A venue notice must not hide locally saved rules and settings.
        widget.api.listVenues().catchError((_) => <Venue>[]),
        widget.api.getSettings(),
        widget.api.vaultStatus().catchError((_) => const VaultStatus()),
      ]);
      if (!mounted) return;
      setState(() {
        _rules = results[0] as List<WatchRule>;
        _venues = results[1] as List<Venue>;
        _settings = results[2] as AppSettings;
        _hasPayPassword = (results[3] as VaultStatus).hasPayPassword;
        _loading = false;
      });
      if (widget.pendingDraftRule != null) {
        final draft = widget.pendingDraftRule!;
        widget.onDraftConsumed?.call();
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted) _openEditor(initial: draft, isNew: true);
        });
      }
    } catch (_) {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _openEditor({WatchRule? initial, bool isNew = false}) async {
    final result = await showDialog<WatchRule>(
      context: context,
      builder: (_) => RuleEditorDialog(
        venues: _venues,
        initialRule: initial,
        loadSchedule: widget.api.fetchSlots,
        loadNamedBookingLimit: (venueId, venueName) =>
            widget.api.fetchBookingLimit(venueId, venueName: venueName),
      ),
    );
    if (result == null) return;
    try {
      final saved = (isNew || result.id.isEmpty)
          ? await widget.api.createRule(result)
          : await widget.api.updateRule(result);
      if (!mounted) return;
      setState(() {
        final idx = _rules.indexWhere((r) => r.id == saved.id);
        if (idx >= 0) {
          _rules[idx] = saved;
        } else {
          _rules.add(saved);
        }
      });
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('保存规则失败：$e')));
      }
    }
  }

  Future<void> _toggleRule(WatchRule r, bool enabled) async {
    try {
      final updated = await widget.api.updateRule(r.copyWith(enabled: enabled));
      if (!mounted) return;
      setState(() {
        final idx = _rules.indexWhere((e) => e.id == updated.id);
        if (idx >= 0) _rules[idx] = updated;
      });
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('更新失败：$e')));
      }
    }
  }

  Future<void> _deleteRule(WatchRule r) async {
    try {
      await widget.api.deleteRule(r.id);
      if (!mounted) return;
      setState(() => _rules.removeWhere((e) => e.id == r.id));
    } catch (error) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('删除失败：$error')));
      }
    }
  }

  Future<void> _confirmRuleNoOrder(WatchRule rule) async {
    if (_reconcilingRuleId != null) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('确认本次提交没有生成订单'),
        content: Text(
          '请先在学校的订单页刷新并核对「${rule.name}」的日期、场地和时段。'
          '只有确认本次未生成任何对应订单，才可以解除结果待确认状态。\n\n'
          '程序会再查询一次；已知待付款订单不会被清除，须付款或取消后核对。'
          '解除后仍需由你启动监控，不会立即重新下单。',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('返回核对'),
          ),
          FilledButton(
            key: const Key('confirm-no-order-submit'),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('已核实，本次没有订单'),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    await _reconcileRule(rule, confirmNoOrder: true);
  }

  Future<void> _reconcileRule(WatchRule rule,
      {bool confirmNoOrder = false}) async {
    if (_reconcilingRuleId != null) return;
    setState(() => _reconcilingRuleId = rule.id);
    try {
      final updated = confirmNoOrder
          ? await widget.api.confirmRuleNoOrder(rule.id)
          : await widget.api.reconcileRule(rule.id);
      if (!mounted) return;
      setState(() {
        _rules = _rules.map((r) => r.id == updated.id ? updated : r).toList();
      });
      final status = await widget.api.engineStatus();
      if (mounted) widget.onStatusChanged(status);
    } catch (error) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('核对未完成：$error')));
      }
    } finally {
      if (mounted) setState(() => _reconcilingRuleId = null);
    }
  }

  Future<void> _toggleEngine() async {
    if (_togglingEngine) return;
    setState(() => _togglingEngine = true);
    try {
      final st = widget.engineStatus.isRunning
          ? await widget.api.stopEngine()
          : await widget.api.startEngine();
      widget.onStatusChanged(st);
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _togglingEngine = false);
    }
  }

  Future<void> _updateSettings(AppSettings next) async {
    final prev = _settings;
    setState(() => _settings = next);
    widget.onSettingsChanged?.call(next);
    try {
      final saved = await widget.api.updateSettings(next);
      if (mounted) {
        setState(() => _settings = saved);
        widget.onSettingsChanged?.call(saved);
      }
    } catch (e) {
      if (mounted) {
        setState(() => _settings = prev);
        widget.onSettingsChanged?.call(prev);
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('保存设置失败：$e')));
      }
    }
  }

  Future<void> _openPayPasswordSetup() async {
    final res = await showPayPasswordDialog(
      context,
      title: _hasPayPassword ? '修改或清空一卡通支付密码' : '设置一卡通支付密码',
      allowClear: _hasPayPassword,
    );
    if (res == null) return;
    try {
      final pinToSet = res.cleared ? '' : res.pin;
      final hasPin = await widget.api.setPayPassword(pinToSet);
      if (!mounted) return;
      setState(() => _hasPayPassword = hasPin);
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(hasPin ? '支付密码已本地加密保存' : '已清空本地保存的支付密码')),
      );
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('保存支付密码失败：$e')));
      }
    }
  }

  String _formatCountdown(SprintCountdown sp) {
    final target = sp.probeStartsAt ?? sp.releaseAt;
    final ms = target != null
        ? target.difference(_now).inMilliseconds
        : sp.remainingMs;
    if (ms <= 0) return '正在探测 / 冲刺';
    final totalSec = ms ~/ 1000;
    final h = (totalSec ~/ 3600).toString().padLeft(2, '0');
    final m = ((totalSec % 3600) ~/ 60).toString().padLeft(2, '0');
    final s = (totalSec % 60).toString().padLeft(2, '0');
    return '$h:$m:$s';
  }

  String _beijingClock(DateTime? value) {
    if (value == null) return '—';
    final bj = value.toUtc().add(const Duration(hours: 8));
    return '${bj.hour.toString().padLeft(2, '0')}:${bj.minute.toString().padLeft(2, '0')}:${bj.second.toString().padLeft(2, '0')}';
  }

  @override
  Widget build(BuildContext context) {
    final st = widget.engineStatus;
    final nextSprint = st.nextSprint;

    return Padding(
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (!st.hasMemoryPassword)
            Container(
              margin: const EdgeInsets.only(bottom: 10),
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              decoration: BoxDecoration(
                color: warningColor.withValues(alpha: 0.1),
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: warningColor.withValues(alpha: 0.35)),
              ),
              child: const Row(
                children: [
                  Icon(
                    Icons.info_outline_rounded,
                    size: 16,
                    color: warningColor,
                  ),
                  SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      '当前通过本地 Cookie 恢复会话（无内存密码）：若挂机期间 CAS 与场馆 Cookie 双双失效，将弹窗提醒重新登录。',
                      style: TextStyle(fontSize: 12, color: textPrimary),
                    ),
                  ),
                ],
              ),
            ),
          if (_settings.autoPay && !_hasPayPassword)
            Container(
              key: const Key('missing-pay-pin-banner'),
              margin: const EdgeInsets.only(bottom: 10),
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              decoration: BoxDecoration(
                color: warningColor.withValues(alpha: 0.1),
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: warningColor.withValues(alpha: 0.35)),
              ),
              child: Row(
                children: [
                  const Icon(
                    Icons.lock_open_rounded,
                    size: 16,
                    color: warningColor,
                  ),
                  const SizedBox(width: 8),
                  const Expanded(
                    child: Text(
                      '已开启「自动付款」但尚未预存 6 位校园卡交易密码：遇到需密订单（≥ 服务端免密限额）将暂停并弹窗等待手输。建议提前加密保存以实现无人值守全闭环。',
                      style: TextStyle(fontSize: 12, color: textPrimary),
                    ),
                  ),
                  TextButton(
                    onPressed: _openPayPasswordSetup,
                    child: const Text('立即设置', style: TextStyle(fontSize: 12)),
                  ),
                ],
              ),
            ),
          Card(
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      FilledButton.icon(
                        key: const Key('engine-toggle'),
                        onPressed: _togglingEngine ? null : _toggleEngine,
                        style: FilledButton.styleFrom(
                          backgroundColor:
                              st.isRunning ? dangerColor : primaryColor,
                        ),
                        icon: Icon(
                          st.isRunning
                              ? Icons.stop_rounded
                              : Icons.play_arrow_rounded,
                        ),
                        label: Text(st.isRunning ? '停止监控/冲刺' : '启动监控/冲刺'),
                      ),
                      const SizedBox(width: 16),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              '状态：${_stateLabel(st.state)}  ·  已轮询 ${st.pollCount} 次  ·  启用规则 ${st.activeRuleCount} 条',
                              style: const TextStyle(
                                fontWeight: FontWeight.w600,
                                fontSize: 13,
                              ),
                            ),
                            if (nextSprint != null)
                              Text(
                                '下一次冲刺：${nextSprint.ruleName} (${nextSprint.targetDate})  探测倒计时 ${_formatCountdown(nextSprint)}',
                                style: const TextStyle(
                                  fontSize: 13,
                                  color: primaryColor,
                                  fontWeight: FontWeight.w700,
                                ),
                              ),
                            Text(
                              st.clockEstimate.description,
                              style: const TextStyle(
                                fontSize: 12,
                                color: textMuted,
                              ),
                            ),
                            if (nextSprint != null) ...[
                              Text(
                                  '北京时间：本机放号点 ${_beijingClock(nextSprint.releaseAt)} · HTTP 估算点 ${_beijingClock(nextSprint.estimatedReleaseAt)} · 探测开始 ${_beijingClock(nextSprint.probeStartsAt)}',
                                  style: const TextStyle(
                                      fontSize: 12, color: textMuted)),
                              Text(
                                  nextSprint.readiness == null
                                      ? '登录预热：等待检查场馆会话'
                                      : '登录预热：${nextSprint.readiness!.message}${nextSprint.readiness!.state == 'ready' ? '（${_beijingClock(nextSprint.readiness!.checkedAt)} 已验证，临近放号会复核）' : ''}',
                                  style: TextStyle(
                                      fontSize: 12,
                                      color:
                                          nextSprint.readiness?.state == 'ready'
                                              ? successColor
                                              : warningColor)),
                            ],
                          ],
                        ),
                      ),
                      SizedBox(
                        width: 130,
                        child: DropdownButtonFormField<int>(
                          initialValue: [
                            1500,
                            3000,
                            5000,
                            10000,
                          ].contains(_settings.watchIntervalMs)
                              ? _settings.watchIntervalMs
                              : 3000,
                          decoration: const InputDecoration(labelText: '捡漏间隔'),
                          items: const [
                            DropdownMenuItem(value: 1500, child: Text('1.5 秒')),
                            DropdownMenuItem(value: 3000, child: Text('3 秒')),
                            DropdownMenuItem(value: 5000, child: Text('5 秒')),
                            DropdownMenuItem(value: 10000, child: Text('10 秒')),
                          ],
                          onChanged: (v) {
                            if (v != null) {
                              _updateSettings(
                                _settings.copyWith(watchIntervalMs: v),
                              );
                            }
                          },
                        ),
                      ),
                      const SizedBox(width: 10),
                      FilledButton.tonalIcon(
                        onPressed: () => _openEditor(isNew: true),
                        icon: const Icon(Icons.add_rounded, size: 18),
                        label: const Text('新建规则'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  Wrap(
                    spacing: 8,
                    runSpacing: 6,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      FilterChip(
                        key: const Key('sound-toggle'),
                        showCheckmark: false,
                        avatar: Icon(
                          _settings.soundEnabled
                              ? Icons.volume_up_rounded
                              : Icons.volume_off_rounded,
                          size: 16,
                          color:
                              _settings.soundEnabled ? primaryColor : textMuted,
                        ),
                        label: const Text(
                          '提示音',
                          style: TextStyle(fontSize: 12),
                        ),
                        selected: _settings.soundEnabled,
                        onSelected: (v) => _updateSettings(
                          _settings.copyWith(soundEnabled: v),
                        ),
                      ),
                      FilterChip(
                        key: const Key('bring-to-front-toggle'),
                        label: const Text(
                          '窗口置顶',
                          style: TextStyle(fontSize: 12),
                        ),
                        selected: _settings.bringToFront,
                        onSelected: (v) => _updateSettings(
                          _settings.copyWith(bringToFront: v),
                        ),
                      ),
                      FilterChip(
                        key: const Key('auto-solve-toggle'),
                        label: const Text(
                          '自动滑块',
                          style: TextStyle(fontSize: 12),
                        ),
                        selected: _settings.autoSolveCaptcha,
                        onSelected: (v) => _updateSettings(
                          _settings.copyWith(autoSolveCaptcha: v),
                        ),
                      ),
                      FilterChip(
                        key: const Key('auto-pay-toggle'),
                        label: const Text(
                          '自动付款',
                          style: TextStyle(fontSize: 12),
                        ),
                        selected: _settings.autoPay,
                        onSelected: (v) =>
                            _updateSettings(_settings.copyWith(autoPay: v)),
                      ),
                      FilterChip(
                        key: const Key('auto-login-toggle'),
                        label: const Text(
                          '自动登录',
                          style: TextStyle(fontSize: 12),
                        ),
                        selected: _settings.autoLogin,
                        onSelected: (v) =>
                            _updateSettings(_settings.copyWith(autoLogin: v)),
                      ),
                      ActionChip(
                        key: const Key('pay-password-btn'),
                        avatar: Icon(
                          _hasPayPassword
                              ? Icons.lock_rounded
                              : Icons.lock_open_rounded,
                          size: 15,
                          color: _hasPayPassword ? successColor : warningColor,
                        ),
                        label: Text(
                          _hasPayPassword ? '支付密码：已设' : '设置支付密码',
                          style: const TextStyle(fontSize: 12),
                        ),
                        onPressed: _openPayPasswordSetup,
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 12),
          Expanded(
            child: Row(
              children: [
                Expanded(
                  flex: 3,
                  child: Card(
                    child: _loading
                        ? const Center(child: CircularProgressIndicator())
                        : _rules.isEmpty
                            ? const Center(
                                child: Text(
                                  '还没有规则，点击右上角「新建规则」或在场馆页一键转换',
                                  style: TextStyle(color: textMuted),
                                ),
                              )
                            : ListView.separated(
                                padding: const EdgeInsets.all(10),
                                itemCount: _rules.length,
                                separatorBuilder: (_, __) =>
                                    const Divider(height: 12),
                                itemBuilder: (ctx, i) {
                                  final r = _rules[i];
                                  return _RuleTile(
                                    onReconcile: _reconcilingRuleId == null
                                        ? () => _reconcileRule(r)
                                        : null,
                                    onConfirmNoOrder: _reconcilingRuleId == null
                                        ? () => _confirmRuleNoOrder(r)
                                        : null,
                                    rule: r,
                                    onToggle: (v) => _toggleRule(r, v),
                                    onEdit: () => _openEditor(initial: r),
                                    onDelete: () => _deleteRule(r),
                                  );
                                },
                              ),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  flex: 2,
                  child: Card(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        const Padding(
                          padding: EdgeInsets.fromLTRB(12, 10, 12, 8),
                          child: Text(
                            '实时运行日志',
                            style: TextStyle(
                              fontWeight: FontWeight.w700,
                              fontSize: 13,
                            ),
                          ),
                        ),
                        const Divider(height: 1),
                        Expanded(
                          child: st.recentLogs.isEmpty
                              ? const Center(
                                  child: Text(
                                    '暂无日志',
                                    style: TextStyle(color: textMuted),
                                  ),
                                )
                              : ListView.builder(
                                  reverse: true,
                                  padding: const EdgeInsets.all(10),
                                  itemCount: st.recentLogs.length,
                                  itemBuilder: (ctx, i) {
                                    final entry = st.recentLogs[
                                        st.recentLogs.length - 1 - i];
                                    final c = switch (entry.level) {
                                      'success' => successColor,
                                      'warn' => warningColor,
                                      'error' => dangerColor,
                                      _ => textPrimary,
                                    };
                                    return Padding(
                                      padding: const EdgeInsets.only(bottom: 4),
                                      child: Text(
                                        '[${entry.timestamp}] ${entry.message}',
                                        style: TextStyle(
                                          fontSize: 12,
                                          color: c,
                                        ),
                                      ),
                                    );
                                  },
                                ),
                        ),
                      ],
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  String _stateLabel(String s) => switch (s) {
        'running' => '运行中',
        'awaiting_captcha' => '等待人工滑块',
        'submitting' => '提交中',
        _ => '已停止',
      };
}

class _RuleTile extends StatelessWidget {
  final WatchRule rule;
  final ValueChanged<bool> onToggle;
  final VoidCallback onEdit;
  final VoidCallback onDelete;
  final VoidCallback? onReconcile;
  final VoidCallback? onConfirmNoOrder;

  const _RuleTile({
    required this.rule,
    required this.onToggle,
    required this.onEdit,
    required this.onDelete,
    this.onReconcile,
    this.onConfirmNoOrder,
  });

  @override
  Widget build(BuildContext context) {
    final isSprint = rule.mode == 'sprint';
    final dateDesc = rule.progress?.targetDate.isNotEmpty == true
        ? rule.progress!.targetDate
        : rule.dateMode == 'fixed'
            ? rule.fixedDate
            : '+${rule.relativeDays}天';
    final allRequired = rule.effectiveBookingGoal == 'all';
    final progress = rule.progress;
    final confirmedKeys = progress?.confirmedSlotKeys.toSet() ?? <String>{};
    final missingSlots = rule.timeSlots
        .where((slot) => !confirmedKeys.contains(normalizedSlotKey(slot)))
        .toList();
    final scope = switch (rule.courtPolicy.effectiveFallbackScope) {
      'selected' => '仅限已选',
      'same_category' => '可扩展到已识别同类',
      _ => '允许本馆其他场地',
    };
    final courtDesc = rule.courtPolicy.preferredCourts.isEmpty
        ? '任意场地'
        : '${rule.courtPolicy.preferredCourts.join(' > ')}（$scope）';

    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Switch(
            value: rule.enabled,
            onChanged: progress?.isFinished == true ? null : onToggle),
        const SizedBox(width: 8),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Wrap(
                spacing: 6,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    rule.name,
                    style: const TextStyle(
                      fontWeight: FontWeight.w700,
                      fontSize: 14,
                    ),
                  ),
                  _Tag('P${rule.priority}', primaryColor),
                  _Tag(
                    isSprint
                        ? '冲刺 ${rule.sprintConfig?.releaseTime ?? ''} (${rule.sprintConfig?.burstIntervalMs ?? 350}ms)'
                        : '捡漏',
                    isSprint ? warningColor : accentColor,
                  ),
                  _Tag(
                    allRequired
                        ? '全部 ${rule.timeSlots.length} 段都要'
                        : '连订 ${rule.consecutiveHours} 段${rule.effectiveMinConsecutiveSlots < rule.consecutiveHours ? ' · 最低 ${rule.effectiveMinConsecutiveSlots} 段' : ''}',
                    primaryColor,
                  ),
                  if (progress != null)
                    _Tag(
                      '${progress.stateLabel}${allRequired ? ' · 已确认 ${confirmedKeys.length}/${rule.timeSlots.length} 段' : ''}',
                      progress.isComplete ? successColor : warningColor,
                    ),
                ],
              ),
              const SizedBox(height: 4),
              Text(
                '${rule.venueName} · 日期 $dateDesc · 场地：$courtDesc',
                style: const TextStyle(fontSize: 12, color: textMuted),
              ),
              const SizedBox(height: 4),
              Text(
                allRequired
                    ? '${rule.effectiveAllowPartialBooking ? '允许分单补齐' : '完整一单'} · ${rule.courtPolicy.sameCourtMode == 'require_same' ? '全程同场地' : '允许中途换场'} · 全部确认后结束'
                    : '同场地一个连续方案即完成${rule.fallbackAfter.isEmpty ? '' : ' · ${rule.fallbackAfter} 后允许缩短'}',
                style: const TextStyle(fontSize: 12, color: textMuted),
              ),
              if (progress != null) ...[
                if (progress.lockedCourt.isNotEmpty)
                  Text('已锁定场地：${progress.lockedCourt}',
                      style:
                          const TextStyle(fontSize: 12, color: primaryColor)),
                if (allRequired && missingSlots.isNotEmpty)
                  Text('尚未确认：${missingSlots.join('、')}',
                      style:
                          const TextStyle(fontSize: 12, color: warningColor)),
                if (progress.state == 'awaiting_payment')
                  const Text('请在订单页完成付款，再核对进度；待付款时段不会重复预约。',
                      style: TextStyle(fontSize: 12, color: warningColor)),
                if (progress.state == 'awaiting_confirmation')
                  const Text('先核对订单结果。未确认之前暂停新提交，不自动重下单。',
                      style: TextStyle(fontSize: 12, color: warningColor)),
                TextButton.icon(
                  onPressed: onReconcile,
                  icon: const Icon(Icons.fact_check_outlined, size: 16),
                  label: const Text('核对订单并更新进度'),
                ),
                if (progress.hasUnknownAttempt)
                  TextButton.icon(
                    key: Key('confirm-no-order-${rule.id}'),
                    onPressed: onConfirmNoOrder,
                    icon: const Icon(Icons.manage_search, size: 16),
                    label: const Text('已核实没有对应订单'),
                  ),
              ],
              const SizedBox(height: 4),
              Wrap(
                spacing: 4,
                runSpacing: 4,
                children: rule.timeSlots
                    .map(
                      (ts) => Container(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 6,
                          vertical: 2,
                        ),
                        decoration: BoxDecoration(
                          color: bgColor,
                          borderRadius: BorderRadius.circular(4),
                        ),
                        child: Text(ts, style: const TextStyle(fontSize: 11)),
                      ),
                    )
                    .toList(),
              ),
            ],
          ),
        ),
        IconButton(
          tooltip: '编辑',
          icon: const Icon(Icons.edit_outlined, size: 18),
          onPressed: onEdit,
        ),
        IconButton(
          tooltip: '删除',
          icon: const Icon(
            Icons.delete_outline_rounded,
            size: 18,
            color: dangerColor,
          ),
          onPressed: onDelete,
        ),
      ],
    );
  }
}

class _Tag extends StatelessWidget {
  final String text;
  final Color color;
  const _Tag(this.text, this.color);

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        text,
        style: TextStyle(
          fontSize: 11,
          color: color,
          fontWeight: FontWeight.w600,
        ),
      ),
    );
  }
}

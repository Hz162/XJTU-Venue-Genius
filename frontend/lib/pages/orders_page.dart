import 'package:flutter/material.dart';

import '../models/venue_models.dart';
import '../services/api_service.dart';
import '../services/native_service.dart';
import '../theme/app_theme.dart';
import '../widgets/pay_password_dialog.dart';

class OrdersPage extends StatefulWidget {
  final ApiService api;
  final NativeService native;
  final int refreshSignal;
  final VoidCallback? onVaultChanged;

  const OrdersPage({
    super.key,
    required this.api,
    required this.native,
    this.refreshSignal = 0,
    this.onVaultChanged,
  });

  @override
  State<OrdersPage> createState() => _OrdersPageState();
}

class _OrdersPageState extends State<OrdersPage> {
  final List<OrderInfo> _orders = [];
  String _oauthUrl = '';
  int _page = 1;
  bool _hasMore = false;
  bool _loading = true;
  bool _loadingMore = false;
  String? _payingOrderId;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load(reset: true);
  }

  @override
  void didUpdateWidget(covariant OrdersPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.refreshSignal != oldWidget.refreshSignal) {
      _load(reset: true);
    }
  }

  Future<void> _load({required bool reset}) async {
    if (reset) {
      setState(() {
        _loading = true;
        _error = null;
        _page = 1;
      });
    } else {
      setState(() => _loadingMore = true);
    }
    try {
      final res = await widget.api.listOrders(page: _page, pageSize: 20);
      if (!mounted) return;
      setState(() {
        if (reset) _orders.clear();
        _orders.addAll(res.orders);
        _hasMore = res.hasMore;
        _oauthUrl = res.oauthLoginUrl;
        _page++;
        _loading = false;
        _loadingMore = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
        _loadingMore = false;
      });
    }
  }

  Future<void> _confirmCancel(OrderInfo o) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('确认取消订单？'),
        content: Text('订单 ${o.orderId}（${o.venueName} · ¥${o.price.toStringAsFixed(0)}）取消后场地将立即释放。'),
        actions: [
          TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('再想想')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: dangerColor),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('确认取消'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    try {
      final res = await widget.api.cancelOrder(o.orderId);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text((res['message'] as String?) ?? '操作完成')),
      );
      await _load(reset: true);
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _payOrder(OrderInfo o) async {
    if (_payingOrderId != null) return;
    setState(() => _payingOrderId = o.orderId);
    try {
      var res = await widget.api.payOrder(o.orderId);
      if (!mounted) return;
      if (!res.success && res.passwordNeeded) {
        final retry = await promptAndPayOrder(
          context,
          api: widget.api,
          orderId: o.orderId,
          promptMessage: res.message,
        );
        if (!mounted) return;
        if (retry != null) {
          res = retry;
          widget.onVaultChanged?.call();
        } else {
          return;
        }
      } else {
        widget.onVaultChanged?.call();
      }
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            res.message.isNotEmpty
                ? res.message
                : (res.success ? '支付成功' : '支付未完成'),
          ),
        ),
      );
      if (res.success) {
        await _load(reset: true);
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('支付失败：$e')));
      }
    } finally {
      if (mounted) {
        setState(() => _payingOrderId = null);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              const Text(
                '我的场馆订单',
                style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700),
              ),
              const Spacer(),
              if (_oauthUrl.isNotEmpty)
                OutlinedButton.icon(
                  onPressed: () => widget.native.openExternalUrl(_oauthUrl),
                  icon: const Icon(Icons.open_in_browser_rounded, size: 16),
                  label: const Text('先在浏览器登录场馆'),
                ),
              const SizedBox(width: 8),
              FilledButton.tonalIcon(
                onPressed: _loading ? null : () => _load(reset: true),
                icon: const Icon(Icons.refresh_rounded, size: 16),
                label: const Text('刷新'),
              ),
            ],
          ),
          const SizedBox(height: 12),
          Expanded(
            child: _loading
                ? const Center(child: CircularProgressIndicator())
                : _error != null
                    ? Center(
                        child: Text(_error!,
                            style: const TextStyle(color: dangerColor)))
                    : _orders.isEmpty
                        ? const Center(
                            child: Text('暂无订单记录',
                                style: TextStyle(color: textMuted)))
                        : ListView.separated(
                            itemCount: _orders.length + (_hasMore ? 1 : 0),
                            separatorBuilder: (_, __) =>
                                const SizedBox(height: 10),
                            itemBuilder: (ctx, i) {
                              if (i == _orders.length) {
                                return Center(
                                  child: TextButton(
                                    onPressed: _loadingMore
                                        ? null
                                        : () => _load(reset: false),
                                    child: Text(
                                        _loadingMore ? '加载中...' : '加载更多'),
                                  ),
                                );
                              }
                              final o = _orders[i];
                              final badgeColor = switch (o.status) {
                                0 => warningColor,
                                1 => successColor,
                                _ => textMuted,
                              };
                              return Card(
                                child: Padding(
                                  padding: const EdgeInsets.all(14),
                                  child: Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.start,
                                    children: [
                                      Row(
                                        children: [
                                          Text(
                                            o.venueName.isEmpty
                                                ? '订单 ${o.orderId}'
                                                : o.venueName,
                                            style: const TextStyle(
                                                fontWeight: FontWeight.w700,
                                                fontSize: 15),
                                          ),
                                          const SizedBox(width: 8),
                                          Container(
                                            padding: const EdgeInsets.symmetric(
                                                horizontal: 8, vertical: 2),
                                            decoration: BoxDecoration(
                                              color: badgeColor.withValues(
                                                  alpha: 0.12),
                                              borderRadius:
                                                  BorderRadius.circular(4),
                                            ),
                                            child: Text(
                                              o.statusText,
                                              style: TextStyle(
                                                fontSize: 11,
                                                fontWeight: FontWeight.w600,
                                                color: badgeColor,
                                              ),
                                            ),
                                          ),
                                          const Spacer(),
                                          Text(
                                            '¥${o.price.toStringAsFixed(0)}',
                                            style: const TextStyle(
                                              fontSize: 16,
                                              fontWeight: FontWeight.w700,
                                              color: primaryColor,
                                            ),
                                          ),
                                        ],
                                      ),
                                      const SizedBox(height: 6),
                                      Text(
                                        '订单号：${o.orderId}  ·  下单时间：${o.createdAt}',
                                        style: const TextStyle(
                                            fontSize: 12, color: textMuted),
                                      ),
                                      if (o.details.isNotEmpty) ...[
                                        const SizedBox(height: 6),
                                        Wrap(
                                          spacing: 6,
                                          runSpacing: 4,
                                          children: o.details
                                              .map((d) => Chip(
                                                    label: Text(
                                                      '${d.date} ${d.timeSlot} ${d.areaName}',
                                                      style: const TextStyle(
                                                          fontSize: 11),
                                                    ),
                                                    visualDensity:
                                                        VisualDensity.compact,
                                                  ))
                                              .toList(),
                                        ),
                                      ],
                                      if (o.canPay || o.canCancel) ...[
                                        const SizedBox(height: 10),
                                        Row(
                                          mainAxisAlignment:
                                              MainAxisAlignment.end,
                                          children: [
                                            if (o.canCancel)
                                              OutlinedButton(
                                                onPressed: () =>
                                                    _confirmCancel(o),
                                                child: const Text('取消订单'),
                                              ),
                                            if (o.canPay &&
                                                o.paymentUrl.isNotEmpty) ...[
                                              const SizedBox(width: 8),
                                              OutlinedButton.icon(
                                                onPressed: () => widget.native
                                                    .openExternalUrl(
                                                        o.paymentUrl),
                                                icon: const Icon(
                                                    Icons.open_in_browser_rounded,
                                                    size: 16),
                                                label: const Text('浏览器支付'),
                                              ),
                                            ],
                                            if (o.canPay) ...[
                                              const SizedBox(width: 8),
                                              FilledButton.icon(
                                                key: Key(
                                                    'pay-order-${o.orderId}'),
                                                onPressed:
                                                    _payingOrderId == o.orderId
                                                        ? null
                                                        : () => _payOrder(o),
                                                icon: const Icon(
                                                    Icons.payment_rounded,
                                                    size: 16),
                                                label: Text(_payingOrderId ==
                                                        o.orderId
                                                    ? '支付中...'
                                                    : '立即支付'),
                                              ),
                                            ],
                                          ],
                                        ),
                                      ],
                                    ],
                                  ),
                                ),
                              );
                            },
                          ),
          ),
        ],
      ),
    );
  }
}

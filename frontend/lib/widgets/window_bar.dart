import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import '../services/native_service.dart';
import '../theme/app_theme.dart';

class WindowBar extends StatelessWidget {
  final Widget? leading;
  final Widget? trailing;
  final NativeService native;

  const WindowBar({
    super.key,
    this.leading,
    this.trailing,
    required this.native,
  });

  @override
  Widget build(BuildContext context) {
    final isMacOS = defaultTargetPlatform == TargetPlatform.macOS;
    return Container(
      height: 42,
      decoration: const BoxDecoration(
        color: surfaceColor,
        border: Border(bottom: BorderSide(color: borderColor)),
      ),
      child: Row(
        children: [
          if (isMacOS) const SizedBox(width: 78),
          if (leading != null) leading!,
          Expanded(
            child: Listener(
              behavior: HitTestBehavior.translucent,
              onPointerDown: (_) => native.windowDrag(),
              child: const SizedBox.expand(),
            ),
          ),
          if (trailing != null) trailing!,
          if (!isMacOS) ...[
            _WinBtn(
              icon: Icons.minimize_rounded,
              onTap: native.windowMinimize,
            ),
            _WinBtn(
              icon: Icons.crop_square_rounded,
              onTap: native.windowMaximize,
            ),
            _WinBtn(
              icon: Icons.close_rounded,
              onTap: native.windowClose,
              isClose: true,
            ),
          ],
        ],
      ),
    );
  }
}

class _WinBtn extends StatelessWidget {
  final IconData icon;
  final VoidCallback onTap;
  final bool isClose;

  const _WinBtn({
    required this.icon,
    required this.onTap,
    this.isClose = false,
  });

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: 44,
      height: 42,
      child: InkWell(
        onTap: onTap,
        child: Center(
          child: Icon(icon, size: 18, color: isClose ? dangerColor : textMuted),
        ),
      ),
    );
  }
}

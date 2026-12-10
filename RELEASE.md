# XJTU Venue Genius v1.1.1

修复打开场馆列表时出现 `Unsupported operation: Cannot modify an unmodifiable list` 的问题。

## 修复内容

- 场馆接口返回业务提示或异常格式时，保留原始提示或显示明确的加载错误，不再转换为只读空列表后排序。
- 场馆列表使用自己的可修改副本排序，避免修改接口返回的数据。
- 加载失败时提供「重试」按钮，接口恢复后可直接重新加载。
- 场馆服务暂时不可用时，监控页仍显示已保存的规则和设置。

## 安装

Windows 用户下载 `XJTU-Venue-Genius-Setup-v1.1.1.exe`，沿用原安装目录覆盖安装即可。无需先卸载或退出账号；已有账号配置、Cookie、凭据和预约规则保存在独立的数据目录中。

同时提供 Windows 便携 ZIP、macOS DMG、Linux DEB/TAR.GZ 和基础使用说明书。

## 验证

已复现原始错误并新增 5 项回归测试，覆盖业务提示、重试恢复、空数组、异常响应以及已有规则保留。Flutter 静态分析、全部 70 项测试及 Windows Release 编译通过。回归测试使用模拟接口，没有发起真实预约。

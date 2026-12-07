# XJTU Venue Genius

西安交通大学体育场馆智能预约与校园一卡通自动付款桌面助手（支持 Windows / macOS / Linux）。

```
┌──────────────────────────────┐     ┌───────────────────────────────┐     ┌─────────────────────────────┐
│  Flutter 桌面客户端 (M3 UI)   │────▶│  Go 本地守护引擎 (127.0.0.1)   │────▶│  交大场馆系统 & 一卡通收银台  │
│  Windows / macOS / Linux     │◀────│  CAS 认证 · 100ms 冲刺 · 自动付 │     │  CAS OAuth · 24 场馆 · 支付  │
└──────────────────────────────┘ SSE └───────────────────────────────┘     └─────────────────────────────┘
```

📖 **完整图文教程与全校 24 场馆边界速查表**：请直接查看仓库根目录下的 [`XJTU-Venue-Genius-使用说明书.pdf`](XJTU-Venue-Genius-使用说明书.pdf)（也可在 [Releases](../../releases) 页面下载对应系统安装包）。

## 功能特性

- **CAS 统一认证与本机加密保险箱**：支持 RSA 登录、短信/安全邮箱 MFA 验证与受信设备长效持久化；账号密码与 6 位校园卡支付密码经 `AES-256-GCM`（Windows 叠加 `DPAPI`）本机硬件绑定加密；会话过期后台单飞静默续期，连续失败自动熔断回退手动登录。
- **全校 24 场馆浏览与未放号日期提前预抢**：覆盖兴庆、雁塔、创新港全部 24 个场馆；日期栏直接展示已放号日期与 `待放号` 未来日期（支持日历选择未来 30 天），点选未放号日期即可在预选矩阵勾选期望时段/场地，系统自动按场馆提前放号天数反推放号日期并生成准点冲刺任务。
- **多运动并行、多时段全满足与同时间同类场地递补**：
  - 同时启用多个不同运动场馆规则时独立完成、互不停止；
  - 同一场馆勾选多个非连续时段开启「所选时段全部都要抢」后，逐笔下单并同步完成一卡通付款解锁，直至全部时段抢完；
  - 首选场地无余位或提交瞬间被抢占时，毫秒级自动顺延同时间同场馆其他同类场地。
- **100ms 定时放号冲刺与频控自适应**：内置 `08:40` / `08:00` / `00:00` / `12:00` 常用放号快捷按钮，`T-60s` 预热校准服务器时钟偏移，`T-30s` 保护窗蓄满配额，`T-200ms` 以 `100ms` 极速爆发探测，遇网关频控自动冷却退避。
- **v3 任意几何轮廓反诱饵滑块算法**：动态提取运行时 PNG Alpha 掩模轮廓，融合轮廓梯度 ZNCC、内部纹理 Sobel ZNCC 与内外 3px 边界色差连续性，排除同形干扰缺口，支持 160ms 极速轨迹与手动弹窗双模兜底。
- **一卡通三跳动态免密/验密自动付款**：实时解析收银台 `spnonpwdlimit` 与 `scanpass` 参数，绝不硬编码免密额度；空密未结清自动升级带密重试，密码错误单次即停并清空旧密防止锁卡。
- **三端原生提示音与窗口置顶**：Windows (Win32) / macOS (Cocoa) / Linux (GTK3) 原生窗口唤醒置顶、提示音与输入框中英文输入法自动切换。

## 快速开发与构建

### 1. 运行测试

```bash
# Go 后端测试
cd backend
go test ./...

# Flutter 前端静态分析与测试
cd ../frontend
flutter analyze
flutter test
```

### 2. 本地编译运行

```bash
# 编译后端守护进程
cd backend
go build -o xjtu-venue-genius.exe .   # Linux/macOS: go build -o xjtu-venue-genius .

# 启动桌面前端（Release 打包时将后端可执行文件置于同目录或 App Bundle 内即可自动拉起）
cd ../frontend
flutter run -d windows                # 或 macos / linux
```

## 本地配置与加密数据目录

运行期间的配置、加密凭据保险箱与日志仅保存在用户本机配置目录（点击界面右上角「退出登录」可一键擦除已保存凭据与会话）：

| 平台 | 数据目录 |
|------|----------|
| Windows | `%APPDATA%\xjtu-venue-genius\` |
| macOS | `~/Library/Application Support/xjtu-venue-genius/` |
| Linux | `~/.config/xjtu-venue-genius/` |

## 技术栈

| 模块 | 技术方案 |
|------|----------|
| 桌面前端 | Flutter 3.44+ · Material 3 · 原生平台通道 (Win32 / AppKit / GTK3) |
| 核心后端 | Go 1.25 · chi · resty · SSE 实时事件流 · Singleflight 会话续期 |
| 安全存储 | AES-256-GCM + Windows DPAPI (`CryptProtectData`) / POSIX HKDF |
| 打包发布 | GitHub Actions 多平台矩阵 · Inno Setup (Win) · `dpkg-deb` (Linux) · `hdiutil` Universal `.dmg` (macOS) |

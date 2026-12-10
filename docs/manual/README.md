# 使用说明书维护

当前为 v1.2.1 的 24 页全软件使用说明书，覆盖安装升级、登录与 MFA、场馆和日期选择、手动预约、滑块、监控设置、两种预约目标、场地策略、冲刺预热、付款订单、进度恢复、数据备份与故障排查，并说明场馆参数缓存、自动刷新与上限来源。

`manual.json` 是可编辑内容源；`build_manual.py` 负责排版并生成仓库根目录的 `XJTU-Venue-Genius-使用说明书.pdf`，每页提供 PDF 书签。`images/` 保存当前 Flutter 界面的示意截图；`screen_fixtures_test.dart` 使用模拟 API 数据重现截图，不访问学校接口、不使用真实凭据，也不发起预约。

在仓库根目录运行：

```powershell
python docs/manual/build_manual.py --render tmp/pdfs/current-manual
```

需要 Python 包 `reportlab`、`pypdf`。带 `--render` 时还需要 `pypdfium2` 和 `Pillow`。

本机 Codex 捆绑 Python 已包含这些依赖，可使用 `load_workspace_dependencies` 返回的 Python 路径；若系统 Python 报缺少 `reportlab`，应改用该运行时或为当前解释器安装依赖，不必更改软件构建环境。

重新生成界面示意图时，在 `frontend/` 目录运行：

```powershell
flutter test --no-pub --update-goldens ../docs/manual/screen_fixtures_test.dart
```

先确保前端依赖可用。测试默认从 `D:\Development\flutter\bin\cache\dart-sdk\bin\resources\devtools\assets\fonts\MaterialIcons-Regular.otf` 加载图标字体；Flutter 位于其他目录时，可通过 `MANUAL_ICON_FONT` 环境变量指定该字体。截图日期按运行当天生成，数据均为示例。更新截图后应重新生成 PDF，并检查图片文字与正文是否一致。

Windows 默认嵌入系统微软雅黑字体。其他系统可用参数指定包含中文的 TrueType 字体或 TTC：

```bash
python docs/manual/build_manual.py --font /path/to/chinese.ttf --bold-font /path/to/chinese-bold.ttf
```

生成器会检查页数和全软件关键文本是否存在；最终交付前还须逐页检查全部 PNG，确保中文正确、图片可读、没有裁切或重叠，并核对目录、书签和正文页码引用。`tmp/pdfs/` 下的渲染图是临时检查产物，不应提交为应用资源。

维护时同步检查：界面实际文案、预约目标与退让条件、支付及结果待确认的处理、学校接口参数是否已改变。不要把历史场馆参数、示例价格或 HTTP 时间估算写成实时保证。

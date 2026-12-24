# DyHub 桌面客户端（Go + NSGo 原生 UI）

DyHub 的 Windows 原生桌面客户端，使用 Go 与 [NSGo](https://nsgo.dev) 编写。

- **界面**：NSGo 原生控件（Windows 使用 Direct2D / DirectWrite），Go 信号驱动，无 WebView / 无 cgo / 无前端工程。
- **后端**：采集、账号、房间、Webhook、REST API 全部为 Go 实现，与 `desktop-go/backend` 保持同一套逻辑，不依赖 Node 运行时。
- **界面与后端同进程**：后端同时启动 HTTP 服务，本机其他程序或外部消费者可直接使用 `/ws`、`/api/events`、`/api/webhooks` 等接口。

## 开发与构建

需要 Go 1.27.5+，以及 `nsgo` CLI（`go install github.com/nsgo-dev/nsgo/cmd/nsgo@latest`）。

```bash
cd desktop-nsgo

# 开发模式（热重载）
nsgo dev

# 直接运行
go run .

# 构建 Windows 可执行文件与安装包
nsgo build -target windows_x64
# 输出：
#   dist/DyHub-0.1.0-windows_x64/DyHub.exe
#   dist/releases/dyhub-0.1.0-windows-x64-setup.exe

# 运行检查与测试
nsgo check
nsgo test .
nsgo test -target windows .
```

默认监听 `8758`（Node 版默认 `8757`），首次启动会弹出 Windows 防火墙提示。默认监听 `0.0.0.0:8758`（方便局域网 / OBS 等消费端接入）；仅在本机使用可设置 `DYHUB_HOST=127.0.0.1`。

## 功能

- **账号管理**：新建/删除账号、网页登录（真实 Chrome 窗口，支持扫码/验证码）、导入/清除 Cookie、多账号隔离；账号卡片显示登录状态与 Cookie 过期时间。
- **直播间管理**：输入房间号或粘贴直播间链接；连接/断开/重连/删除/恢复房间；连接时显示进度浮层（启动浏览器 → 监听通道 → 连接成功，失败/超时展示原因）；房间列表持久化到 `data/rooms.json`。
- **实时事件流**：原生虚拟化 `core.List` 展示弹幕、礼物、进场、关注、点赞、统计、状态事件；事件较少时从顶部开始排列，到达底部后自动跟随新事件，离开底部时显示回到底部按钮与未读角标；弹幕富文本与 `[表情名]` 映射为图片；礼物、头像、等级/粉丝团标签；支持「过滤前保留」（默认 10000）与「过滤后显示」（默认 800）。
- **事件筛选**：事件类型多选、财富等级 / 粉丝团等级 / 礼物钻石下限、是否保留等级隐藏用户，输入即过滤并持久化到 `data/desktop-ui.json`。
- **查找**：`Ctrl+F` / `Cmd+F` 打开查找栏，输入即匹配当前事件流并高亮，`Enter` 或上下按钮切换匹配并滚动定位，`Esc` 或关闭按钮收起。
- **对接演示**：与 Web 版一致的文档页，展示 WebSocket / SSE / Webhook 接入说明与可复制地址；内置实时对接测试（通道切换、事件类型/房间过滤、启停日志）。
- **底部状态栏**：展示当前采集内核信息与消费端接入方式；错误/成功提示可关闭。
- **窗口状态**：主窗口位置、尺寸与最大化状态自动保存，下次启动恢复（由 NSGo 应用存储持久化）。
- **公共接口**：`net/http` 服务提供 REST API（`/api/accounts*`、`/api/rooms*`、`/api/webhooks*`、`/api/stats`）、`/ws` WebSocket、`/api/events` SSE、Webhook 投递（HMAC-SHA256 签名 `X-DyHub-Signature`）；首选端口被占用时自动改用系统分配的随机可用端口，实际地址显示在「对接演示」页。
- **双采集内核（按账号自动切换）**：
  - `lightweight`：游客账号默认，找到 `third_party/douyin-sign/sign.js` 时启用，纯代码直连 wss，`goja` 沙箱执行签名脚本，内存占用低。
  - `browser`：登录账号默认，使用系统 Chrome（headless）通过 CDP 旁观弹幕 wss 帧，支持发送弹幕、拉流地址、截图等接口。
  - `auto`：按账号状态自动选择；找不到签名脚本时回退 `browser`。

## 环境变量

| 变量 | 说明 | 默认 |
| --- | --- | --- |
| `DYHUB_PORT` | 管理 API / WS / SSE 首选端口（被占用时自动回退到随机可用端口；设为 `0` 直接使用随机端口） | `8758` |
| `DYHUB_HOST` | 监听地址 | `0.0.0.0` |
| `DYHUB_COLLECTOR` | 采集内核：`auto` / `browser` / `lightweight` | `auto`（无签名脚本时 `browser`） |
| `DYHUB_CHROME` | Chrome / Chromium 可执行文件路径 | 自动探测 |
| `DYHUB_HEADED` | `1` / `true` 时采集 Chrome 使用有头模式 | 无头 |
| `DYHUB_DATA_DIR` | 数据目录（账号、房间、界面设置、日志） | 仓库根 `data/` 或可执行文件旁 `data/` |
| `DYHUB_SIGN_DIR` | `sign.js` 所在目录（轻量内核） | 自动查找 `third_party/douyin-sign/` |
| `DYHUB_COOKIE` | 启动时注入默认账号的 cookie | 无 |
| `DYHUB_CHAT_INTERVAL_MS` | 同房间两条弹幕发送最小间隔 | `3000` |

## 目录结构

```
desktop-nsgo/
  main.go                入口：启动后端、NSGo 应用与窗口状态持久化
  app.go                 UI 状态（signals）、后端消息桥接、筛选/查找/连接进度/测试日志逻辑
  view.go                根布局、主题、顶栏、底栏、连接进度浮层
  view_sidebar.go        侧栏：账号、连接直播间、房间列表、事件筛选、查看房间
  view_feed.go           事件流（虚拟化列表、高亮、查找栏、回到底部）
  view_docs.go           对接演示页与实时对接测试
  widgets.go             按钮、徽章、胶囊、输入框、弹幕富文本 spans 等组件
  eventfmt.go            配色、事件文案、时间/过期格式化、匹配逻辑
  assets.go              内嵌 logo / emoji 映射 / GitHub SVG
  assets/                内嵌资源（logo.png、emoji.js、github.svg 等）
  resources/             应用图标（icon.png / icon.ico）
  nsgo.yaml              NSGo 应用配置（名称、ID、版本、图标、构建目标）
  backend/               后端代码（与 desktop-go/backend 相同）
```

## 已知事项

- NSGo 目前仍早期（锁定 `v0.7.0`），API 未稳定；升级 NSGo 版本时可能需要按 release notes 调整并执行 `go fix ./...`。
- 应用主体为浅色主题，与 Web 控制台配色保持一致。
- 窗口状态保存在 NSGo 应用存储中，不再写入 `data/desktop-window.json`。
- 轻量内核需要可访问的 `third_party/douyin-sign/`；安装包不会自动携带 AGPL 签名脚本，可用 `DYHUB_SIGN_DIR` 指向外部脚本目录。
- 暂无自动更新与代码签名；安装包未签名，首次运行可能触发 Windows SmartScreen / 防火墙提示。

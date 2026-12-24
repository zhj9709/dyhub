# DyHub 桌面客户端（Go + MyGo 原生 UI）

DyHub 的 Windows 原生桌面客户端，使用 Go 全量重写：

- **界面**：MyGo 原生 UI（`github.com/egoist/mygo/ui`，纯 Go、GPU 绘制，无 WebView / 无 cgo / 无前端构建）。
- **后端**：采集、管道、分发与管理 API 全部为 Go 实现，不依赖 Node 服务端。
- UI 与后端同进程，单个可执行文件；现有 `/ws`、`/api/events`、`/api/webhooks` 等消费端接口保持兼容。

## 运行与构建

需要 Go 1.27.3+（`go.mod` 已固定 toolchain 1.27.5）。

```bash
cd desktop-go

# 开发运行（MyGo 热重载）
go tool mygo dev

# 或直接运行
go run .

# 构建 Windows 发布版与安装包
go tool mygo build
# 产物：build/windows-amd64/DyHub.exe
#       build/windows-amd64/dyhub-setup-0.1.0-amd64.exe

# 运行测试
go test ./...
```

首选监听 `8758`（Node 版默认 `8757`），可与 Node 服务同时运行；需要调整时设置 `DYHUB_PORT`，首选端口被占用时自动回退到系统分配的随机可用端口（实际地址显示在「对接演示」页）。首次启动可能弹出 Windows 防火墙提示（默认监听 `0.0.0.0:8758`，供局域网 / OBS 消费端接入）；只在本机使用可设 `DYHUB_HOST=127.0.0.1`。

## 功能

- **账号管理**：新建/删除账号、导入 Cookie、清除 Cookie、网页登录（弹出真实 Chrome 窗口，支持扫码/验证码）、多账号隔离；卡片显示登录态与 Cookie 过期时间；点击账号卡片可指定「连接直播间」使用的账号。
- **房间管理**：输入房间号或粘贴直播间链接连接/断开/删除/重连；连接时弹出进度浮层（轻量内核：解析直播间与签名；浏览器内核：启动浏览器打开页面 / 订阅弹幕通道 / 连接成功 / 失败或超时）；房间列表持久化到 `data/rooms.json`，重启后以「已停止」恢复；支持按房间只看，点击房间卡片切换查看房间。
- **实时事件流**：虚拟化 `ui.List` 实时展示弹幕、礼物、进场、关注、点赞、统计、状态等事件，带类型标签、等级/粉丝团/勋章标识、用户与主播头像（`ui/netimage` 远程图片缓存）、表情/大表情/礼物图标；贴底自动跟随，不在底部时显示「回到底部」按钮与未读角标；支持自定义「过滤前保留」（默认 10000）与「过滤后显示」（默认 800）。
- **事件筛选**：按事件类型、财富等级、粉丝团等级、礼物钻数、是否含等级隐藏用户实时过滤（`0` 或留空 = 不过滤）；数字框鼠标悬停时显示上下步进箭头；筛选条件持久化到 `data/desktop-ui.json`。
- **查找**：`Ctrl+F` 打开 MyGo 内置查找栏，输入即高亮匹配事件，显示 `当前 / 总数`，`Enter` / `Shift+Enter` 或上下按钮切换并滚动到对应事件，`Esc` 关闭。
- **顶栏与视图**：与 Web 版一致的顶栏（logo、标题、WS 客户端 / 累计事件 / 事件每分 / 房间数、实时监控 / 对接演示 Tab、GitHub 链接）；「对接演示」页包含 WebSocket / SSE / Webhook 接入说明、复制地址与实时对接测试（WS/SSE 订阅日志）。
- **底部状态栏**：最新操作提示（可关闭）、当前采集内核信息与消费端接入说明。
- **窗口状态**：通过 MyGo `WindowOptions.StateKey("main")` 自动记忆位置、大小、最大化状态（由 MyGo 保存在系统用户数据目录的 `window-state.json`）。
- **服务端接口**：内置 `net/http` 服务，保留 REST API（`/api/accounts*`、`/api/rooms*`、`/api/webhooks*`、`/api/stats`）、`/ws`（WebSocket）、`/api/events`（SSE）、Webhook 投递（HMAC-SHA256 签名 `X-DyHub-Signature`）。
- **双采集内核（默认按账号自动切换）**：
  - `lightweight`（游客账号默认，能找到 `third_party/douyin-sign/sign.js` 时）：纯代码直连 wss，cookie 链 + `X-Bogus` 签名（通过 `goja` 纯 Go JS 引擎沙箱执行 `third_party/douyin-sign/sign.js`）+ 心跳/ack，连接快、零浏览器进程、内存占用低；需保留 `third_party/douyin-sign/`（AGPL，不修改、不并入 MIT 代码）。
  - `browser`（登录账号默认）：启动系统 Chrome（headless），通过 CDP 旁观直播间 WebSocket 帧，解码 protobuf；支持发送弹幕、直播流地址、截图（API 层）。单个 headless 直播间页面通常占用约 1GB 内存。登录态 Cookie 用浏览器内核采集以降低轻量直连的账号风控风险。

## 环境变量

| 变量 | 说明 | 默认 |
| --- | --- | --- |
| `DYHUB_PORT` | 管理 API / WS / SSE 首选端口（被占用时自动回退到随机可用端口；设为 `0` 直接使用随机端口） | `8758` |
| `DYHUB_HOST` | 监听地址 | `0.0.0.0` |
| `DYHUB_COLLECTOR` | 采集内核：`auto`（游客 `lightweight` / 登录 `browser`）/ `browser` / `lightweight` | `auto`（无签名脚本时 `browser`） |
| `DYHUB_CHROME` | Chrome / Chromium 可执行文件路径 | 自动探测 |
| `DYHUB_HEADED` | `1` / `true` 时采集 Chrome 开有头模式（调试） | 无头 |
| `DYHUB_DATA_DIR` | 数据目录（账号 `accounts/`、`rooms.json`、`desktop-ui.json`、`desktop.log`） | 仓库根目录 `data/`（与 Node 版兼容） |
| `DYHUB_SIGN_DIR` | `sign.js` 所在目录（轻量内核） | 自动查找 `third_party/douyin-sign/` |
| `DYHUB_COOKIE` | 启动时注入默认账号的 cookie | 无 |
| `DYHUB_CHAT_INTERVAL_MS` | 同房间两条弹幕发送最小间隔 | `3000` |

## 目录结构

```
desktop-go/
  main.go                入口（MyGo 窗口与生命周期）
  app.go                 UI 状态（signals）、后端消息桥接、筛选/查找/连接进度/测试日志逻辑
  view.go                根布局、顶栏、底部状态栏、连接进度浮层
  view_sidebar.go        侧栏：账号、连接直播间、房间列表、筛选、查看房间
  view_feed.go           事件流、事件行渲染（弹幕/表情/礼物）、查找栏、回到底部
  view_docs.go           对接演示页（接入说明 + 实时对接测试）
  eventfmt.go            事件文案/颜色/时间和筛选辅助
  assets.go              内嵌 logo、emoji 映射与 SVG 图标
  assets/                内嵌资源（logo.png、emoji.js、图标 SVG）
  resources/             应用图标等打包资源
  mygo.json              应用配置（名称、标识、版本、图标）
  backend/
    types.go             统一事件协议 / 过滤 / 持久化类型
    proto.go             protobuf 线格式解码 + 帧/消息/ack 编解码
    normalizer.go        抖音原始消息 → DanmakuEvent
    cdp.go / cdp_*.go    Chrome 启动器 + CDP WebSocket 客户端
    browser.go           浏览器内核（CDP 旁观帧 + 会话操作）
    lightweight.go       轻量内核（cookie 链 + wss 直连）
    sign.go              goja 签名沙箱 + __ac_signature
    collector.go         房间生命周期 / 账号绑定 / 列表持久化
    store.go             账号与房间存储（兼容 Node 版 data/ 格式）
    login.go             网页登录（真实 Chrome 窗口）
    room_meta.go         主播信息抓取
    bus.go               事件总线 + 去重
    server.go            管理 API / WS / SSE / Webhook
    runtime.go           后端门面、UI 消息队列、测试通道与退出清理
```

## 已知限制 / 后续

- 还没有做自动更新（MyGo 支持 `updates`，后续可接 GitHub Releases）；安装包目前未做代码签名。
- 轻量内核依赖旁边可访问到 `third_party/douyin-sign/`（或用 `DYHUB_SIGN_DIR` 指定）；安装包暂不内置该 AGPL 脚本，后续可作为外部资源随安装包分发。
- 浏览器内核依赖本机 Chrome（或 Edge）；退出窗口时会自动断开房间并关闭内置 Chrome，若在任务管理器直接强杀进程，headless Chrome 可能残留。
- 轻量内核不支持发送弹幕、截图与直播流地址（需浏览器内核）。
- MyGo 当前为 `v1.0.0-beta.14`，升级依赖后需运行 `go test ./...` 并检查视图回归。

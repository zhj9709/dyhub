# DyHub 桌面客户端（Rust + GPUI Kit）

DyHub 的 Windows 原生桌面客户端：界面使用 **GPUI Kit**，采集、管道、分发与管理 API 全部用 **Rust** 重写，不依赖 Node 服务端。

## 运行

在仓库根目录执行：

```bash
# 开发运行（需已安装 Rust stable + MSVC 工具链）
cargo run --manifest-path desktop/Cargo.toml

# 或构建发布版 exe，产物在 desktop/target/release/dyhub-desktop.exe
cargo build --release --manifest-path desktop/Cargo.toml
```

桌面端首选监听 `8758`（Node 版默认 `8757`），可与 Node 服务同时运行；需要调整时设置 `DYHUB_PORT`，首选端口被占用时自动回退到系统分配的随机可用端口（实际地址显示在「对接演示」页）。首次启动可能弹出 Windows 防火墙提示（默认监听 `0.0.0.0:8758`，供局域网 / OBS 消费端接入）；只在本机使用可设 `DYHUB_HOST=127.0.0.1`。

调试版与发布版都是 Windows GUI 程序，启动不会弹出命令行窗口；运行日志写入 `data/desktop.log`。

## 功能

- **账号管理**：新建/删除账号、导入 Cookie、清除 Cookie、网页登录（弹出真实 Chrome 窗口，支持扫码/验证码）、多账号隔离；点击账号卡片可指定「连接直播间」使用的账号。
- **房间管理**：输入房间号或粘贴直播间链接连接/断开/删除/重连；连接时弹出进度浮层（轻量内核：解析直播间与签名；浏览器内核：启动浏览器打开页面 / 订阅弹幕通道 / 连接成功 / 失败提示），房间列表在连接过程中保持显示「连接中」；房间列表持久化到 `data/rooms.json`，重启后以「已停止」恢复，可一键重连；支持按房间只看。
- **实时事件流**：实时展示弹幕、礼物、进场、关注、点赞、统计、状态等事件，带时间、类型、等级/粉丝团/勋章标识与房间号；显示用户与主播头像（远程图片，加载失败回退首字圆标）；左侧栏与事件流带滚动条；不在底部时暂停自动滚动，右下角显示「回到底部」按钮与未读消息数。
- **事件筛选**：按事件类型、财富等级、粉丝团等级、礼物钻数、是否包含等级隐藏用户实时过滤（`0` 或留空 = 不过滤）；等级输入框鼠标悬停时右侧显示上下步进箭头（与 Web 版原生数字输入框一致）；筛选条件持久化到 `data/desktop-ui.json`，重启后自动恢复；事件流可自定义「过滤前保留」（默认 10000 条原始事件）与「过滤后显示」（默认 800 条可见事件）。
- **窗口记忆**：自动记住窗口的位置、大小与最大化状态（持久化到 `data/desktop-window.json`），下次启动恢复；若保存的显示器已不存在，会回退到主显示器居中并收缩到屏幕内。
- **顶栏与视图**：与 Web 版一致的顶栏（logo、标题、WS 客户端 / 累计事件 / 事件每分 / 房间数、实时监控 / 对接演示 Tab、GitHub 链接）；「对接演示」页包含 WebSocket / SSE / Webhook 接入说明、复制地址与实时对接测试（WS/SSE 订阅日志）；底部显示最新操作提示、内核信息与消费端接入说明。
- **事件流细节**：弹幕表情图片、礼物图标与礼物文案按 Web 版方式渲染；用户/主播头像、等级徽章、房间号标签、彩色类型标签与时间均对齐 Web 控制台；支持 `Ctrl+F` 浏览器风格查找（输入即高亮匹配行并显示 `当前 / 总数`，`Enter` / `Shift+Enter` 或上下按钮切换，`Esc` 关闭并清除高亮）。
- **服务端接口**：内置 axum HTTP 服务，保留原有 REST API 以及 `/ws`（WebSocket）、`/api/events`（SSE）、Webhook 投递（HMAC-SHA256 签名），现有消费端可直接对接。
- **双采集内核（默认按账号自动切换）**：
  - `lightweight`（游客账号默认，能找到 `third_party/douyin-sign/sign.js` 时）：纯代码直连 wss，cookie 链 + `X-Bogus` 签名（通过 `rquickjs` 在独立线程沙箱执行 `third_party/douyin-sign/sign.js`）+ 心跳/ack，连接快、零浏览器进程、内存占用低；需保留 `third_party/douyin-sign/`（AGPL，不修改、不并入 MIT 代码）。
  - `browser`（登录账号默认）：启动系统 Chrome（headless），通过 CDP 旁观直播间 WebSocket 帧，解码 protobuf；支持发送弹幕、直播流地址、截图（API 层）。单个 headless 直播间页面通常占用约 1GB 内存。登录态 Cookie 用浏览器内核采集以降低轻量直连的账号风控风险。

## 环境变量

| 变量 | 说明 | 默认 |
| --- | --- | --- |
| `DYHUB_PORT` | 管理 API / WS / SSE 首选端口（被占用时自动回退到随机可用端口；设为 `0` 直接使用随机端口） | `8758` |
| `DYHUB_HOST` | 监听地址 | `0.0.0.0` |
| `DYHUB_COLLECTOR` | 采集内核：`auto`（游客 `lightweight` / 登录 `browser`）/ `browser` / `lightweight` | `auto`（无签名脚本时 `browser`） |
| `DYHUB_CHROME` | Chrome / Chromium 可执行文件路径 | 自动探测 |
| `DYHUB_HEADED` | `1` / `true` 时采集 Chrome 开有头模式（调试） | 无头 |
| `DYHUB_DATA_DIR` | 数据目录（账号 `accounts/`、`rooms.json`、登录资料） | 仓库根目录 `data/`（与 Node 版兼容） |
| `DYHUB_SIGN_DIR` | `sign.js` 所在目录（轻量内核） | 自动查找 `third_party/douyin-sign/` |
| `DYHUB_COOKIE` | 启动时注入默认账号的 cookie | 无 |
| `DYHUB_CHAT_INTERVAL_MS` | 同房间两条弹幕发送最小间隔 | `3000` |

## 目录结构

```
desktop/
  Cargo.toml
  build.rs                   构建脚本（嵌入 Windows 图标与版本信息）
  app.rc                     资源脚本（图标 ID 1 + 版本信息）
  assets/icon.ico            应用图标（由 src/ui/logo.png 裁切生成）
  src/
    main.rs                 入口（GPUI 窗口）
    http_client.rs          图片加载用 HTTP 客户端（reqwest + 独立 Tokio 运行时）
    ui/mod.rs               GPUI Kit 控制台界面
    backend/
      types.rs              统一事件协议 / 过滤 / 持久化类型
      proto.rs              prost 手写抖音 protobuf schema + 帧解码
      normalizer.rs         抖音原始消息 → DanmakuEvent
      cdp.rs                Chrome 启动器 + CDP WebSocket 客户端
      browser.rs            浏览器内核（CDP 旁观帧 + 会话操作）
      lightweight.rs        轻量内核（cookie 链 + wss 直连）
      sign.rs               rquickjs 签名沙箱 + __ac_signature
      collector.rs          房间生命周期 / 账号绑定 / 列表持久化
      store.rs              账号与房间存储（兼容 Node 版 data/ 格式）
      login.rs              网页登录窗口
      bus.rs                事件总线 + 去重
      server.rs             axum REST API / WS / SSE / Webhook
      runtime.rs            后端门面（tokio runtime 与 UI 通道）
```

## 已知限制 / 后续

- 还没有做安装包（NSIS/MSI）与自动更新；发布版目前是单个 exe，浏览器内核依赖本机 Chrome，轻量内核需要旁边可访问到 `third_party/douyin-sign/`（或用 `DYHUB_SIGN_DIR` 指定）。后续可将签名脚本作为外部资源随安装包分发，并补上托盘、开机自启等桌面能力。
- 退出窗口时会自动断开房间并结束内置 Chrome；若在任务管理器直接强杀进程，headless Chrome 可能残留，需要手动结束。

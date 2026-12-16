# GDM

基于 **Go + Wails v2** 的跨平台桌面下载管理器，支持多线程分块下载、断点续传、限速、代理与任务持久化。

编译产物约 **8.2 MB**（Windows x64，`-s -w`），满足 ≤ 10 MB 的体积目标。

## 功能概览

| 模块 | 说明 |
| --- | --- |
| 主界面 | 菜单栏、工具栏、左侧分类（全部/未完成/已完成）、任务列表（文件名、大小、状态、剩余时间、传输速度、最后连接时间）、多选与右键菜单 |
| 新建任务 | URL 校验、用户名/密码、Cookie、Referer（折叠面板）、确定后自动探测文件信息 |
| 文件信息 | 完整 URL、分类、另存为（目录选择）、文件类型图标、文件大小、稍后下载 / 开始下载 / 取消 |
| 下载进度 | 三个 Tab：下载状态（链接、状态、已下载、速度、剩余时间、能否续传、总进度条、多线程明细）、速度限制（全局 + 单任务）、下载完成选项（打开文件/文件夹、关机、提示音、完成后移除） |
| 详情侧边栏 | 默认隐藏（启动时没有选中任务）；点击任务项即展示该任务详情，可用 ✕ 或「查看 → 切换详情面板」显隐 |
| 列表自适应 | 详情面板展开或窗口较窄时，任务列表按「最后连接时间 → 剩余时间 → 传输速度 → 大小」的顺序自动隐藏次要列，避免内容压在详情面板上；拉宽窗口自动恢复 |
| 选项 | 常规（开机自启、剪贴板监视、托盘）、连接（线程数 1~32、全局限速、超时、重试）、下载（起止对话框、UA、保存位置、自动分类）、代理（不使用/系统/手动 HTTP·SOCKS5） |
| 其它 | 导入/导出下载列表、剪贴板下载链接监视、任务与线程状态持久化（JSON）、断点续传 |

## 目录结构

```
.
├── main.go              # 程序入口（Wails 启动、静态资源嵌入）
├── app.go               # Wails 绑定层：前端可调用的全部 API
├── events.go            # 事件推送（进度/状态/完成，节流 0.5s）
├── autostart/           # 开机自启（Windows 注册表 / macOS LaunchAgent / Linux autostart）
├── config/              # 配置管理（JSON，%APPDATA%/GDM/config.json）
├── models/              # Task / Thread / FileInfo / TaskRequest 数据模型
├── store/               # 任务与线程状态持久化（JSON，state.json）
├── downloader/
│   ├── manager.go       # 任务管理器：增删改查、批量操作、事件节流、持久化
│   ├── task.go          # 单任务：分块、线程调度、读写解耦、暂停/继续/取消、断点续传
│   ├── http.go          # HTTP 客户端：禁用 HTTP/2、大缓冲、代理、UA/Cookie/Referer、超时、重定向 Referer 处理
│   ├── probe.go         # 文件信息探测（HEAD / Range GET 降级 + UA 回退）
│   └── limiter.go       # 令牌桶限速（全局 + 单任务）
├── tools/
│   ├── bench/           # 真实网络测速工具（线程数 / 落盘与不落盘对照）
│   └── diag/            # 多连接并发对照实验工具
└── frontend/            # 前端（Vite + 原生 JS）
    ├── index.html
    └── src/{main,api,store,details,dialogs,format}.js, style.css
```

## 环境要求

- Go 1.19+
- Node.js 18+（前端构建）
- [Wails CLI v2](https://wails.io/docs/gettingstarted/installation)

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.5.1
```

## 构建与运行

```bash
# 开发模式（热重载）
wails dev

# 生产构建，产物在 build/bin/
wails build

# 体积优化构建
wails build -ldflags "-s -w"

# 运行后端单元测试
go test ./...

# 运行前端渲染冒烟测试
cd frontend && npm install && npm test
```

### 跨平台依赖说明

- **Windows**：需要 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)（Win11 自带，Win10 需单独安装）。
- **macOS**：需要 Xcode Command Line Tools。
- **Linux**：需要 WebKitGTK 4.x 开发库。
  - Debian/Ubuntu：`sudo apt install libwebkit2gtk-4.0-dev build-essential`
  - Fedora：`sudo dnf install webkit2gtk4.0-devel`
  - Alpine：`apk add webkit2gtk-4.0-dev`

## 配置与数据位置

| 内容 | 路径 |
| --- | --- |
| 配置文件 | `%APPDATA%/GDM/config.json`（macOS: `~/Library/Application Support/GDM`，Linux: `~/.config/GDM`） |
| 任务状态 | 同目录下 `state.json`（记录每个线程的已下载偏移，重启后可续传） |

## 实现要点

- **分块策略**：按线程数把文件均分为 N 个连续区间，每线程一个 goroutine，使用 `WriteAt` 并发写入同一文件；单线程失败不影响其他线程，整体状态在所有线程结束后判定。
- **断点续传**：每个线程记录 `[start, end, downloaded]`，续传时以 `Range: bytes=start+downloaded-end` 重新请求；服务端 `Accept-Ranges: bytes` 时生效。统计口径为「**已落盘字节**」而非「已读字节」，保证续传位置与文件内容严格一致。
- **限速**：令牌桶实现，桶容量为 1 秒流量；全局限速器被所有任务共享，单任务限速器独立；单次请求量超过桶容量时按桶容量拆分，避免饥饿；未限速时走原子读快路径，不产生锁竞争。
- **事件节流**：进度刷新间隔为 **0.5 秒**——下载引擎每 0.5s 更新一次速度快照（EMA 指数滑动平均，等效时间常数约 2s，避免数值剧烈跳动），管理器每 0.5s 汇总脏任务并通过 `runtime.EventsEmit` 推送。因此「已下载 / 传输速度 / 剩余时间」三者始终来自同一份快照，数字稳定不跳变；暂停、取消、任务完成等状态变更走独立事件即时推送，不受节流影响。
- **代理**：HTTP 代理与 SOCKS5（`golang.org/x/net/proxy`）均支持，也可直接使用系统代理。

### 性能要点（下载速度）

以下几项是决定多线程下载能否跑满带宽的关键，缺一都会退化到几百 KB/s：

- **禁用 HTTP/2**：分块下载依赖多条独立 TCP 连接。HTTP/2 会把多个 `Range` 请求复用到同一条连接上，单连接带宽受限即导致整体速度被压死。`Transport.TLSNextProto` 置空可强制回落到 HTTP/1.1。
- **放大读写缓冲**：`ReadBufferSize` 从默认 4KB 提升到 512KB。默认配置下每次 `Read` 只能拿到 4KB，产生海量小粒度写盘与系统调用。
- **读写解耦**：网络读取与磁盘写入分属两个协程，读侧把多次 `Read` 合并成 512KB 的块再交给写协程顺序落盘，避免写盘耗时阻塞读取、导致 TCP 接收窗口收缩。缓冲区池容量必须覆盖「读侧 + 写入通道 + 写协程」的在途块数。
- **原子计数**：线程进度与总字节数使用原子操作累加，不在高频路径上加锁。
- **UA 自适应回退**：不同 CDN 节点对 User-Agent 的策略完全相反——JetBrains 全球节点对非浏览器 UA 降速，而中国节点对浏览器 UA 直接返回 404。探测阶段按「带 UA → 不带 UA」依次尝试，下载阶段收到 403/404/406 时去掉 UA 重试一次并固化，避免整条链路不可用。

实测（JetBrains CDN，单文件 817 MB，本机宽带）：

| 场景 | 平均速度 |
| --- | --- |
| 8 线程（落盘） | **10.3 MB/s** |
| 16 线程（落盘） | 10.3 MB/s |
| 32 线程（落盘） | 9.7 MB/s |
| 8 线程（不落盘） | 10.2 MB/s |

可见 8 线程即可跑满该链路的带宽上限（与 IDM 持平），继续加线程无收益；落盘与不落盘速度一致，说明磁盘并非瓶颈。

> 注：同一条链路在不同时段会出现 0.5~10 MB/s 的大幅波动（同一客户端、同一请求头、同一 URL），属于 CDN 边缘节点 / 出口链路侧的差异，与客户端实现无关。不同 CDN 节点对 User-Agent 的策略也不一致：JetBrains 全球节点对非浏览器 UA 降速，而中国节点对浏览器 UA 直接返回 404，因此内置了自动回退。

## 已知限制

- “最小化到系统托盘”目前仅为选项占位，尚未接入 `systray`（与 Wails 窗口消息循环存在冲突风险，需单独评估）。
- 剪贴板监视在 Linux Wayland 环境下可能受权限限制，建议优先使用 X11。
- 单个文件大小未知（服务端未返回 `Content-Length`）时只能单线程下载。
- UPX 压缩不随构建启用，以避免杀软误报。

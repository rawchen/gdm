# GDM

基于 **Go + Wails v2** 的跨平台桌面下载管理器，支持多线程分块下载、断点续传、限速、代理与任务持久化。

编译产物约 **5.7 MB**（Windows x64，`-s -w`，含前端资源），满足 ≤ 10 MB 的体积目标。

## 功能概览

| 模块 | 说明 |
| --- | --- |
| 主界面 | 菜单栏、工具栏、左侧分类（全部/未完成/已完成）、任务列表（文件名、大小、状态、剩余时间、传输速度、最后连接时间）、多选与右键菜单 |
| 新建任务 | URL 校验、用户名/密码、Cookie、Referer（折叠面板）、确定后自动探测文件信息 |
| 文件信息 | 完整 URL、分类、另存为（目录选择）、文件类型图标、文件大小、稍后下载 / 开始下载 / 取消 |
| 下载进度 | 两个 Tab：下载状态（链接、状态、已下载、速度、剩余时间、能否续传、总进度条、多线程明细）、速度限制（单任务限速） |
| 详情侧边栏 | 默认隐藏（启动时没有选中任务）；点击任务项即展示该任务详情，可用 ✕ 或「查看 → 切换详情面板」显隐 |
| 列表自适应 | 详情面板展开或窗口较窄时，任务列表按「最后连接时间 → 剩余时间 → 传输速度 → 大小」的顺序自动隐藏次要列，避免内容压在详情面板上；拉宽窗口自动恢复 |
| 选项 | 常规（开机自启、剪贴板监视、托盘）、连接（线程数 1~32、超时、重试）、下载（起止对话框、UA、保存位置、自动分类、全局限速）、完成（全局完成动作、提示音、完成后从列表移除）、代理（不使用/系统/手动 HTTP·SOCKS5） |
| 其它 | 导入/导出下载列表、剪贴板下载链接监视、任务与线程状态持久化（JSON）、断点续传 |
| YouTube 解析 | 一键安装解析内核（yt-dlp + JS 运行时：系统 node 优先，无则装 QuickJS + ffmpeg），支持最高 2160p（4K，VP9/AV1）、1440p 等 2K 画质与 Opus 高音质；纯 Go 合成 MP4，无需系统另装 ffmpeg |
| Bilibili 解析 | 扫码登录、多段（分 P）下载、清晰度与音质选择 |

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
├── youtube.go           # YouTube 解析入口（Wails 绑定 + 下载计划 → 任务）
├── bili.go              # Bilibili 解析入口（Wails 绑定）
├── youtube/             # YouTube 解析内核
│   ├── deps.go          # 内核状态检测（yt-dlp / JS 运行时 / ffmpeg）
│   ├── kernel.go        # 解析内核安装（yt-dlp + JS 运行时 + ffmpeg，含 SHA256 校验与原子替换）
│   ├── kernel_ffmpeg.go # ffmpeg 安装（LGPL 构建，解包出可执行文件）
│   ├── info.go          # 清晰度/音质列表（按编码优先级筛选，标注是否需要 ffmpeg）
│   ├── plan.go          # 下载计划（直链解析、分段、并发参数）
│   ├── plan_ffmpeg.go   # ffmpeg 合成计划（整流下载 → 合并 → 转封装 MP4）
│   ├── ffmpeg.go        # ffmpeg 查找（内核目录 → 系统 PATH）与调用
│   ├── probe.go         # 视频信息探测
│   └── cookies.go       # Cookie 解析与注入
├── remux/               # MP4 字节级 remux（纯 Go，无外部依赖）
├── mp4frag/             # fMP4 分片解析
├── mp4flat/             # fMP4 展平为普通 MP4
├── mediamp4/            # MP4 元信息/时长解析
├── downloader/
│   ├── manager.go       # 任务管理器：增删改查、批量操作、事件节流、持久化
│   ├── task.go          # 单任务：分块、线程调度、读写解耦、暂停/继续/取消、断点续传
│   ├── http.go          # HTTP 客户端：禁用 HTTP/2、大缓冲、代理、UA/Cookie/Referer、超时、重定向 Referer 处理
│   ├── probe.go         # 文件信息探测（HEAD / Range GET 降级 + UA 回退）
│   └── limiter.go       # 令牌桶限速（全局 + 单任务）
├── tools/
│   ├── bench/           # 真实网络测速工具（线程数 / 落盘与不落盘对照）
│   ├── diag/            # 多连接并发对照实验工具
│   └── kernelcheck/     # 解析内核自检工具（检测/安装 yt-dlp、QuickJS、ffmpeg）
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

## YouTube 视频解析

### 解析内核（与 yt-dlp 同样的安装方式）

「选项 → YouTube → 安装解析内核」一次装齐三个组件，全部放在同一个内核目录（Windows 为 `%LOCALAPPDATA%\GDM\tools`，macOS / Linux 为 `~/GDM/tools`，界面不再提供修改）：

| 组件 | 作用 | 来源 |
| --- | --- | --- |
| yt-dlp | 解析 YouTube 格式列表、签名直链 | GitHub Release |
| QuickJS | yt-dlp 的 JS 运行时（解析签名/n 函数必需）；**仅在系统里找不到 node 时才下载** | GitHub Release |
| ffmpeg | 把 2K/4K（VP9/AV1 的 WebM）与 Opus 音频合成为 MP4 | BtbN/FFmpeg-Builds（LGPL 构建） |

下载全部走 **SHA256 校验 + 原子替换**（先写临时文件再改名），失败不会破坏已有内核。下载带**重试与 Range 断点续传**：弱网中断后自动接着下（服务端忽略 Range 时自动从头重来），整体超时 20 分钟。ffmpeg 属于**可选组件**：装不上也不影响 1080p 下载，只是用不了 2K/4K 与 Opus。

**只补缺的**：点「一键安装解析内核」时先探测现状，已经装好且能正常运行的组件一律跳过、不再重复下载。因此「只缺 JS 运行时」时只会去下载 QuickJS，yt-dlp 与 ffmpeg 不会重下一遍（界面会列出被跳过的组件）。想强制换新版本，删掉内核目录里对应的文件后再点一次即可。

**下载走代理**：GitHub 的 Release API 与附件链接统一加上 `https://v4.gh-proxy.org/` 前缀（国内直连 GitHub 经常超时）。代理不通（超时/限流）时会自动退回直连 GitHub 再试一次，因此代理挂了也不至于完全装不上。

**JS 运行时**：优先用系统里的 `node`（其次 `deno`），检测到就直接用、不再下载 QuickJS；系统里都找不到时，才把 QuickJS 装到内核目录兜底。

**ffmpeg**：无需手动指定路径，统一自动检测，查找顺序为 **内核目录 → 系统 PATH**；放在系统 PATH 里或内核目录里都能被识别。

> 平台差异：Windows / Linux 提供自动安装（Windows x64 / arm64、Linux x64 / arm64）；BtbN 未发布 macOS 构建，macOS 下请用 Homebrew 等方式安装后放进系统 PATH。Windows 的 ffmpeg 包约 170MB，属一次性下载。

### 画质与音质

- 同一分辨率下按 **AV1 > VP9 > H.264** 优先选择，清晰度下拉框会直接标注编码（如 `2160p60 AV1`）。
- H.264 + AAC 走**纯 Go remux** 快路径（不依赖 ffmpeg，视频流直接搬进 MP4）。
- VP9/AV1 + Opus 走 **ffmpeg 合成链路**：整流下载视频流 → 取回音频流 → `-c copy` 转封装为 MP4；Opus 装进 MP4 兼容性差，因此只把音频转码为 AAC，视频流不重编码（画质无损）。
- 能否看到 4K 还取决于 yt-dlp 的客户端与登录态：若最高画质低于 2160p，界面会提示追加 `--extractor-args "youtube:player_client=tv"`（配合 Cookie 可解锁 4K/VP9 档位）。

### 自检

```bash
go run ./tools/kernelcheck   # 装到临时目录跑一遍真实安装与解析，并打印三个组件的版本与路径
```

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
- 解析内核（yt-dlp / QuickJS / ffmpeg）需要访问 GitHub Release 下载；网络不通时无法自动安装，需手动把文件放进内核目录（yt-dlp.exe、qjs.exe、ffmpeg.exe）。
- macOS 没有可自动安装的 ffmpeg 构建（BtbN 未发布），需用系统包管理器安装后确保它在系统 PATH 里。
- YouTube 是否放出 4K（2160p）档位由站点与客户端决定：需要 `--extractor-args "youtube:player_client=tv"`，部分视频还需登录 Cookie，否则最高只到 1080p/1440p。

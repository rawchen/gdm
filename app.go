package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"GDM/autostart"
	"GDM/bilibili"
	"GDM/config"
	"GDM/downloader"
	"GDM/hiddenexec"
	"GDM/models"
	"GDM/store"
	"GDM/youtube"
)

// App Wails 绑定层，向前端暴露所有可用操作
type App struct {
	ctx     context.Context
	bus     *EventBus
	cfg     *config.Config
	store   *store.Store
	manager *downloader.Manager

	clipboardStop chan struct{}
	clipboardOnce sync.Once
	clipboardMu   sync.Mutex
	lastClip      string
}

// NewApp 创建应用实例
func NewApp() *App {
	return &App{
		bus:           NewEventBus(),
		clipboardStop: make(chan struct{}),
	}
}

// startup Wails 启动回调
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.bus.SetContext(ctx)

	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}
	a.cfg = cfg

	// 窗口底色跟随主题，避免白天模式下启动时先闪一下暗色
	a.applyWindowBackground(cfg.General.Theme)

	a.store = store.New(store.DefaultPath())
	a.manager = downloader.NewManager(cfg, a.store)
	a.manager.SetEmitter(a.bus.Emit)
	a.manager.Start()
	a.manager.Load()
	// 注册 B 站下载地址重签发器（下载地址带时效签名，过期后需重新签发）
	a.registerBiliResolver()
	// 注册 YouTube 下载地址重签发器（直链同样带时效签名）
	a.registerYoutubeResolver()

	if cfg.General.MonitorClipboard {
		_ = a.StartClipboardMonitor()
	}
}

// shutdown Wails 退出回调
func (a *App) shutdown(ctx context.Context) {
	a.StopClipboardMonitor()
	if a.manager != nil {
		a.manager.Stop()
	}
}

// GetTasks 获取全部任务
func (a *App) GetTasks() []*models.Task {
	if a.manager == nil {
		return []*models.Task{}
	}
	return a.manager.List()
}

// ProbeFile 探测下载链接的文件信息
func (a *App) ProbeFile(url string, username, password, cookie, referer string) (*models.FileInfo, error) {
	if err := downloader.ValidateURL(url); err != nil {
		return nil, err
	}
	opts := downloader.RequestOptions{
		UserAgent: a.cfg.Download.UserAgent,
		Cookie:    cookie,
		Referer:   referer,
		Username:  username,
		Password:  password,
	}
	return downloader.Probe(strings.TrimSpace(url), opts, a.cfg)
}

// AddTask 新增下载任务
func (a *App) AddTask(req models.TaskRequest) (*models.Task, error) {
	if a.manager == nil {
		return nil, fmt.Errorf("下载管理器未就绪")
	}
	threads := req.Threads
	if threads <= 0 {
		threads = a.cfg.Connection.DefaultThreads
	}
	opts := downloader.Options{
		RequestOptions: downloader.RequestOptions{
			UserAgent: a.cfg.Download.UserAgent,
			Cookie:    req.Cookie,
			Referer:   req.Referer,
			Username:  req.Username,
			Password:  req.Password,
		},
		Threads:        threads,
		ChunkSize:      a.cfg.Download.ChunkSize,
		TaskLimit:      req.TaskLimit,
		CompleteAction: a.cfg.Complete.CompleteAction,
		PlaySound:      a.cfg.Complete.PlaySound,
		RemoveOnDone:   a.cfg.Complete.RemoveOnDone,
	}
	// B 站的 CDN 会校验 UA 与 Referer，缺失时直接返回 403，
	// 这里强制使用浏览器 UA 与站点 Referer，不受全局设置影响。
	if req.Info.Resolver == bilibili.ResolverName {
		opts.RequestOptions.UserAgent = bilibili.DefaultUA
		opts.RequestOptions.Referer = bilibili.Referer
	}
	// GoogleVideo 的 CDN 对非浏览器 UA 会限速甚至拒绝，
	// 同样固定使用浏览器 UA 与站点 Referer。
	if req.Info.Resolver == youtube.ResolverName {
		opts.RequestOptions.UserAgent = youtube.UA
		opts.RequestOptions.Referer = youtube.Referer
	}
	task, err := a.manager.Add(&req.Info, opts, req.Category, req.SavePath)
	if err != nil {
		return nil, err
	}
	if req.StartNow {
		if err := a.manager.StartTask(task.ID); err != nil {
			return task, err
		}
	}
	return task, nil
}

// StartTask 开始 / 继续任务
func (a *App) StartTask(id string) error {
	return a.manager.StartTask(id)
}

// RestartTask 重新下载单个任务
func (a *App) RestartTask(id string) error {
	return a.manager.RestartTask(id)
}

// PauseTask 暂停任务
func (a *App) PauseTask(id string) error {
	return a.manager.PauseTask(id)
}

// CancelTask 取消任务
func (a *App) CancelTask(id string) error {
	return a.manager.CancelTask(id)
}

// RemoveTask 删除任务
func (a *App) RemoveTask(id string, deleteFile bool) error {
	return a.manager.RemoveTask(id, deleteFile)
}

// StartAll 开始全部任务
func (a *App) StartAll() {
	a.manager.StartAll()
}

// PauseAll 暂停全部任务
func (a *App) PauseAll() {
	a.manager.PauseAll()
}

// RestartAll 重新开始全部任务
func (a *App) RestartAll() {
	a.manager.RestartAll()
}

// ClearAll 清空任务列表
func (a *App) ClearAll(deleteFiles bool) {
	a.manager.ClearAll(deleteFiles)
}

// SetTaskLimit 设置单任务限速（字节/秒）
func (a *App) SetTaskLimit(id string, rate int64) error {
	return a.manager.SetTaskLimit(id, rate)
}

// SetGlobalLimit 设置全局限速（字节/秒）
func (a *App) SetGlobalLimit(rate int64) {
	a.manager.SetGlobalLimit(rate)
	a.cfg.Connection.GlobalLimit = rate
	_ = a.cfg.Save()
}

// GetTaskFilePath 获取任务保存的文件路径
func (a *App) GetTaskFilePath(id string) string {
	return a.manager.TaskFilePath(id)
}

// ResolveDownloadPath 返回下载目录中不与已有文件重名的完整路径。
// 文件信息页用它展示自动重命名后的路径（alipan.jar → alipan_2.jar）。
func (a *App) ResolveDownloadPath(savePath, fileName string) string {
	return downloader.UniqueFilePath(savePath, fileName)
}

// GetSystemProxy 检测当前系统代理设置，供界面提示「下载是否走代理」。
//
// Windows 的系统代理保存在注册表中，Go 自带的 ProxyFromEnvironment 读不到，
// 因此这里走 downloader 包里专门的检测逻辑。
func (a *App) GetSystemProxy() models.SystemProxyInfo {
	return downloader.DetectSystemProxy()
}

// GetOptions 读取配置
func (a *App) GetOptions() *config.Config {
	return a.cfg.Get()
}

// SetTheme 切换界面主题，并同步窗口底色。
//
// 主题本身由配置（选项 → 常规）负责持久化，这里只把窗口底色（WebView 背景）
// 跟着切换，避免切换瞬间在内容边缘残留上一套主题的底色。
func (a *App) SetTheme(theme string) error {
	a.applyWindowBackground(theme)
	return nil
}

// applyWindowBackground 把窗口底色设置为当前主题的底色
func (a *App) applyWindowBackground(theme string) {
	if a.ctx == nil {
		return
	}
	r, g, b := themeBackground(theme)
	wruntime.WindowSetBackgroundColour(a.ctx, r, g, b, 255)
}

// themeBackground 返回主题对应的窗口底色，与前端 style.css 中的 --bg 保持一致
func themeBackground(theme string) (uint8, uint8, uint8) {
	if config.NormalizeTheme(theme) == config.ThemeLight {
		return 242, 244, 247
	}
	return 24, 26, 31
}

// SaveOptions 保存配置
func (a *App) SaveOptions(cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("配置无效")
	}
	if cfg.Download.UserAgent == "" {
		cfg.Download.UserAgent = config.DefaultUA
	}
	cfg.Complete.CompleteAction = config.NormalizeCompleteAction(cfg.Complete.CompleteAction)
	if err := a.cfg.Apply(cfg); err != nil {
		return err
	}
	a.manager.SetConfig(a.cfg)
	return nil
}

// SelectDirectory 选择文件夹
func (a *App) SelectDirectory(defaultDir string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用未就绪")
	}
	return wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:            "选择保存目录",
		DefaultDirectory: defaultDir,
	})
}

// SelectFile 选择文件
func (a *App) SelectFile(title, defaultDir string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用未就绪")
	}
	return wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:            title,
		DefaultDirectory: defaultDir,
	})
}

// SelectCookieFile 选择 Cookie 文件。
//
// 单独开一个方法，而不是给 SelectFile 加过滤条件，
// 是为了不动已有的调用方（Wails 绑定也就不用重新生成）。
func (a *App) SelectCookieFile(defaultDir string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用未就绪")
	}
	return wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:            "选择 Cookie 文件",
		DefaultDirectory: defaultDir,
		Filters: []wruntime.FileFilter{
			{DisplayName: "Cookie 文件 (*.txt)", Pattern: "*.txt"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
}

// SaveFileDialog 选择保存文件路径
func (a *App) SaveFileDialog(title, defaultDir, defaultName string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用未就绪")
	}
	return wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title:            title,
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultName,
	})
}

// OpenPath 打开文件或所在文件夹
func (a *App) OpenPath(path string, reveal bool) error {
	if path == "" {
		return fmt.Errorf("路径为空")
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("文件不存在: %s", path)
	}

	switch runtime.GOOS {
	case "windows":
		if reveal {
			return hiddenexec.Command("explorer", "/select,", path).Start()
		}
		return hiddenexec.Command("explorer", path).Start()
	case "darwin":
		if reveal {
			return hiddenexec.Command("open", "-R", path).Start()
		}
		return hiddenexec.Command("open", path).Start()
	default:
		if reveal {
			return hiddenexec.Command("xdg-open", filepathDir(path)).Start()
		}
		return hiddenexec.Command("xdg-open", path).Start()
	}
}

func filepathDir(p string) string {
	idx := strings.LastIndexAny(p, `/\`)
	if idx <= 0 {
		return "."
	}
	return p[:idx]
}

// Shutdown 关机
func (a *App) Shutdown() error {
	switch runtime.GOOS {
	case "windows":
		return hiddenexec.Command("shutdown", "/s", "/t", "30").Start()
	case "darwin":
		return hiddenexec.Command("osascript", "-e", "tell app \"System Events\" to shut down").Start()
	default:
		return hiddenexec.Command("shutdown", "-h", "now").Start()
	}
}

// ImportList 导入下载列表（每行一个链接）
func (a *App) ImportList(path string, startNow bool) ([]*models.Task, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	created := make([]*models.Task, 0)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := downloader.ValidateURL(line); err != nil {
			continue
		}
		info, err := a.ProbeFile(line, "", "", "", "")
		if err != nil {
			continue
		}
		req := models.TaskRequest{
			Info:     *info,
			SavePath: a.cfg.Download.SavePath,
			Category: "常规",
			Threads:  a.cfg.Connection.DefaultThreads,
			StartNow: startNow,
		}
		task, err := a.AddTask(req)
		if err != nil {
			continue
		}
		created = append(created, task)
	}
	return created, nil
}

// ExportList 导出下载列表
func (a *App) ExportList(path string) error {
	tasks := a.manager.List()
	var sb strings.Builder
	sb.WriteString("# GDM 下载列表\n")
	for _, t := range tasks {
		sb.WriteString(t.URL)
		sb.WriteString("\n")
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// StartClipboardMonitor 开始监视剪贴板中的下载链接
func (a *App) StartClipboardMonitor() error {
	a.clipboardMu.Lock()
	defer a.clipboardMu.Unlock()
	if a.clipboardStop == nil {
		a.clipboardStop = make(chan struct{})
	}
	select {
	case <-a.clipboardStop:
		a.clipboardStop = make(chan struct{})
	default:
	}
	stop := a.clipboardStop
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				text, err := wruntime.ClipboardGetText(a.ctx)
				if err != nil || strings.TrimSpace(text) == "" {
					continue
				}
				a.clipboardMu.Lock()
				changed := text != a.lastClip
				a.lastClip = text
				a.clipboardMu.Unlock()
				if !changed {
					continue
				}
				candidate := strings.TrimSpace(strings.Fields(text + " ")[0])
				if downloader.ValidateURL(candidate) == nil {
					a.bus.Emit("clipboard:link", candidate)
				}
			}
		}
	}()
	return nil
}

// StopClipboardMonitor 停止监视剪贴板
func (a *App) StopClipboardMonitor() {
	a.clipboardOnce.Do(func() {})
	a.clipboardMu.Lock()
	defer a.clipboardMu.Unlock()
	if a.clipboardStop != nil {
		select {
		case <-a.clipboardStop:
		default:
			close(a.clipboardStop)
		}
	}
}

// GetClipboardText 读取剪贴板文本
func (a *App) GetClipboardText() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用未就绪")
	}
	return wruntime.ClipboardGetText(a.ctx)
}

// GetAppInfo 应用信息
func (a *App) GetAppInfo() map[string]string {
	return map[string]string{
		"version":     Version,
		"name":        "GDM",
		"description": "支持多线程分块下载、断点续传与限速的下载管理器",
		"platform":    runtime.GOOS + "/" + runtime.GOARCH,
	}
}

// SetAutoStart 设置开机自启动
func (a *App) SetAutoStart(enabled bool) error {
	if err := autostart.Set(enabled); err != nil {
		return err
	}
	a.cfg.General.RunOnStartup = enabled
	return a.cfg.Save()
}

// GetAutoStart 返回开机自启动状态
func (a *App) GetAutoStart() bool {
	return autostart.IsEnabled()
}

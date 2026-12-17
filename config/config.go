package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ProxyType 代理类型
const (
	ProxyNone   = "none"
	ProxySystem = "system"
	ProxyManual = "manual"
)

// 界面主题
const (
	ThemeDark  = "dark"  // 暗黑模式（默认）
	ThemeLight = "light" // 白天模式
)

// ProxyConfig 代理配置
type ProxyConfig struct {
	Type     string `json:"type"` // none/system/manual
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// GeneralConfig 常规选项
type GeneralConfig struct {
	RunOnStartup     bool   `json:"runOnStartup"`
	MonitorClipboard bool   `json:"monitorClipboard"`
	MinimizeToTray   bool   `json:"minimizeToTray"`
	ShowDetailsPane  bool   `json:"showDetailsPane"`
	Theme            string `json:"theme"` // 界面主题：dark（默认）/ light
}

// ConnectionConfig 连接选项
type ConnectionConfig struct {
	DefaultThreads int   `json:"defaultThreads"`
	GlobalLimit    int64 `json:"globalLimit"` // 字节/秒，0 表示不限速
	ConnectTimeout int   `json:"connectTimeout"`
	RetryTimes     int   `json:"retryTimes"`
	// IdleTimeout 读空闲超时（秒）。
	//
	// 超过该时长没有收到任何数据即判定连接已僵死并主动断开重连，
	// 避免半开连接让某个分块永久阻塞、拖垮整体速度。0 表示关闭该保护。
	IdleTimeout int `json:"idleTimeout"`
}

// DownloadConfig 下载选项
type DownloadConfig struct {
	ShowStartDialog bool   `json:"showStartDialog"`
	ShowDoneDialog  bool   `json:"showDoneDialog"`
	UserAgent       string `json:"userAgent"`
	SavePath        string `json:"savePath"`
	AutoCategory    bool   `json:"autoCategory"`
	ChunkSize       int64  `json:"chunkSize"`
}

// CompleteConfig 下载完成选项（全局，对所有任务生效）
type CompleteConfig struct {
	CompleteAction string `json:"completeAction"` // none/openFile/openFolder/shutdown
	PlaySound      bool   `json:"playSound"`
	RemoveOnDone   bool   `json:"removeOnDone"`
}

// YoutubeConfig YouTube 解析相关配置
type YoutubeConfig struct {
	// ToolsDir 历史遗留：旧版本允许手动指定解析内核目录。
	//
	// 新版界面不再提供该项，内核目录由程序自己决定
	// （Windows 为 %LOCALAPPDATA%\GDM\tools，其余平台为 ~/GDM/tools）；
	// 这里只保留旧配置里的值，老用户已指定过的目录依然生效。
	ToolsDir string `json:"toolsDir"`
	// PreferredQuality 默认清晰度（如 "1080p"）；为空表示始终选最高可用。
	PreferredQuality string `json:"preferredQuality"`
	// ExtraArgs 传给 yt-dlp 的额外参数（空格分隔），
	// 例如 "--merge-output-format mp4 --retries 5"。
	ExtraArgs string `json:"extraArgs"`
	// CookiesFile Cookie 文件路径（Netscape 格式的 cookies.txt）。
	//
	// 新版 Chrome 的 Cookie 库启用了应用绑定加密，yt-dlp 读不出来，
	// --cookies-from-browser chrome 会直接失败；
	// 所以支持用户指定一个自己导出的 cookies.txt，解析时用 --cookies 传给它。
	CookiesFile string `json:"cookiesFile"`
	// FfmpegPath 历史遗留：旧版本允许手动指定 ffmpeg 可执行文件路径。
	//
	// 新版界面不再提供该项，ffmpeg 统一自动检测：内核目录 → 系统 PATH；
	// 这里只保留旧配置里的值，老用户已填的路径依然生效。
	FfmpegPath string `json:"ffmpegPath"`
}

// Config 应用配置
type Config struct {
	General    GeneralConfig    `json:"general"`
	Connection ConnectionConfig `json:"connection"`
	Download   DownloadConfig   `json:"download"`
	Complete   CompleteConfig   `json:"complete"`
	Proxy      ProxyConfig      `json:"proxy"`
	Youtube    YoutubeConfig    `json:"youtube"`

	path string
}

// DefaultUA 默认浏览器 UA
const DefaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36"

// Default 返回默认配置
func Default() *Config {
	return &Config{
		General: GeneralConfig{
			RunOnStartup:     false,
			MonitorClipboard: false,
			MinimizeToTray:   false,
			ShowDetailsPane:  true,
			Theme:            ThemeDark,
		},
		Connection: ConnectionConfig{
			DefaultThreads: 8,
			GlobalLimit:    0,
			ConnectTimeout: 30,
			RetryTimes:     3,
			IdleTimeout:    30,
		},
		Download: DownloadConfig{
			ShowStartDialog: true,
			ShowDoneDialog:  true,
			UserAgent:       DefaultUA,
			SavePath:        defaultSavePath(),
			AutoCategory:    false,
			ChunkSize:       4 * 1024 * 1024,
		},
		Complete: CompleteConfig{
			CompleteAction: "none",
			PlaySound:      false,
			RemoveOnDone:   false,
		},
		Proxy: ProxyConfig{Type: ProxySystem},
		Youtube: YoutubeConfig{
			ToolsDir:         "",
			PreferredQuality: "",
			ExtraArgs:        "",
			CookiesFile:      "",
		},
	}
}

func defaultSavePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(home, "Downloads")
	case "darwin":
		return filepath.Join(home, "Downloads")
	default:
		return filepath.Join(home, "Downloads")
	}
}

// Dir 返回配置文件所在目录
func Dir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base, err = os.UserHomeDir()
		if err != nil {
			return "."
		}
	}
	return filepath.Join(base, "GDM")
}

// Path 返回配置文件路径
func Path() string {
	return filepath.Join(Dir(), "config.json")
}

// Load 读取配置，文件不存在时返回默认配置
func Load() (*Config, error) {
	c := Default()
	c.path = Path()

	data, err := os.ReadFile(c.path)
	if err != nil {
		if os.IsNotExist(err) {
			_ = c.Save()
			return c, nil
		}
		return c, err
	}
	if err := json.Unmarshal(data, c); err != nil {
		return c, err
	}
	if c.Connection.DefaultThreads <= 0 {
		c.Connection.DefaultThreads = 8
	}
	if c.Connection.ConnectTimeout <= 0 {
		c.Connection.ConnectTimeout = 30
	}
	if c.Connection.RetryTimes < 0 {
		c.Connection.RetryTimes = 3
	}
	if c.Connection.IdleTimeout < 0 {
		c.Connection.IdleTimeout = 0
	}
	if c.Download.ChunkSize <= 0 {
		c.Download.ChunkSize = 4 * 1024 * 1024
	}
	if c.Download.UserAgent == "" {
		c.Download.UserAgent = DefaultUA
	}
	// 旧配置文件里没有 complete 段，完成动作回退为「无操作」
	c.Complete.CompleteAction = NormalizeCompleteAction(c.Complete.CompleteAction)
	// 旧配置文件里没有 theme 字段，解析后为空串，统一回退到暗黑主题
	c.General.Theme = NormalizeTheme(c.General.Theme)
	// 旧配置文件里没有 proxy 字段（或 type 为空），统一回退到系统代理
	c.Proxy.Type = NormalizeProxyType(c.Proxy.Type)
	// 旧配置文件里没有 youtube 段，字段留空即可：
	// ToolsDir 为空表示使用默认目录，ExtraArgs 为空表示不追加额外参数
	c.Youtube.ToolsDir = strings.TrimSpace(c.Youtube.ToolsDir)
	c.Youtube.ExtraArgs = strings.TrimSpace(c.Youtube.ExtraArgs)
	c.Youtube.PreferredQuality = strings.TrimSpace(c.Youtube.PreferredQuality)
	c.Youtube.CookiesFile = strings.TrimSpace(c.Youtube.CookiesFile)
	c.Youtube.FfmpegPath = strings.TrimSpace(c.Youtube.FfmpegPath)
	return c, nil
}

// NormalizeProxyType 归一化代理类型，非法值一律回退到系统代理
func NormalizeProxyType(t string) string {
	switch t {
	case ProxyNone, ProxySystem, ProxyManual:
		return t
	}
	return ProxySystem
}

// NormalizeCompleteAction 归一化完成动作，非法值一律回退到「无操作」
func NormalizeCompleteAction(action string) string {
	switch action {
	case "openFile", "openFolder", "shutdown":
		return action
	default:
		return "none"
	}
}

// NormalizeTheme 归一化主题名称，非法值一律回退到暗黑主题
func NormalizeTheme(theme string) string {
	if theme == ThemeLight {
		return ThemeLight
	}
	return ThemeDark
}

// Save 写入配置文件
func (c *Config) Save() error {
	if c.path == "" {
		c.path = Path()
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Get 返回配置快照
func (c *Config) Get() *Config {
	cp := *c
	return &cp
}

// Apply 使用外部配置覆盖当前配置并持久化
func (c *Config) Apply(other *Config) error {
	c.General = other.General
	c.Connection = other.Connection
	c.Download = other.Download
	c.Complete = other.Complete
	c.Proxy = other.Proxy
	c.Youtube = other.Youtube
	return c.Save()
}

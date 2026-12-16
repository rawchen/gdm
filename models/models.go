package models

import "time"

// 任务状态
const (
	StatusWaiting    = "waiting"
	StatusConnecting = "connecting"
	StatusRunning    = "running"
	StatusPaused     = "paused"
	StatusDone       = "done"
	StatusFailed     = "failed"
)

// 线程状态
const (
	ThreadGet          = "get"
	ThreadConnected    = "connected"
	ThreadReceiving    = "receiving"
	ThreadDisconnected = "disconnected"
	ThreadDone         = "done"
	ThreadFailed       = "failed"
)

// 下载完成后的动作
const (
	ActionNone       = "none"
	ActionOpenFile   = "openFile"
	ActionOpenFolder = "openFolder"
	ActionShutdown   = "shutdown"
)

// 分类
var Categories = []string{"常规", "文档", "音乐", "视频", "程序", "压缩包"}

// Thread 表示一个下载线程（一条连接 / 工作协程）
//
// 注意：这里的「线程」不再等同于「文件的一段」。
// 新的下载引擎采用「小块队列 + 工作池」模型：
// 线程数 = 最大并发连接数，文件被切成 ChunkSize 大小的块后由线程从队列中领取，
// 因此线程负责的区间（Start/End）会随领取的块动态变化。
type Thread struct {
	Index      int    `json:"index"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	Downloaded int64  `json:"downloaded"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
}

// Task 表示一个下载任务
type Task struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"`
	FileName    string    `json:"fileName"`
	SavePath    string    `json:"savePath"`
	Category    string    `json:"category"`
	TotalSize   int64     `json:"totalSize"`
	Downloaded  int64     `json:"downloaded"`
	Status      string    `json:"status"`
	Resumable   bool      `json:"resumable"`
	Speed       int64     `json:"speed"`
	LastConnect time.Time `json:"lastConnect"`
	Threads     []Thread  `json:"threads"`

	// 分块下载状态（断点续传用）
	//
	// 下载引擎把文件切成 ChunkSize 大小的块并发下载，块的完成情况用位图记录，
	// 续传时据此跳过已完成的块，避免重复下载。
	ChunkSize   int64  `json:"chunkSize,omitempty"`
	ChunkCount  int    `json:"chunkCount,omitempty"`
	ChunkBitmap string `json:"chunkBitmap,omitempty"`

	// 扩展字段
	CreatedAt   time.Time `json:"createdAt"`
	FinishedAt  time.Time `json:"finishedAt"`
	Error       string    `json:"error"`
	ContentType string    `json:"contentType"`
	ETag        string    `json:"etag"`
	TaskLimit   int64     `json:"taskLimit"` // 单任务限速（字节/秒），0 表示不限

	// 完成选项的旧任务快照：实际完成行为统一读取全局配置（设置 → 完成），
	// 这里保留字段仅为兼容已持久化的旧任务数据，界面不再允许逐任务设置。
	CompleteAction string `json:"completeAction"`
	PlaySound      bool   `json:"playSound"`
	RemoveOnDone   bool   `json:"removeOnDone"`

	// UserAgent 该任务实际使用的 User-Agent。
	//
	// 探测阶段已确认过可用组合，续传时沿用同一个值，
	// 避免重启后又被 CDN 按非浏览器 UA 限速。
	UserAgent string `json:"userAgent,omitempty"`

	// SourceURL 任务的来源地址（用户提交的原始链接）。
	//
	// 下载链接存在二次跳转时，URL 保存跳转后的真实地址（直连更稳，
	// 见 manager.Add 的说明）；这里保留原始地址用于界面展示，
	// 以及真实地址的签名过期后重新解析出新地址。
	SourceURL string `json:"sourceUrl,omitempty"`

	// Parts 多段下载的远端片段列表（见 FilePart）。
	//
	// B 站 DASH 的音视频分开存放，下载时按这里的区间拼装成一个 mp4。
	Parts []FilePart `json:"parts,omitempty"`

	// DataOffset 目标文件中远端数据的起始偏移，[0, DataOffset) 是本地文件头
	DataOffset int64 `json:"dataOffset,omitempty"`

	// PrefixData 本地生成的文件头内容（base64），续传时原样写回
	PrefixData string `json:"prefixData,omitempty"`

	// Resolver 重新解析下载地址的方式标识（如 "bilibili"）。
	//
	// 远端地址带时效签名，过期后需要按该标识重新签发，
	// 但文件布局（各段偏移）必须保持不变，否则续传会写错位置。
	Resolver string `json:"resolver,omitempty"`

	// ResolverData 重新解析时需要的参数（JSON 字符串）
	ResolverData string `json:"resolverData,omitempty"`
}

// Clone 返回任务的深拷贝，避免并发读写冲突
func (t *Task) Clone() *Task {
	if t == nil {
		return nil
	}
	cp := *t
	cp.Threads = make([]Thread, len(t.Threads))
	copy(cp.Threads, t.Threads)
	return &cp
}

// FilePart 描述远端文件的一段，映射到目标文件的指定区间。
//
// 用于「一个文件由多个远端片段拼成」的场景，例如 B 站 DASH 的
// 视频流与音频流分开存放，需要各自下载后再拼进同一个 mp4。
type FilePart struct {
	// URL 该段的远端地址
	URL string `json:"url"`
	// RemoteStart 远端起始偏移（含）
	RemoteStart int64 `json:"remoteStart"`
	// RemoteEnd 远端结束偏移（含）；-1 表示一直读到结尾
	RemoteEnd int64 `json:"remoteEnd"`
	// FileStart 该段写入目标文件的起始偏移
	FileStart int64 `json:"fileStart"`
	// Size 该段字节数；0 表示长度未知
	Size int64 `json:"size"`
}

// FileInfo 为探测得到的文件信息
type FileInfo struct {
	URL          string `json:"url"`
	FinalURL     string `json:"finalUrl"`
	FileName     string `json:"fileName"`
	ContentType  string `json:"contentType"`
	TotalSize    int64  `json:"totalSize"`
	Resumable    bool   `json:"resumable"`
	Ext          string `json:"ext"`
	ETag         string `json:"etag"`
	LastModified string `json:"lastModified"`
	AcceptRanges string `json:"acceptRanges"`

	// Parts 多段下载的远端片段列表。
	//
	// 为空时表示普通的单 URL 下载；非空时目标文件由这些片段按
	// FileStart 拼装而成（前面的部分由本地生成，见 Task.PrefixData）。
	Parts []FilePart `json:"parts,omitempty"`

	// DataOffset 目标文件中「远端数据」的起始偏移。
	//
	// [0, DataOffset) 是本地生成的文件头（例如合并后的 mp4 头），
	// 不参与网络下载，续传时按已完成计入进度。
	DataOffset int64 `json:"dataOffset,omitempty"`

	// PrefixData 本地生成的文件头内容（base64）。
	//
	// 断点续传时必须原样写回，否则文件头会被远端数据覆盖导致损坏。
	PrefixData string `json:"prefixData,omitempty"`

	// Resolver 重新解析下载地址的方式标识（如 "bilibili"）
	Resolver string `json:"resolver,omitempty"`

	// ResolverData 重新解析时需要的参数（JSON 字符串）
	ResolverData string `json:"resolverData,omitempty"`

	// UserAgent 探测阶段实际生效的 User-Agent。
	//
	// 不同 CDN 对 UA 的策略完全相反（有的对浏览器 UA 降速，有的对浏览器 UA 返回 404），
	// 因此探测阶段会依次尝试「带 UA」与「不带 UA」，并把真正可用的那个记录下来，
	// 下载阶段直接沿用，避免下载过程中再发生「全局降级」导致整任务被 CDN 限速。
	UserAgent string `json:"userAgent,omitempty"`

	// Note 提示信息，例如画质被服务端降级的情况说明。
	Note string `json:"note,omitempty"`
}

// SystemProxyInfo 系统代理检测结果，用于界面提示当前下载是否走代理
type SystemProxyInfo struct {
	// Enabled 系统代理开关是否处于打开状态
	Enabled bool `json:"enabled"`
	// Address 代理地址，例如 http://127.0.0.1:7897
	Address string `json:"address"`
	// Bypass 绕过列表
	Bypass string `json:"bypass"`
	// PAC 自动配置脚本地址
	PAC string `json:"pac"`
	// Source 代理来源：system（系统设置）/ env（环境变量）/ none（直连）
	Source string `json:"source"`
}

// TaskRequest 前端发起的下载请求
type TaskRequest struct {
	Info           FileInfo `json:"info"`
	SavePath       string   `json:"savePath"`
	Category       string   `json:"category"`
	Threads        int      `json:"threads"`
	TaskLimit      int64    `json:"taskLimit"`
	CompleteAction string   `json:"completeAction"`
	PlaySound      bool     `json:"playSound"`
	RemoveOnDone   bool     `json:"removeOnDone"`
	StartNow       bool     `json:"startNow"`
	Username       string   `json:"username"`
	Password       string   `json:"password"`
	Cookie         string   `json:"cookie"`
	Referer        string   `json:"referer"`
}

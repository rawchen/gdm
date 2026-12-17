package downloader

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"GDM/config"
	"GDM/models"
)

const (
	stateIdle    = "idle"
	stateRunning = "running"
	statePaused  = "paused"
	stateCancel  = "cancel"
	stateDone    = "done"
	stateFailed  = "failed"
)

// Options 创建任务时的可选项
type Options struct {
	RequestOptions RequestOptions
	Threads        int
	ChunkSize      int64
	TaskLimit      int64
	CompleteAction string
	PlaySound      bool
	RemoveOnDone   bool
	// Discard 仅丢弃数据不落盘（用于测速与诊断网络瓶颈）
	Discard bool

	// Prefix 本地生成的文件头内容。
	//
	// 目标文件的 [0, len(Prefix)) 由本地写入，不参与网络下载；
	// 断点续传时也会重新写回，保证文件头不被远端数据覆盖。
	Prefix []byte

	// ResolveParts 多段下载时重新签发远端地址的回调。
	//
	// 远端地址通常带时效签名，过期后需要重新签发；
	// 回调只应更新地址，文件布局（各段偏移）必须保持不变。
	ResolveParts func() ([]models.FilePart, error)

	// PostProcess 下载完成后的本地修复回调。
	//
	// 有些站点的文件由「本地生成的文件头 + 多段远端数据」拼成，
	// 文件头里声明的信息需要与远端数据在下载完成后做一次本地对齐
	// （例如修正分片 MP4 的轨道号），否则播放器无法正确解析。
	// 回调返回错误会让任务标记为失败，文件仍然保留。
	//
	// report 用于汇报修复过程的进度（例如「正在合成 MP4…」）。
	// 返回的路径是修复后的最终文件路径：与传入路径不同的话，
	// 任务的文件名与大小会按新文件更新（例如 ffmpeg 合成出的 MP4）。
	PostProcess func(path string, report func(string)) (string, error)
}

// segment 表示一个工作线程（一条独立连接）。
//
// 注意：线程不再等同于「文件的一段」。文件被切成小块后由线程从队列中领取，
// 因此线程负责的区间会随领取的块动态变化（见 setRange）。
type segment struct {
	mu         sync.Mutex
	index      int
	start      int64
	end        int64
	downloaded int64
	status     string
	message    string
	// file 该线程独占的写句柄。
	//
	// Windows 上 os.File.WriteAt 会在句柄内部加写锁，
	// 多个线程共享同一句柄会被完全串行化；每线程一个句柄才能真正并行写盘。
	file *os.File
}

func (s *segment) snapshot() models.Thread {
	s.mu.Lock()
	defer s.mu.Unlock()
	return models.Thread{
		Index:      s.index,
		Start:      s.start,
		End:        s.end,
		Downloaded: s.downloaded,
		Status:     s.status,
		Message:    s.message,
	}
}

func (s *segment) setStatus(status, message string) {
	s.mu.Lock()
	s.status = status
	s.message = message
	s.mu.Unlock()
}

// setRange 更新线程当前负责的区间
func (s *segment) setRange(start, end int64) {
	s.mu.Lock()
	s.start = start
	s.end = end
	s.mu.Unlock()
}

func (s *segment) add(n int64) int64 {
	s.mu.Lock()
	s.downloaded += n
	v := s.downloaded
	s.mu.Unlock()
	return v
}

// Task 单个下载任务（内部管理多个下载线程）
type Task struct {
	mu    sync.RWMutex
	model *models.Task
	opts  Options
	cfg   *config.Config

	client *http.Client
	segs   []*segment
	// discard 为 true 时只下载不落盘，用于测速诊断
	discard bool
	// forceTruncate 重新下载时清空旧文件内容，避免残留字节
	forceTruncate bool

	file   atomic.Pointer[os.File]
	cancel context.CancelFunc
	state  string
	limit  *Limiter
	global *Limiter

	// activeUA 探测阶段确认可用的 User-Agent。
	//
	// 下载过程中不再做「全局降级」：某个节点返回 403/404 时，
	// 只让当前这条连接改用无 UA 重试，其它连接不受影响，
	// 避免整个任务被 CDN 按非浏览器 UA 限速。
	activeUA atomic.Pointer[string]

	// 分块下载状态
	chunks     chunkFlags
	chunkSize  int64
	chunkCount int

	// 多段下载（同一个文件由多个远端片段拼成）。
	//
	// parts 为空时是普通的单 URL 下载；非空时每个分块都归属其中一段，
	// 由 plan 记录分块与片段的对应关系。
	parts      []models.FilePart
	dataOffset int64
	prefix     []byte
	plan       []chunk

	// 续传信息（来自持久化状态）
	restoreBitmap    string
	restoreChunkSize int64
	restoreChunkCnt  int
	restoreLegacy    []models.Thread

	// outstanding 尚未完成（未成功也未判定失败）的分块数
	outstanding int64

	// recvBytes 累计从网络收到的字节数（用于速度统计与进度显示）
	recvBytes int64
	// restoredBytes 续传时磁盘上已存在的字节数
	restoredBytes int64
	// maxDownloaded 展示过的最大下载字节数。
	// 暂停时正在下载的分块会写入部分数据但不计入完整块；继续时这些分块会重下，
	// 重新核算的已下载字节数会小于暂停时的显示值，用历史最大值避免进度回退。
	maxDownloaded int64

	// failMu 保护 failures
	failMu   sync.Mutex
	failures []string

	// postStates 后处理开始前各线程的状态快照。
	//
	// 后处理（本地修复 / ffmpeg 封装）期间，界面上会把线程提示换成
	// 「正在用 ffmpeg 封装 WebM…」这类文案，结束后必须还原，
	// 否则任务早已完成，界面却还挂着进行中的提示，看着像卡死。
	postStates []threadState

	// urlMu 保护地址刷新，避免多线程同时触发重复的重新解析
	urlMu sync.Mutex
	// lastURLRefresh 上次刷新下载地址的时间（用于节流）
	lastURLRefresh time.Time

	// uaFail 统计「带 UA 请求被拒」的次数，uaFailOK 统计回退到无 UA 后的成功次数。
	// 当两者都达到阈值时，说明该站点确实不接受浏览器 UA，
	// 此时才把 UA 全局降级，避免个别节点的偶发错误导致整任务被限速。
	uaFail   int64
	uaFailOK int64

	// speedGen 速度循环代数：暂停后继续会启动新的速度循环，
	// 旧循环退出时不得清零新循环刚写入的速度。
	speedGen int64

	// OnProgress 进度回调
	OnProgress func(*models.Task)
	// OnDone 完成回调
	OnDone func(*models.Task)
}

// NewTask 创建一个下载任务
func NewTask(model *models.Task, cfg *config.Config, opts Options, global *Limiter) (*Task, error) {
	if opts.Threads <= 0 {
		opts.Threads = cfg.Connection.DefaultThreads
	}
	if opts.Threads <= 0 {
		opts.Threads = 8
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = cfg.Download.ChunkSize
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = defaultChunkSize
	}
	if opts.CompleteAction == "" {
		opts.CompleteAction = models.ActionNone
	}
	client, err := newHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	t := &Task{
		model:  model,
		opts:   opts,
		cfg:    cfg,
		client: client,
		global: global,
		state:  stateIdle,
	}
	t.limit = NewLimiter(opts.TaskLimit)
	t.discard = opts.Discard
	ua := opts.RequestOptions.UserAgent
	t.activeUA.Store(&ua)
	t.initParts(model)
	t.ensureSegments()
	return t, nil
}

// initParts 初始化多段下载信息（片段列表、本地文件头、数据起始偏移）。
//
// 这些信息随任务持久化，重启后从模型里恢复，保证断点续传时
// 写入位置与已下载的分块位置一致。
func (t *Task) initParts(model *models.Task) {
	if model == nil {
		return
	}
	t.parts = model.Parts
	t.dataOffset = model.DataOffset
	if model.PrefixData != "" {
		if prefix, err := base64.StdEncoding.DecodeString(model.PrefixData); err == nil {
			t.prefix = prefix
		}
	}
	if len(t.parts) == 0 {
		t.dataOffset = 0
		t.prefix = nil
	}
}

// currentOptions 返回当前生效的请求选项
func (t *Task) currentOptions() RequestOptions {
	opts := t.opts.RequestOptions
	if p := t.activeUA.Load(); p != nil {
		opts.UserAgent = *p
	}
	return opts
}

// shouldRetryWithoutUA 判断状态码是否可能由 UA 策略导致
func shouldRetryWithoutUA(code int) bool {
	switch code {
	case http.StatusForbidden, http.StatusNotFound, http.StatusNotAcceptable:
		return true
	}
	return false
}

// downloadURL 返回当前用于下载的地址。
//
// 存在二次跳转时它是真实地址（跳转后的最终 URL）；签名过期刷新后会被替换。
func (t *Task) downloadURL() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.model.URL
}

// refreshURL 用原始地址重新解析出真实地址，返回是否刷新成功。
//
// 真实地址通常带时效签名（如 OSS 的 x-oss-expires=900），
// 大文件下载超过有效期后会返回 403。此时回到原始分享链接重新解析，
// 就能拿到新的签名地址，下载可以继续。
func (t *Task) refreshURL() bool {
	t.mu.RLock()
	source := t.model.SourceURL
	current := t.model.URL
	t.mu.RUnlock()
	if source == "" || source == current {
		return false
	}

	// 节流：多个线程几乎同时遇到过期时只重新解析一次
	t.urlMu.Lock()
	if time.Since(t.lastURLRefresh) < urlRefreshInterval {
		t.urlMu.Unlock()
		return false
	}
	t.lastURLRefresh = time.Now()
	t.urlMu.Unlock()

	newURL, err := resolveFinalURL(source, t.currentOptions(), t.client)
	if err != nil || newURL == "" {
		return false
	}

	t.mu.Lock()
	t.model.URL = newURL
	t.mu.Unlock()
	return true
}

// hasParts 判断是否为多段下载
func (t *Task) hasParts() bool {
	return len(t.parts) > 0
}

// refreshParts 重新签发多段下载的远端地址，返回是否刷新成功。
//
// 只更新地址，不改动文件布局：各段在目标文件中的位置必须保持不变，
// 否则续传时已下载的字节会写错地方，得到损坏的文件。
// 新旧布局不一致时直接放弃刷新，让该分块失败并由上层提示重新下载。
func (t *Task) refreshParts() bool {
	if t.opts.ResolveParts == nil {
		return false
	}
	// 节流：多个线程几乎同时遇到过期时只重新签发一次
	t.urlMu.Lock()
	if time.Since(t.lastURLRefresh) < urlRefreshInterval {
		t.urlMu.Unlock()
		return false
	}
	t.lastURLRefresh = time.Now()
	t.urlMu.Unlock()

	parts, err := t.opts.ResolveParts()
	if err != nil || len(parts) != len(t.parts) {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range parts {
		old := t.parts[i]
		newPart := parts[i]
		// 布局必须一致，否则放弃
		if old.FileStart != newPart.FileStart || old.Size != newPart.Size ||
			old.RemoteStart != newPart.RemoteStart || old.RemoteEnd != newPart.RemoteEnd {
			return false
		}
		if newPart.URL != "" {
			old.URL = newPart.URL
			t.parts[i] = old
		}
	}
	return true
}

// resolveFinalURL 解析出原始地址跟随重定向后的真实地址。
func resolveFinalURL(rawURL string, opts RequestOptions, client *http.Client) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	opts.Apply(req)
	// 只取首字节，避免探测时把整个文件拉下来
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	final := resp.Request.URL.String()
	if final == "" || final == rawURL {
		return "", nil
	}
	return final, nil
}

// Model 返回任务模型副本
func (t *Task) Model() *models.Task {
	return t.Snapshot()
}

// FilePath 任务的完整保存路径
func (t *Task) FilePath() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return filepath.Join(t.model.SavePath, t.model.FileName)
}

// threadState 线程状态快照
type threadState struct {
	status  string
	message string
}

// reportPostProcess 汇报下载后处理（本地修复 / ffmpeg 合成）阶段的状态。
//
// 合成 MP4 之类的步骤可能跑上几十秒，期间任务状态还是「下载中」，
// 这里把各线程的提示换成当前正在做的事，避免界面看起来像卡住了。
func (t *Task) reportPostProcess(msg string) {
	t.mu.RLock()
	segs := append([]*segment(nil), t.segs...)
	t.mu.RUnlock()
	for _, s := range segs {
		s.setStatus(models.ThreadReceiving, msg)
	}
	if t.OnProgress != nil {
		t.OnProgress(t.Snapshot())
	}
}

// beginPostProcess 记录后处理开始前的线程状态，供结束后还原。
func (t *Task) beginPostProcess() {
	t.mu.RLock()
	segs := append([]*segment(nil), t.segs...)
	t.mu.RUnlock()

	states := make([]threadState, len(segs))
	for i, s := range segs {
		s.mu.Lock()
		states[i] = threadState{status: s.status, message: s.message}
		s.mu.Unlock()
	}
	t.mu.Lock()
	t.postStates = states
	t.mu.Unlock()
}

// endPostProcess 还原后处理前的线程状态。
//
// 不还原的话，任务明明已经完成，界面上却还显示
// 「正在接收数据-正在用 ffmpeg 封装 WebM…」，看着像卡死。
func (t *Task) endPostProcess() {
	t.mu.Lock()
	states := t.postStates
	t.postStates = nil
	t.mu.Unlock()
	if len(states) == 0 {
		return
	}
	t.mu.RLock()
	segs := append([]*segment(nil), t.segs...)
	t.mu.RUnlock()
	for i, s := range segs {
		if i >= len(states) {
			break
		}
		s.setStatus(states[i].status, states[i].message)
	}
}

// applyFinalPath 记录后处理阶段产出的新文件。
//
// 例如用 ffmpeg 把 webm 视频流合上音频：文件名可能不变，但大小变了，
// 任务模型要跟着更新，否则列表里显示的还是旧文件名与旧大小。
func (t *Task) applyFinalPath(finalPath string) {
	var size int64
	if info, err := os.Stat(finalPath); err == nil {
		size = info.Size()
	}
	t.mu.Lock()
	t.model.FileName = filepath.Base(finalPath)
	if size > 0 {
		t.model.TotalSize = size
		t.model.Downloaded = size
	}
	t.mu.Unlock()

	// 进度显示取的是「网络收到的字节数」（downloadedBytes），
	// 它只统计下载引擎收到的数据，不含后处理补进去的音频流。
	// 这里把历史最大值一并抬到新大小，否则合成完成后进度会永远
	// 停在 98% 之类的位置（322.4MB / 326.2MB），看着像没下完。
	if size > 0 {
		for {
			peak := atomic.LoadInt64(&t.maxDownloaded)
			if size <= peak {
				break
			}
			if atomic.CompareAndSwapInt64(&t.maxDownloaded, peak, size) {
				break
			}
		}
	}
}

// Snapshot 返回任务当前状态快照
func (t *Task) Snapshot() *models.Task {
	t.mu.RLock()
	m := *t.model
	chunkSize, chunkCount, chunks := t.chunkSize, t.chunkCount, t.chunks
	segs := t.segs
	t.mu.RUnlock()

	threads := make([]models.Thread, 0, len(segs))
	for _, s := range segs {
		threads = append(threads, s.snapshot())
	}
	m.Threads = threads
	// 运行期进度为 0（例如刚启动软件、任务还未 Start）时，
	// 保留持久化里已保存的下载进度，确保打开软件即可看到上次进度。
	if downloaded := t.downloadedBytes(); downloaded > 0 {
		m.Downloaded = downloaded
	}
	m.ChunkSize = chunkSize
	m.ChunkCount = chunkCount
	if len(chunks) > 0 {
		m.ChunkBitmap = chunks.encode()
	}
	return &m
}

// downloadedBytes 已下载字节数（续传部分 + 本次收到的网络字节）
func (t *Task) downloadedBytes() int64 {
	total := atomic.LoadInt64(&t.restoredBytes) + atomic.LoadInt64(&t.recvBytes)
	if t.model.TotalSize > 0 && total > t.model.TotalSize {
		total = t.model.TotalSize
	}
	// 未完成分块在继续下载时会重下，导致重新核算的字节数暂时变小。
	// 对外展示取历史最大值，保证进度不回退；实际字节追上后自然继续增长。
	for {
		peak := atomic.LoadInt64(&t.maxDownloaded)
		if total <= peak {
			return peak
		}
		if atomic.CompareAndSwapInt64(&t.maxDownloaded, peak, total) {
			return total
		}
	}
}

// Restore 恢复持久化的下载进度（用于断点续传）
func (t *Task) Restore(model *models.Task) {
	if model == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if model.ChunkBitmap != "" && model.ChunkSize > 0 && model.ChunkCount > 0 {
		t.restoreBitmap = model.ChunkBitmap
		t.restoreChunkSize = model.ChunkSize
		t.restoreChunkCnt = model.ChunkCount
	} else {
		// 旧版本状态：只有每个线程已下载的前缀长度
		t.restoreLegacy = model.Threads
	}
	// 把持久化的进度预置到运行期计数器：任务在 Start 之前
	// recvBytes/restoredBytes 均为 0，若不预置，启动后的快照会把进度显示成 0。
	// Start 时会依据分块位图重新核算 restoredBytes，不会造成重复累加。
	if model.Downloaded > 0 {
		atomic.StoreInt64(&t.restoredBytes, model.Downloaded)
		atomic.StoreInt64(&t.maxDownloaded, model.Downloaded)
	}
}

// prepare 准备文件与分块
func (t *Task) prepare() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.ensureSegments()

	if t.discard {
		// 仅测速模式，不落盘
		return nil
	}

	path := filepath.Join(t.model.SavePath, t.model.FileName)
	if err := os.MkdirAll(t.model.SavePath, 0o755); err != nil {
		return err
	}

	flags := os.O_RDWR | os.O_CREATE
	if t.forceTruncate {
		flags |= os.O_TRUNC
		t.forceTruncate = false
	}
	file, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if t.model.TotalSize > 0 {
		// 文件大小与记录不一致（例如文件被删除或改动）时，
		// 已完成的分块信息不再可信，必须从头开始，否则会得到损坏的文件。
		if info, serr := file.Stat(); serr == nil && info.Size() != t.model.TotalSize {
			t.resetRestore()
		}
		// 预分配文件空间，避免多线程写稀疏文件
		if err := file.Truncate(t.model.TotalSize); err != nil {
			_ = file.Close()
			return err
		}
	}
	t.file.Store(file)
	// 写回本地生成的文件头。
	//
	// 多段下载时 [0, dataOffset) 是本地拼出来的头部（例如合并后的 mp4 头），
	// 必须在每次准备时原样写回：续传场景下这段区域不参与下载，
	// 若缺失或被改动，最终文件将无法播放。
	if len(t.prefix) > 0 {
		if _, err := file.WriteAt(t.prefix, 0); err != nil {
			_ = file.Close()
			t.file.Store(nil)
			return err
		}
	}
	return nil
}

// resetRestore 清除续传信息
func (t *Task) resetRestore() {
	t.restoreBitmap = ""
	t.restoreChunkSize = 0
	t.restoreChunkCnt = 0
	t.restoreLegacy = nil
	t.chunks = nil
	atomic.StoreInt64(&t.maxDownloaded, 0)
}

// ensureSegments 初始化工作线程
func (t *Task) ensureSegments() {
	if len(t.segs) == 0 {
		t.segs = t.buildSegments()
	}
}

// buildSegments 按线程数创建工作线程（每线程一条独立连接）
func (t *Task) buildSegments() []*segment {
	threads := t.opts.Threads
	if threads < 1 {
		threads = 1
	}
	segs := make([]*segment, 0, threads)
	for i := 0; i < threads; i++ {
		segs = append(segs, &segment{
			index:   i + 1,
			status:  models.ThreadGet,
			message: "等待开始",
		})
	}
	return segs
}

// setupChunks 生成分块方案并恢复已完成分块
func (t *Task) setupChunks() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.chunks != nil {
		// 已初始化过（暂停后继续沿用同一分块方案，保证位图有效）
		return
	}
	size := t.model.TotalSize
	var chunkSize int64
	var count int
	switch {
	case size > 0 && t.restoreChunkSize > 0 && t.restoreChunkCnt > 0:
		// 续传：沿用已持久化的分块方案。
		// 必须复用原方案，否则块数变化会导致位图与实际区间错位，
		// 造成「跳过的块其实没下完」的文件损坏。
		chunkSize, count = t.restoreChunkSize, t.restoreChunkCnt
	case size > 0 && t.model.Resumable:
		want := t.opts.ChunkSize
		chunkSize, count = buildChunkPlan(size, len(t.segs), want)
	default:
		// 不支持断点续传或大小未知：整文件作为一个块处理
		chunkSize, count = size, 1
	}

	if len(t.parts) > 0 {
		t.setupPartChunks(chunkSize, count)
		return
	}

	t.chunkSize = chunkSize
	t.chunkCount = count
	t.chunks = make(chunkFlags, count)

	switch {
	case t.restoreBitmap != "" && t.restoreChunkCnt == count:
		t.chunks = decodeChunkFlags(t.restoreBitmap, count)
	case len(t.restoreLegacy) > 0:
		t.restoreLegacyChunks(size, chunkSize, count)
	}
	atomic.StoreInt64(&t.restoredBytes, t.completedBytesLocked())
}

// setupPartChunks 为多段下载生成分块方案。
//
// 分块只覆盖 [dataOffset, TotalSize) 这一段远端数据区，
// 文件头部分（[0, dataOffset)）由本地写入，按已完成计入进度。
func (t *Task) setupPartChunks(chunkSize int64, restoreCount int) {
	if len(t.parts) > 0 {
		remoteSize := int64(0)
		for _, p := range t.parts {
			remoteSize += p.Size
		}
		if chunkSize <= 0 || chunkSize > remoteSize {
			chunkSize = t.opts.ChunkSize
		}
		if chunkSize <= 0 {
			chunkSize = defaultChunkSize
		}
	}
	t.plan = buildPartChunks(t.parts, chunkSize)
	t.chunkSize = chunkSize
	t.chunkCount = len(t.plan)
	t.chunks = make(chunkFlags, t.chunkCount)

	// 位图只有在块数一致时才可信，否则宁可重下也不能错位写盘。
	if t.restoreBitmap != "" && t.restoreChunkCnt == t.chunkCount {
		t.chunks = decodeChunkFlags(t.restoreBitmap, t.chunkCount)
	}
	atomic.StoreInt64(&t.restoredBytes, t.completedBytesLocked())
}

// restoreLegacyChunks 按旧版本记录的「每线程已下载前缀」恢复分块状态
func (t *Task) restoreLegacyChunks(size, chunkSize int64, count int) {
	if size <= 0 || chunkSize <= 0 {
		return
	}
	for _, th := range t.restoreLegacy {
		if th.Downloaded <= 0 {
			continue
		}
		coveredEnd := th.Start + th.Downloaded - 1
		for i := 0; i < count; i++ {
			c := chunkAt(i, chunkSize, size)
			if c.start >= th.Start && c.end <= coveredEnd {
				t.chunks.setDone(i)
			}
		}
	}
}

// completedBytes 已完成分块的字节总数
func (t *Task) completedBytes() int64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.completedBytesLocked()
}

// completedBytesLocked 已完成分块的字节总数（调用方需自行保证并发安全）
func (t *Task) completedBytesLocked() int64 {
	var sum int64 = t.dataOffset
	for i := 0; i < t.chunkCount; i++ {
		if t.chunks.done(i) {
			sum += t.chunkBoundary(i).size()
		}
	}
	return sum
}

// chunkBoundary 返回第 index 块的边界
func (t *Task) chunkBoundary(index int) chunk {
	if len(t.plan) > 0 {
		if index >= 0 && index < len(t.plan) {
			return t.plan[index]
		}
		// 越界：理论上不会发生，兜底按未知长度处理
		return chunk{index: index, start: t.dataOffset, end: -1, part: -1}
	}
	if t.model.TotalSize > 0 {
		return chunkAt(index, t.chunkSize, t.model.TotalSize)
	}
	// 大小未知：读取到流结束
	return chunk{index: index, start: 0, end: -1}
}

// Start 启动（或继续）下载
func (t *Task) Start() error {
	t.mu.Lock()
	if t.state == stateRunning {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()

	if err := t.prepare(); err != nil {
		t.mu.Lock()
		t.model.Status = models.StatusFailed
		t.model.Error = err.Error()
		t.state = stateFailed
		t.mu.Unlock()
		return err
	}

	// 生成分块方案
	t.setupChunks()

	// 重新计数：已完成块的字节计入 restoredBytes，
	// 本次运行收到的字节从 0 开始，避免「暂停后继续」时进度重复累加。
	atomic.StoreInt64(&t.recvBytes, 0)
	atomic.StoreInt64(&t.restoredBytes, t.completedBytes())

	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.cancel = cancel
	t.state = stateRunning
	t.model.Status = models.StatusRunning
	t.model.Error = ""
	t.mu.Unlock()

	// 填充分块队列：已完成（续传恢复）的分块不再入队
	queue := newChunkQueue()
	pending := 0
	for i := 0; i < t.chunkCount; i++ {
		if t.chunks.done(i) {
			continue
		}
		queue.push(t.chunkBoundary(i))
		pending++
	}
	atomic.StoreInt64(&t.outstanding, int64(pending))
	if pending == 0 {
		// 全部块都已完成（续传场景）：直接关闭队列，
		// 否则工作协程会一直阻塞在队列上等待，任务无法收尾。
		queue.close()
	}

	// 标记所有未完成的线程
	for _, s := range t.segs {
		s.setStatus(models.ThreadGet, "等待开始")
	}

	var wg sync.WaitGroup
	for _, s := range t.segs {
		wg.Add(1)
		go func(seg *segment) {
			defer wg.Done()
			t.worker(ctx, queue, seg)
		}(s)
	}

	go func() {
		wg.Wait()
		// 工作协程结束后立即停止速度采样，避免完成快照中的 0 B/s
		// 被 speedLoop 后续的 EMA 衰减值覆盖。
		cancel()
		t.finish()
	}()
	go t.speedLoop(ctx)
	return nil
}

// Pause 暂停下载（保留进度，可继续）
func (t *Task) Pause() {
	t.mu.Lock()
	if t.state != stateRunning {
		t.mu.Unlock()
		return
	}
	t.state = statePaused
	t.model.Status = models.StatusPaused
	t.model.Speed = 0
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	t.closeFile()
}

// Reset 清空进度与续传信息，使任务可以完整重新下载
func (t *Task) Reset() {
	t.mu.Lock()
	t.state = stateIdle
	t.model.Status = models.StatusWaiting
	t.model.Downloaded = 0
	t.model.Speed = 0
	t.model.Error = ""
	t.model.FinishedAt = time.Time{}
	t.resetRestore()
	t.forceTruncate = true
	t.failMu.Lock()
	t.failures = nil
	t.failMu.Unlock()
	atomic.StoreInt64(&t.recvBytes, 0)
	atomic.StoreInt64(&t.restoredBytes, 0)
	t.mu.Unlock()

	for _, s := range t.segs {
		s.setStatus(models.ThreadGet, "等待开始")
	}
}

// Cancel 取消下载并清理未完成文件
func (t *Task) Cancel() {
	t.mu.Lock()
	if t.state == stateCancel {
		t.mu.Unlock()
		return
	}
	t.state = stateCancel
	t.model.Status = models.StatusPaused
	t.model.Speed = 0
	atomic.StoreInt64(&t.maxDownloaded, 0)
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	t.closeFile()
	_ = os.Remove(t.FilePath())
}

// SetTaskLimit 调整单任务限速
func (t *Task) SetTaskLimit(rate int64) {
	t.limit.SetRate(rate)
}

// closeFile 关闭主文件句柄
func (t *Task) closeFile() {
	f := t.file.Swap(nil)
	if f != nil {
		_ = f.Close()
	}
}

// closeWorkerFile 关闭线程独占的写句柄
func (t *Task) closeWorkerFile(s *segment) {
	s.mu.Lock()
	f := s.file
	s.file = nil
	s.mu.Unlock()
	if f != nil {
		_ = f.Close()
	}
}

// speedLoop 定期更新速度与进度
func (t *Task) speedLoop(ctx context.Context) {
	// 200ms 采样一次（每秒 5 次）：让「传输速度」更跟手，同时避免高频渲染开销
	ticker := time.NewTicker(ProgressRefreshInterval)
	defer ticker.Stop()
	// 代数标记：暂停后继续会启动新的速度循环，
	// 旧循环退出时不得把新循环刚写入的速度清零
	gen := atomic.AddInt64(&t.speedGen, 1)
	// 以当前累计字节数为基准，避免「暂停后继续」时算出巨大的瞬时速度
	last := atomic.LoadInt64(&t.recvBytes)
	var ema float64
	lastTime := time.Now()
	// 退出时清零速度，避免暂停/完成后界面仍显示旧的传输速度
	defer func() {
		if atomic.LoadInt64(&t.speedGen) != gen {
			return
		}
		t.mu.Lock()
		t.model.Speed = 0
		t.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cur := atomic.LoadInt64(&t.recvBytes)
			now := time.Now()
			dt := now.Sub(lastTime).Seconds()
			if dt > 0 {
				inst := float64(cur-last) / dt
				// 指数滑动平均，避免速度显示剧烈跳动。
				// 采样间隔为 200ms，权重取 0.75/0.25 时有效时间常数约 0.7s，
				// 比原先 0.5s 采样 + 0.6/0.4 的约 1.2s 更灵敏，同时仍能滤掉噪声。
				if ema <= 0 {
					ema = inst
				} else {
					ema = ema*0.75 + inst*0.25
				}
				t.mu.Lock()
				// 只对仍在下载的任务更新速度。完成/暂停/失败状态由收尾逻辑
				// 统一置为 0；与采样协程的调度交错不会再把衰减值写回来。
				if t.state == stateRunning {
					t.model.Speed = int64(ema)
				}
				t.mu.Unlock()
			}
			last, lastTime = cur, now
			if t.OnProgress != nil {
				t.OnProgress(t.Snapshot())
			}
		}
	}
}

// finish 所有线程结束后的收尾处理
func (t *Task) finish() {
	t.closeFile()
	for _, s := range t.segs {
		t.closeWorkerFile(s)
	}

	t.mu.Lock()
	state := t.state
	t.mu.Unlock()

	switch state {
	case statePaused:
		return
	case stateCancel:
		return
	}

	allDone := t.chunkCount > 0 && t.chunks.countDone() == t.chunkCount
	failed := t.failureMessage()
	// 先取实际收到的字节数：大小未知时用它补齐 TotalSize，
	// 避免持锁状态下 downloadedBytes 与 Snapshot 并发读取 model 产生竞争。
	downloaded := t.downloadedBytes()

	t.mu.Lock()
	// 完成与失败都是终态，不再产生传输速度。
	t.model.Speed = 0
	if allDone {
		t.state = stateDone
		t.model.Status = models.StatusDone
		t.model.FinishedAt = time.Now()
		t.model.Error = ""
		if t.model.TotalSize <= 0 {
			// 服务端不支持 Range / Content-Length 时，探测阶段拿不到大小，
			// 下载完成后用实际收到的字节数补齐，列表才能显示文件大小与 100% 进度。
			t.model.TotalSize = downloaded
		}
		t.model.Downloaded = t.model.TotalSize
	} else {
		t.state = stateFailed
		t.model.Status = models.StatusFailed
		t.model.Error = failed
	}
	t.mu.Unlock()

	// 下载完成后的本地修正（例如分片 MP4 的轨道号、ffmpeg 合成 MP4）。
	//
	// 放在状态更新之后、通知完成之前：修正失败要让任务转为失败，
	// 否则用户会拿到一个播不出声音的文件，却以为下载一切正常。
	if allDone && t.opts.PostProcess != nil {
		// 先记下各线程原本的状态：后处理期间界面上会显示
		// 「正在用 ffmpeg 封装 WebM…」之类的提示，结束后要还原，
		// 否则任务早已完成，界面却还挂着进行中的提示，看着像卡死。
		t.beginPostProcess()
		finalPath, err := t.opts.PostProcess(t.FilePath(), t.reportPostProcess)
		t.endPostProcess()
		if err != nil {
			t.mu.Lock()
			t.state = stateFailed
			t.model.Status = models.StatusFailed
			t.model.Error = "文件修复失败：" + err.Error()
			t.mu.Unlock()
			allDone = false
		} else if finalPath != "" {
			// 修复后的文件可能换了名字（例如 ffmpeg 合成的 MP4），
			// 也可能只是原地补全（例如给 WebM 视频流合上音频，路径不变但变大了），
			// 任务模型都要跟着更新，否则列表里显示的还是旧文件名与旧大小。
			t.applyFinalPath(finalPath)
		}
	}

	snap := t.Snapshot()

	if allDone && t.OnDone != nil {
		t.OnDone(snap)
	}
	if t.OnProgress != nil {
		t.OnProgress(snap)
	}
}

// failureMessage 汇总失败原因
func (t *Task) failureMessage() string {
	t.failMu.Lock()
	defer t.failMu.Unlock()
	if len(t.failures) == 0 {
		return "下载未完成：存在未成功下载的分块"
	}
	return strings.Join(t.failures, "；")
}

// markChunkFailed 记录分块失败
func (t *Task) markChunkFailed(s *segment, c chunk, err error) {
	msg := fmt.Sprintf("分块 %d（偏移 %d）失败: %v", c.index+1, c.start, err)
	t.failMu.Lock()
	if len(t.failures) < 5 {
		t.failures = append(t.failures, msg)
	}
	t.failMu.Unlock()
	s.setStatus(models.ThreadFailed, msg)
}

// EstimatedRemaining 预估剩余时间（秒）
func (t *Task) EstimatedRemaining() int64 {
	snap := t.Snapshot()
	if snap.TotalSize <= 0 || snap.Speed <= 0 {
		return -1
	}
	remaining := snap.TotalSize - snap.Downloaded
	if remaining <= 0 {
		return 0
	}
	return remaining / snap.Speed
}

// Cleanup 移除任务与文件
func (t *Task) Cleanup(deleteFile bool) {
	t.Cancel()
	if deleteFile {
		_ = os.Remove(t.FilePath())
	}
}

// SetError 记录任务错误
func (t *Task) SetError(msg string) {
	t.mu.Lock()
	t.model.Error = msg
	t.model.Status = models.StatusFailed
	t.mu.Unlock()
}

// RestoreFilePath 已下载文件的路径（用于恢复列表）
func (t *Task) RestoreFilePath() string {
	return strings.TrimSpace(t.FilePath())
}

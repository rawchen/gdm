package downloader

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"GDM/config"
	"GDM/models"
	"GDM/store"
)

// ProgressRefreshInterval 已下载大小 / 传输速度的刷新间隔：200ms，即每秒 5 次，
// 与 IDM 的显示节奏接近。速度采样（task.speedLoop）与进度推送（Manager.Start）
// 共用此常量，保证数据更新与界面推送同步。
//
// 剩余时间是估算值，展示频率单独节流为 1 秒一次（见 frontend/src/format.js），
// 避免秒级数字在高频刷新下频繁跳动。
const ProgressRefreshInterval = 200 * time.Millisecond

// Emitter 事件发送函数
type Emitter func(event string, data interface{})

// Manager 下载任务管理器
type Manager struct {
	mu     sync.RWMutex
	tasks  map[string]*Task
	order  []string
	cfg    *config.Config
	st     *store.Store
	global *Limiter
	emit   Emitter

	dirty  map[string]bool
	stopCh chan struct{}
	once   sync.Once

	// resolvers 多段下载的地址重签发器，按标识索引。
	//
	// B 站等站点的下载地址带时效签名，过期后需要重新签发；
	// 任务只记录标识与参数，重启后据此找回签发逻辑。
	resolvers map[string]func(data string) ([]models.FilePart, error)

	// postProcessors 下载完成后的本地修复器，按标识索引。
	//
	// 有些站点的文件由多段远端数据拼成，本地生成的文件头与远端数据
	// 需要在下载完成后做一次本地修正（例如修正分片 MP4 的轨道号）；
	// YouTube 的 2K/4K 则要把 webm 视频流与音频流合成为 MP4。
	// 标识与 Resolver 共用，参数同样取自任务的 ResolverData。
	//
	// 返回值是修复后的最终文件路径：与传入路径不同的话，
	// 任务的文件名与大小会按新文件更新。
	postProcessors map[string]func(data string, path string, parts []models.FilePart, report func(string)) (string, error)
}

// NewManager 创建任务管理器
func NewManager(cfg *config.Config, st *store.Store) *Manager {
	m := &Manager{
		tasks:          make(map[string]*Task),
		cfg:            cfg,
		st:             st,
		global:         NewLimiter(cfg.Connection.GlobalLimit),
		dirty:          make(map[string]bool),
		stopCh:         make(chan struct{}),
		resolvers:      make(map[string]func(data string) ([]models.FilePart, error)),
		postProcessors: make(map[string]func(data string, path string, parts []models.FilePart, report func(string)) (string, error)),
	}
	return m
}

// SetResolver 注册多段下载的地址重签发器。
//
// name 与任务模型里的 Resolver 对应；data 是任务持久化的 ResolverData，
// 签发器据此还原出下载所需的参数（视频号、分 P、清晰度等）。
func (m *Manager) SetResolver(name string, fn func(data string) ([]models.FilePart, error)) {
	if name == "" || fn == nil {
		return
	}
	m.mu.Lock()
	m.resolvers[name] = fn
	m.mu.Unlock()
}

// resolveFunc 为任务取出对应的地址重签发器
func (m *Manager) resolveFunc(model *models.Task) func() ([]models.FilePart, error) {
	if model == nil || model.Resolver == "" {
		return nil
	}
	m.mu.RLock()
	fn := m.resolvers[model.Resolver]
	m.mu.RUnlock()
	if fn == nil {
		return nil
	}
	data := model.ResolverData
	return func() ([]models.FilePart, error) {
		return fn(data)
	}
}

// SetPostProcessor 注册下载完成后的本地修复器。
//
// name 与任务模型里的 Resolver 对应；data 是任务持久化的 ResolverData，
// path 是最终文件路径，parts 是该任务的分片布局。
// report 用于汇报修复过程的进度（例如「正在合成 MP4…」）。
// 返回值是修复后的最终文件路径（为空表示沿用原路径）。
func (m *Manager) SetPostProcessor(name string, fn func(data string, path string, parts []models.FilePart, report func(string)) (string, error)) {
	if name == "" || fn == nil {
		return
	}
	m.mu.Lock()
	m.postProcessors[name] = fn
	m.mu.Unlock()
}

// postProcessFunc 为任务取出对应的本地修复器
func (m *Manager) postProcessFunc(model *models.Task) func(string, func(string)) (string, error) {
	if model == nil || model.Resolver == "" {
		return nil
	}
	m.mu.RLock()
	fn := m.postProcessors[model.Resolver]
	m.mu.RUnlock()
	if fn == nil {
		return nil
	}
	data := model.ResolverData
	parts := model.Parts
	return func(path string, report func(string)) (string, error) {
		return fn(data, path, parts, report)
	}
}

// SetEmitter 设置事件发送器
func (m *Manager) SetEmitter(fn Emitter) {
	m.mu.Lock()
	m.emit = fn
	m.mu.Unlock()
}

// Start 启动事件循环（节流推送进度）
func (m *Manager) Start() {
	go func() {
		// 每 200ms 推送一次，让「已下载 / 传输速度」更新更跟手（每秒 5 次）。
		// 与 task.go 中 speedLoop 的速度快照配合：
		// 速度快照决定「数据多久变一次」，本 ticker 决定「最多推几次」，
		// 二者共用 ProgressRefreshInterval；剩余时间在前端按 1 秒节流展示。
		ticker := time.NewTicker(ProgressRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.flush()
			}
		}
	}()
}

// Stop 停止事件循环并保存状态
func (m *Manager) Stop() {
	m.once.Do(func() {
		close(m.stopCh)
	})
	m.Save()
}

// flush 将脏任务推送给前端
func (m *Manager) flush() {
	m.mu.Lock()
	if len(m.dirty) == 0 {
		m.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(m.dirty))
	for id := range m.dirty {
		ids = append(ids, id)
	}
	m.dirty = make(map[string]bool)
	emit := m.emit
	m.mu.Unlock()

	if emit == nil {
		return
	}
	updates := make([]*models.Task, 0, len(ids))
	for _, id := range ids {
		if t, ok := m.task(id); ok {
			updates = append(updates, t.Snapshot())
		}
	}
	if len(updates) > 0 {
		emit("task:update", updates)
	}
}

func (m *Manager) markDirty(id string) {
	m.mu.Lock()
	m.dirty[id] = true
	m.mu.Unlock()
}

func (m *Manager) emitEvent(event string, data interface{}) {
	m.mu.RLock()
	emit := m.emit
	m.mu.RUnlock()
	if emit != nil {
		emit(event, data)
	}
}

func (m *Manager) task(id string) (*Task, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tasks[id]
	return t, ok
}

// List 返回所有任务（按添加顺序）
func (m *Manager) List() []*models.Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]*models.Task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			list = append(list, t.Snapshot())
		}
	}
	return list
}

// Get 返回指定任务
func (m *Manager) Get(id string) (*models.Task, bool) {
	if t, ok := m.task(id); ok {
		return t.Snapshot(), true
	}
	return nil, false
}

// Add 新增任务（加入队列，不自动开始）
func (m *Manager) Add(info *models.FileInfo, opts Options, category, savePath string) (*models.Task, error) {
	if savePath == "" {
		savePath = m.cfg.Download.SavePath
	}
	if category == "" {
		category = "常规"
	}
	if m.cfg.Download.AutoCategory && category != "" && category != "常规" {
		savePath = filepath.Join(savePath, category)
	}

	fileName := info.FileName
	if fileName == "" {
		fileName = "download"
	}
	// 文件信息页已展示过重名后的路径；这里再兜底一次，
	// 避免弹窗打开后目录里新建了同名文件而直接覆盖。
	fileName = UniqueFileName(savePath, fileName)

	model := &models.Task{
		ID:             newID(),
		URL:            info.URL,
		SourceURL:      info.URL,
		FileName:       fileName,
		SavePath:       savePath,
		Category:       category,
		TotalSize:      info.TotalSize,
		Status:         models.StatusWaiting,
		Resumable:      info.Resumable,
		CreatedAt:      time.Now(),
		ContentType:    info.ContentType,
		ETag:           info.ETag,
		TaskLimit:      opts.TaskLimit,
		CompleteAction: opts.CompleteAction,
		PlaySound:      opts.PlaySound,
		RemoveOnDone:   opts.RemoveOnDone,
		Parts:          info.Parts,
		DataOffset:     info.DataOffset,
		PrefixData:     info.PrefixData,
		Resolver:       info.Resolver,
		ResolverData:   info.ResolverData,
	}
	// 存在二次跳转时改用真实地址下载。
	//
	// 网盘分享链接会 302 到带签名的 OSS 地址，而 OSS 的「回调跳转」模式
	// 不保证把 Range 头透传给回调方，部分分块请求会拿到 200（而不是 206），
	// 导致「下到一半就失败」。直连真实地址可稳定拿到 206。
	// 原始地址保存在 SourceURL：界面展示用它，签名过期后也靠它重新取新地址。
	if info.FinalURL != "" && info.FinalURL != info.URL {
		model.URL = info.FinalURL
	}
	// 探测阶段已经确认过可用的 User-Agent，直接沿用，
	// 避免下载过程中再发生「全局降级」导致整任务被 CDN 限速。
	if info.UserAgent != "" && opts.RequestOptions.UserAgent != info.UserAgent {
		opts.RequestOptions.UserAgent = info.UserAgent
	}
	model.UserAgent = opts.RequestOptions.UserAgent

	// 多段下载：挂上地址重签发器，远端签名过期时可自动续上
	if len(model.Parts) > 0 {
		opts.ResolveParts = m.resolveFunc(model)
	}
	// 下载完成后可能需要对本地文件做一次修正（例如分片 MP4 的轨道号）
	opts.PostProcess = m.postProcessFunc(model)

	t, err := NewTask(model, m.cfg, opts, m.global)
	if err != nil {
		return nil, err
	}
	t.OnProgress = func(s *models.Task) {
		m.markDirty(s.ID)
	}
	t.OnDone = func(s *models.Task) {
		m.markDirty(s.ID)
		m.emitEvent("task:done", s)
		_ = m.Save()
	}

	m.mu.Lock()
	m.tasks[model.ID] = t
	m.order = append(m.order, model.ID)
	m.dirty[model.ID] = true
	m.mu.Unlock()

	_ = m.Save()
	return t.Snapshot(), nil
}

// StartTask 启动 / 继续任务
func (m *Manager) StartTask(id string) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	if err := t.Start(); err != nil {
		return err
	}
	m.markDirty(id)
	_ = m.Save()
	return nil
}

// RestartTask 重新下载任务：清空进度、覆盖已有文件后立即开始。
// 仅用于已完成（或其它已停止）的任务，正在下载的任务请先暂停。
func (m *Manager) RestartTask(id string) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	snap := t.Snapshot()
	if snap.Status == models.StatusRunning || snap.Status == models.StatusConnecting {
		return fmt.Errorf("任务正在下载，请先暂停再重新下载")
	}

	// 删除旧文件；Windows 上偶尔会延迟释放句柄，忽略删除失败，
	// prepare 会通过 O_TRUNC 保证从头覆盖写入。
	_ = os.Remove(t.FilePath())
	t.Reset()
	if err := m.StartTask(id); err != nil {
		return err
	}
	m.markDirty(id)
	m.emitEvent("task:update", []*models.Task{t.Snapshot()})
	return nil
}

// PauseTask 暂停任务
func (m *Manager) PauseTask(id string) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	t.Pause()
	m.markDirty(id)
	m.emitEvent("task:update", []*models.Task{t.Snapshot()})
	_ = m.Save()
	return nil
}

// CancelTask 取消任务（删除未完成的文件）
func (m *Manager) CancelTask(id string) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	t.Cancel()
	m.markDirty(id)
	m.emitEvent("task:update", []*models.Task{t.Snapshot()})
	_ = m.Save()
	return nil
}

// RemoveTask 删除任务
func (m *Manager) RemoveTask(id string, deleteFile bool) error {
	m.mu.RLock()
	t, ok := m.tasks[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	t.Cleanup(deleteFile)

	m.mu.Lock()
	delete(m.tasks, id)
	for i, oid := range m.order {
		if oid == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	delete(m.dirty, id)
	m.mu.Unlock()

	m.emitEvent("task:removed", id)
	_ = m.Save()
	return nil
}

// StartAll 开始全部任务
func (m *Manager) StartAll() {
	for _, t := range m.List() {
		switch t.Status {
		case models.StatusWaiting, models.StatusPaused, models.StatusFailed:
			_ = m.StartTask(t.ID)
		}
	}
}

// PauseAll 暂停全部任务
func (m *Manager) PauseAll() {
	for _, t := range m.List() {
		if t.Status == models.StatusRunning || t.Status == models.StatusConnecting {
			_ = m.PauseTask(t.ID)
		}
	}
}

// RestartAll 重新开始全部任务
func (m *Manager) RestartAll() {
	for _, t := range m.List() {
		if t.Status == models.StatusRunning {
			_ = m.PauseTask(t.ID)
		}
	}
	for _, t := range m.List() {
		if t.Status != models.StatusDone {
			_ = m.StartTask(t.ID)
		}
	}
}

// ClearAll 清空任务列表
func (m *Manager) ClearAll(deleteFiles bool) {
	for _, t := range m.List() {
		_ = m.RemoveTask(t.ID, deleteFiles)
	}
}

// SetGlobalLimit 设置全局限速（字节/秒）
func (m *Manager) SetGlobalLimit(rate int64) {
	m.global.SetRate(rate)
	m.mu.Lock()
	m.cfg.Connection.GlobalLimit = rate
	m.mu.Unlock()
}

// SetTaskLimit 设置单任务限速（字节/秒）
func (m *Manager) SetTaskLimit(id string, rate int64) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	t.SetTaskLimit(rate)
	m.markDirty(id)
	return nil
}

// SetConfig 应用新的配置
func (m *Manager) SetConfig(cfg *config.Config) {
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
	m.global.SetRate(cfg.Connection.GlobalLimit)
}

// Save 持久化任务状态
func (m *Manager) Save() error {
	if m.st == nil {
		return nil
	}
	tasks := m.List()
	return m.st.Save(tasks)
}

// Load 恢复持久化的任务
func (m *Manager) Load() {
	if m.st == nil {
		return
	}
	saved, err := m.st.Load()
	if err != nil || len(saved) == 0 {
		return
	}
	for _, model := range saved {
		if model == nil || model.URL == "" {
			continue
		}
		if model.Status == models.StatusRunning || model.Status == models.StatusConnecting {
			model.Status = models.StatusPaused
		}
		opts := Options{
			RequestOptions: RequestOptions{UserAgent: m.cfg.Download.UserAgent},
			Threads:        m.cfg.Connection.DefaultThreads,
			ChunkSize:      m.cfg.Download.ChunkSize,
			TaskLimit:      model.TaskLimit,
			CompleteAction: model.CompleteAction,
			PlaySound:      model.PlaySound,
			RemoveOnDone:   model.RemoveOnDone,
		}
		// 续传沿用该任务此前确认可用的 User-Agent
		if model.UserAgent != "" {
			opts.RequestOptions.UserAgent = model.UserAgent
		}
		// 多段下载：重新挂上地址重签发器，签名过期后可自动续上
		if len(model.Parts) > 0 {
			opts.ResolveParts = m.resolveFunc(model)
		}
		// 下载完成后可能需要对本地文件做一次修正
		opts.PostProcess = m.postProcessFunc(model)
		t, err := NewTask(model, m.cfg, opts, m.global)
		if err != nil {
			continue
		}
		t.Restore(model)
		t.OnProgress = func(s *models.Task) {
			m.markDirty(s.ID)
		}
		t.OnDone = func(s *models.Task) {
			m.markDirty(s.ID)
			m.emitEvent("task:done", s)
		}
		m.mu.Lock()
		m.tasks[model.ID] = t
		m.order = append(m.order, model.ID)
		m.mu.Unlock()
	}
	m.emitEvent("task:reload", m.List())
}

// TaskFilePath 返回任务保存的文件路径
func (m *Manager) TaskFilePath(id string) string {
	if t, ok := m.task(id); ok {
		return t.FilePath()
	}
	return ""
}

// TaskOptions 返回任务当前的下载选项
func (m *Manager) TaskOptions(id string) (Options, bool) {
	t, ok := m.task(id)
	if !ok {
		return Options{}, false
	}
	return t.opts, true
}

// SetTaskOptions 更新任务选项（完成动作等）
func (m *Manager) SetTaskOptions(id string, opts Options) error {
	t, ok := m.task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	t.mu.Lock()
	t.opts.CompleteAction = opts.CompleteAction
	t.opts.PlaySound = opts.PlaySound
	t.opts.RemoveOnDone = opts.RemoveOnDone
	t.opts.TaskLimit = opts.TaskLimit
	t.model.CompleteAction = opts.CompleteAction
	t.model.PlaySound = opts.PlaySound
	t.model.RemoveOnDone = opts.RemoveOnDone
	t.model.TaskLimit = opts.TaskLimit
	t.mu.Unlock()
	t.SetTaskLimit(opts.TaskLimit)
	m.markDirty(id)
	return nil
}

// FileExists 判断任务文件是否已存在
func FileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// UniqueFileName 返回在 savePath 下不与已有文件重名的文件名。
// alipan.jar 已存在时依次尝试 alipan_2.jar、alipan_3.jar……直到找一个不存在的文件名。
func UniqueFileName(savePath, fileName string) string {
	fileName = strings.TrimSpace(fileName)
	if fileName == "" {
		fileName = "download"
	}
	if !FileExists(filepath.Join(savePath, fileName)) {
		return fileName
	}

	base, ext := fileName, ""
	if idx := strings.LastIndex(fileName, "."); idx > 0 {
		base, ext = fileName[:idx], fileName[idx:]
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s_%d%s", base, i, ext)
		if !FileExists(filepath.Join(savePath, candidate)) {
			return candidate
		}
	}
}

// UniqueFilePath 返回下载目录下不与已有文件重名的完整路径
func UniqueFilePath(savePath, fileName string) string {
	return filepath.Join(savePath, UniqueFileName(savePath, fileName))
}

func newID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

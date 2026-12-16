package bilibili

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"rsc.io/qr"

	"GDM/config"
)

// State 本地保存的登录态。
//
// 单独存放在配置目录下的 bilibili.json，而不是写进主配置：
// 主配置可能同步到云端，Cookie 属于敏感信息，不适合跟着一起同步。
type State struct {
	// Cookie 登录态
	Cookie string `json:"cookie"`
}

// StatePath 登录态文件路径
func StatePath() string {
	return filepath.Join(config.Dir(), "bilibili.json")
}

// LoadState 读取本地登录态
func LoadState() *State {
	st := &State{}
	data, err := os.ReadFile(StatePath())
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, st); err != nil {
		return &State{}
	}
	// 早期版本把扫码返回的跳转链接整条当 Cookie 存了下来，
	// 这种内容一定通不过鉴权，直接丢弃，按未登录处理。
	if strings.Contains(st.Cookie, "://") {
		return &State{}
	}
	return st
}

// Save 保存登录态
func (s *State) Save() error {
	path := StatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Clear 清除本地登录态
func (s *State) Clear() error {
	s.Cookie = ""
	if err := os.Remove(StatePath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// QRPNG 把二维码内容渲染成 PNG 图片字节。
//
// 用较高的纠错级别，保证在深色/浅色背景下都能被顺利扫出。
func QRPNG(content string) ([]byte, error) {
	code, err := qr.Encode(content, qr.Q)
	if err != nil {
		return nil, err
	}
	return code.PNG(), nil
}

package youtube

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CookieStatus 描述 Cookie 文件的可用性
type CookieStatus struct {
	// Path 实际检查的路径
	Path string `json:"path"`
	// Exists 文件是否存在
	Exists bool `json:"exists"`
	// Valid 是否是 Netscape 格式的 cookies.txt，且含有效条目
	Valid bool `json:"valid"`
	// Count 文件里的 Cookie 条数
	Count int `json:"count"`
	// Message 状态说明
	Message string `json:"message"`
}

// cookieScanLimit 扫描 Cookie 文件时最多读取的行数。
//
// Cookie 文件通常只有几十 KB，但也有导出了整个浏览器历史的大文件，
// 这里限制行数避免把内存吃满。
const cookieScanLimit = 50000

// InspectCookies 检查一个 Cookie 文件能不能用。
//
// 只按格式判断，不联网校验：Cookie 是否有效最终要由 YouTube 说话，
// 这里仅保证「文件存在、读得到、格式对」，好让用户在设置里一眼看出问题。
func InspectCookies(path string) *CookieStatus {
	st := &CookieStatus{Path: strings.TrimSpace(path)}
	if st.Path == "" {
		st.Message = "未配置 Cookie 文件"
		return st
	}
	if abs, err := filepath.Abs(st.Path); err == nil {
		st.Path = abs
	}

	f, err := os.Open(st.Path)
	if err != nil {
		if os.IsNotExist(err) {
			st.Message = "文件不存在"
		} else {
			st.Message = "无法读取文件：" + err.Error()
		}
		return st
	}
	defer f.Close()

	st.Exists = true
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lines := 0
	for sc.Scan() {
		lines++
		if lines > cookieScanLimit {
			break
		}
		if isCookieLine(sc.Text()) {
			st.Count++
		}
	}
	if err := sc.Err(); err != nil {
		st.Message = "读取出错：" + err.Error()
		return st
	}
	if st.Count > 0 {
		st.Valid = true
		st.Message = fmt.Sprintf("已找到 %d 条 Cookie", st.Count)
	} else {
		st.Message = "没有找到有效的 Cookie 条目，文件格式可能不对"
	}
	return st
}

// isCookieLine 判断一行是不是 Netscape 格式的 Cookie 条目。
//
// 标准格式是 7 个用 Tab 分隔的字段：
//
//	域名  是否包含子域  路径  是否安全  过期时间  名称  值
//
// 有些导出工具会用空格代替 Tab，这里放宽一档；
// #HttpOnly_ 前缀是 Netscape 格式里标记 HttpOnly Cookie 的约定，
// yt-dlp 也会去掉这个前缀再读，所以要当成正常条目。
func isCookieLine(line string) bool {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return false
	}
	if strings.HasPrefix(line, "#HttpOnly_") {
		line = strings.TrimPrefix(line, "#HttpOnly_")
	} else if strings.HasPrefix(line, "#") {
		// 普通注释行
		return false
	}
	if strings.Contains(line, "\t") {
		return len(strings.Split(line, "\t")) >= 7
	}
	// 退化情况：导出工具用了空格分隔
	return len(strings.Fields(line)) >= 7
}

// CookieArgs 返回实际传给 yt-dlp 的参数。
//
// extra 是用户在设置里填的原始参数，cookieFile 是用户指定的
// Netscape 格式 Cookie 文件；cookieFile 为空表示不追加任何东西。
//
// 两条实测得来的规则：
//
//  1. 只要用户配了 Cookie 文件，就以文件为准，去掉 --cookies-from-browser。
//     yt-dlp 里浏览器 Cookie 的优先级高于 --cookies，两个都给会去读浏览器；
//     而新版 Chrome 的 Cookie 库有应用绑定加密，yt-dlp 读不出来，
//     会直接报 "Could not copy Chrome cookie database" 硬失败，
//     用户填的 Cookie 文件根本轮不到生效。
//
//  2. 文件不存在时不加 --cookies。
//     新版 yt-dlp 对缺失的 Cookie 文件是容忍的（只当没有 Cookie），
//     但显式跳过更稳妥：Cookie 只是锦上添花，
//     不该因为一个坏路径让所有 YouTube 下载都失败。
//     设置页会用红色提示「文件不存在」，用户能看到 Cookie 没有生效。
//
// 返回的新切片不与入参共享底层数组，调用方可以放心接着往后面追加参数。
func CookieArgs(extra []string, cookieFile string) []string {
	cookieFile = strings.TrimSpace(cookieFile)
	if cookieFile == "" {
		return copyArgs(extra)
	}
	out := stripBrowserCookies(extra)
	if _, err := os.Stat(cookieFile); err != nil {
		return out
	}
	return ApplyCookieArgs(out, cookieFile)
}

// ApplyCookieArgs 给 yt-dlp 的参数补上 --cookies。
//
// 不判断文件是否存在，纯粹负责拼参数。
func ApplyCookieArgs(extra []string, cookieFile string) []string {
	cookieFile = strings.TrimSpace(cookieFile)
	if cookieFile == "" {
		return copyArgs(extra)
	}
	// 相对路径按进程工作目录解析没有意义，统一转成绝对路径
	if abs, err := filepath.Abs(cookieFile); err == nil {
		cookieFile = abs
	}
	out := stripBrowserCookies(extra)
	out = append(out, "--cookies", cookieFile)
	return out
}

// copyArgs 复制一份参数切片
func copyArgs(extra []string) []string {
	out := make([]string, 0, len(extra))
	return append(out, extra...)
}

// stripBrowserCookies 去掉 --cookies-from-browser 参数及其取值
func stripBrowserCookies(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--cookies-from-browser" {
			// 跳过紧随其后的浏览器名（--cookies-from-browser chrome）
			i++
			continue
		}
		if strings.HasPrefix(a, "--cookies-from-browser=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

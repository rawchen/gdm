package bilibili

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// 播放地址接口的 fnval 参数
const (
	// fnvalDASH 开启 DASH 分流（含杜比视界、Hi-Res 等）
	fnvalDASH = 4048
	// fnvalSingle 不分流，返回音视频合一的单个文件
	fnvalSingle = 1
)

// NavInfo 登录状态与账号信息
type NavInfo struct {
	IsLogin   bool   `json:"isLogin"`
	Mid       int64  `json:"mid"`
	Uname     string `json:"uname"`
	Face      string `json:"face"`
	VipStatus int    `json:"vipStatus"` // 0 普通用户，1 大会员
	VipType   int    `json:"vipType"`   // 1 大会员，2 硬核会员
	VipLabel  string `json:"vipLabel"`  // 会员类型文案
	WbiImg    struct {
		ImgURL string `json:"img_url"`
		SubURL string `json:"sub_url"`
	} `json:"wbi_img"`
}

// IsVip 是否为大会员（可下载 4K 等高画质）
func (n *NavInfo) IsVip() bool {
	return n != nil && n.IsLogin && n.VipStatus == 1
}

// Page 视频分 P 信息
type Page struct {
	CID      int64  `json:"cid"`
	Page     int    `json:"page"`
	Part     string `json:"part"`
	Duration int    `json:"duration"`
	Video    struct {
		Videos int `json:"videos"`
	} `json:"video"`
}

// Owner UP 主信息
type Owner struct {
	MID   int64  `json:"mid"`
	Name  string `json:"name"`
	Face  string `json:"face"`
	Title string `json:"title"`
}

// Stat 视频统计数据
type Stat struct {
	View     int64 `json:"view"`
	Danmaku  int64 `json:"danmaku"`
	Reply    int64 `json:"reply"`
	Favorite int64 `json:"favorite"`
	Coin     int64 `json:"coin"`
	Like     int64 `json:"like"`
}

// VideoInfo 视频详情
type VideoInfo struct {
	BVID      string `json:"bvid"`
	AID       int64  `json:"aid"`
	CID       int64  `json:"cid"`
	Title     string `json:"title"`
	Desc      string `json:"desc"`
	Pic       string `json:"pic"`
	Duration  int    `json:"duration"`
	Pubdate   int64  `json:"pubdate"`
	Owner     Owner  `json:"owner"`
	Stat      Stat   `json:"stat"`
	Pages     []Page `json:"pages"`
	Dimension struct {
		Width  int `json:"width"`
		Height int `json:"height"`
		Rotate int `json:"rotate"`
	} `json:"dimension"`
}

// DurationText 视频时长文案
func (v *VideoInfo) DurationText() string {
	total := v.Duration
	if v.Owner.Title != "" {
		// 合集标题不参与时长
		_ = total
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// DashVideo 视频轨
type DashVideo struct {
	ID          int      `json:"id"`
	BaseURL     string   `json:"baseUrl"`
	BaseURL2    []string `json:"backupUrl"`
	Codecs      string   `json:"codecs"`
	CodecID     int      `json:"codecid"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	Bandwidth   int64    `json:"bandwidth"`
	MimeType    string   `json:"mimeType"`
	SegmentBase struct {
		Initialization string `json:"Initialization"`
	} `json:"SegmentBase"`
}

// DashAudio 音频轨
type DashAudio struct {
	ID          int      `json:"id"`
	BaseURL     string   `json:"baseUrl"`
	BaseURL2    []string `json:"backupUrl"`
	Codecs      string   `json:"codecs"`
	CodecID     int      `json:"codecid"`
	Bandwidth   int64    `json:"bandwidth"`
	MimeType    string   `json:"mimeType"`
	SegmentBase struct {
		Initialization string `json:"Initialization"`
	} `json:"SegmentBase"`
}

// Dash DASH 分流信息
type Dash struct {
	Duration       float64     `json:"duration"`
	Video          []DashVideo `json:"video"`
	Audio          []DashAudio `json:"audio"`
	MinSegmentSize int64       `json:"minSegmentSize"`
}

// PlayURL 播放地址响应
type PlayURL struct {
	Quality           int      `json:"quality"`
	Format            string   `json:"format"`
	AcceptQuality     []int    `json:"accept_quality"`
	AcceptFormat      string   `json:"accept_format"`
	AcceptDescription []string `json:"accept_description"`
	VideoQuality      int      `json:"videoQuality"`
	Timelength        int      `json:"timelength"`
	Dash              *Dash    `json:"dash"`
	Durl              []struct {
		Order     int      `json:"order"`
		Length    int64    `json:"length"`
		Size      int64    `json:"size"`
		URL       string   `json:"url"`
		BackupURL []string `json:"backup_url"`
	} `json:"durl"`
	SupportFormate []struct {
		Quality int    `json:"quality"`
		Format  string `json:"format"`
		NewDesc string `json:"new_description"`
	} `json:"support_formats"`
}

// Nav 查询登录状态
func (c *Client) Nav(ctx context.Context) (*NavInfo, error) {
	nav := &NavInfo{}
	if err := c.request(ctx, apiNav, nil, nav); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.navCache = nav
	c.mu.Unlock()
	return nav, nil
}

// View 查询视频详情
func (c *Client) View(ctx context.Context, bvid string) (*VideoInfo, error) {
	q := url.Values{}
	q.Set("bvid", bvid)
	info := &VideoInfo{}
	if err := c.request(ctx, apiView, q, info); err != nil {
		return nil, err
	}
	if len(info.Pages) == 0 {
		// 兜底：部分视频 view 不返回 pages，用 pagelist 补齐
		pages, err := c.Pagelist(ctx, bvid)
		if err == nil {
			info.Pages = pages
		}
	}
	return info, nil
}

// Pagelist 查询视频分 P 列表
func (c *Client) Pagelist(ctx context.Context, bvid string) ([]Page, error) {
	q := url.Values{}
	q.Set("bvid", bvid)
	var pages []Page
	if err := c.request(ctx, apiPagelist, q, &pages); err != nil {
		return nil, err
	}
	return pages, nil
}

// PlayURL 查询播放地址。
//
// 依次尝试三级来源，任何一级拿到可用地址即返回：
//  1. 带 WBI 签名的 DASH 接口（风控最严，但权限最全）
//  2. 普通 DASH 接口
//  3. 不分流的单文件接口（返回 durl，音视频已合一）
//
// 第 3 级是重要兜底：部分视频的 DASH 流所在 CDN 节点连不通，
// 此时拿单文件地址往往仍能下载。
func (c *Client) PlayURL(ctx context.Context, bvid string, cid int64, qn int) (*PlayURL, error) {
	var lastErr error
	attempts := []struct {
		api    string
		fnval  int
		useWBI bool
	}{
		{apiPlayURLWBI, fnvalDASH, true},
		{apiPlayURL, fnvalDASH, false},
		{apiPlayURL, fnvalSingle, false},
	}
	for _, a := range attempts {
		play, err := c.playURL(ctx, bvid, cid, qn, a.fnval, a.useWBI)
		if err != nil {
			lastErr = err
			continue
		}
		if play == nil {
			continue
		}
		if play.Dash != nil && len(play.Dash.Video) > 0 {
			return play, nil
		}
		if len(play.Durl) > 0 {
			return play, nil
		}
		lastErr = fmt.Errorf("接口未返回可用地址")
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的下载地址")
	}
	return nil, lastErr
}

// playURL 请求一次播放地址接口
func (c *Client) playURL(ctx context.Context, bvid string, cid int64, qn, fnval int, useWBI bool) (*PlayURL, error) {
	q := url.Values{}
	q.Set("bvid", bvid)
	q.Set("cid", strconv.FormatInt(cid, 10))
	q.Set("qn", strconv.Itoa(qn))
	// fnval=4048：开启 DASH（含杜比/Hi-Res 等），fourk=1 允许 4K
	q.Set("fnval", strconv.Itoa(fnval))
	q.Set("fourk", "1")
	q.Set("fnver", "0")
	q.Set("platform", "pc")

	api := apiPlayURL
	if useWBI {
		api = apiPlayURLWBI
		// WBI 接口必须带签名，否则直接返回 -403
		if err := c.signWBI(ctx, q); err != nil {
			return nil, err
		}
	}

	play := &PlayURL{}
	if err := c.request(ctx, api, q, play); err != nil {
		return nil, err
	}
	return play, nil
}

// QualityName 清晰度编号对应的名称
func QualityName(q int) string {
	switch q {
	case 6:
		return "240P 极速"
	case 16:
		return "360P 流畅"
	case 32:
		return "480P 清晰"
	case 64:
		return "720P 高清"
	case 74:
		return "720P 60帧"
	case 80:
		return "1080P 高清"
	case 112:
		return "1080P 高码率"
	case 116:
		return "1080P 60帧"
	case 120:
		return "4K 超清"
	case 125:
		return "HDR 真彩"
	case 126:
		return "杜比视界"
	case 127:
		return "8K 超高清"
	case 129:
		return "杜比全景声"
	}
	return "画质 " + strconv.Itoa(q)
}

// QualityShort 清晰度的简短标签
func QualityShort(q int) string {
	switch q {
	case 6:
		return "240P"
	case 16:
		return "360P"
	case 32:
		return "480P"
	case 64:
		return "720P"
	case 74:
		return "720P60"
	case 80:
		return "1080P"
	case 112:
		return "1080P+"
	case 116:
		return "1080P60"
	case 120:
		return "4K"
	case 125:
		return "HDR"
	case 126:
		return "杜比"
	case 127:
		return "8K"
	case 129:
		return "全景声"
	}
	return "Q" + strconv.Itoa(q)
}

// QualityList 把接口返回的清晰度编号整理成「从高到低」的列表
//
// 接口返回的 accept_quality 本身就是从高到低（如 112,80,64,32,16），
// 这里保持该顺序并去重，前端默认选中第一项即为最高可用清晰度。
func QualityList(accept []int) []int {
	if len(accept) == 0 {
		return []int{80, 64, 32, 16}
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(accept))
	for _, q := range accept {
		if q <= 0 || seen[q] {
			continue
		}
		seen[q] = true
		out = append(out, q)
	}
	// 兜底排序：接口偶尔不按从高到低返回，统一排一次
	sort.SliceStable(out, func(i, j int) bool {
		return out[i] > out[j]
	})
	return out
}

// pickDashVideo 从视频轨中挑选最合适的一条。
//
// 目标清晰度 qn 可能因为登录态（大会员）而不可用，
// 此时按「不超过目标清晰度里码率最高」挑选。
func pickDashVideo(videos []DashVideo, qn int) *DashVideo {
	candidates := dashVideoCandidates(videos, qn)
	if len(candidates) == 0 {
		return nil
	}
	return &candidates[0]
}

// pickDashAudio 挑选音频轨（取码率最高的一条）
func pickDashAudio(audios []DashAudio) *DashAudio {
	candidates := dashAudioCandidates(audios)
	if len(candidates) == 0 {
		return nil
	}
	return &candidates[0]
}

// dashVideoCandidates 列出视频轨候选。
//
// 重要：B 站的 playurl 接口一次会返回多档清晰度的流，
// 即使 qn 指定了 360P，响应的 dash.video 里也常带着 480P/720P 等更高档，
// 因此这里必须先按 qn 过滤，否则最终下载到的会是最高画质而不是用户要的那一档。
//
// 档位选择规则：
//  1. 响应里有目标档位：只保留该档位（不同 CDN 节点、不同编码）
//  2. 没有目标档位：取「不超过目标档位的最高一档」（降级）
//  3. 可用档位全都高于目标档位：取最低的一档，尽量贴近用户预期
//
// 同一档位内的排序：
//  1. 编码兼容性优先（AVC > HEVC > AV1）
//  2. 最后按码率从高到低
func dashVideoCandidates(videos []DashVideo, qn int) []DashVideo {
	usable := make([]DashVideo, 0, len(videos))
	for _, v := range videos {
		if len(streamURLs(v.BaseURL, v.BaseURL2)) == 0 {
			continue
		}
		usable = append(usable, v)
	}
	if len(usable) == 0 {
		return nil
	}
	target := pickTargetQuality(usable, qn)
	filtered := make([]DashVideo, 0, len(usable))
	for _, v := range usable {
		if v.ID == target {
			filtered = append(filtered, v)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		pa, pb := codecPriority(a.CodecID), codecPriority(b.CodecID)
		if pa != pb {
			return pa < pb
		}
		return a.Bandwidth > b.Bandwidth
	})
	return filtered
}

// pickTargetQuality 在可用档位里挑出要下载的那一档
func pickTargetQuality(videos []DashVideo, qn int) int {
	// 命中目标档位，直接用它
	if hasQuality(videos, qn) {
		return qn
	}
	// 取不超过目标档位的最高一档
	best := 0
	for _, v := range videos {
		if v.ID <= qn && (best == 0 || v.ID > best) {
			best = v.ID
		}
	}
	if best != 0 {
		return best
	}
	// 可用档位全都高于目标档位，取最低的一档
	for _, v := range videos {
		if best == 0 || v.ID < best {
			best = v.ID
		}
	}
	return best
}

// dashAudioCandidates 列出音频轨候选，码率从高到低
func dashAudioCandidates(audios []DashAudio) []DashAudio {
	usable := make([]DashAudio, 0, len(audios))
	for _, a := range audios {
		if len(streamURLs(a.BaseURL, a.BaseURL2)) == 0 {
			continue
		}
		usable = append(usable, a)
	}
	sort.SliceStable(usable, func(i, j int) bool {
		return usable[i].Bandwidth > usable[j].Bandwidth
	})
	return usable
}

// hasQuality 判断候选里是否存在指定清晰度
func hasQuality(videos []DashVideo, qn int) bool {
	for _, v := range videos {
		if v.ID == qn {
			return true
		}
	}
	return false
}

// codecPriority 编码兼容性优先级，数值越小越优先
func codecPriority(codecID int) int {
	switch codecID {
	case 7:
		return 0 // AVC，播放器兼容性最好
	case 12, 13:
		return 1 // HEVC / AV1
	default:
		return 2
	}
}

// streamURLs 取候选地址列表：主地址在前，备份地址在后。
//
// B 站同一条流会给出多个 CDN 节点，个别节点不通，
// 需要按顺序逐个尝试。
func streamURLs(primary string, backups []string) []string {
	out := make([]string, 0, len(backups)+1)
	if s := strings.TrimSpace(primary); s != "" {
		out = append(out, s)
	}
	for _, b := range backups {
		if s := strings.TrimSpace(b); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// streamURL 取第一个可用地址
func streamURL(primary string, backups []string) string {
	list := streamURLs(primary, backups)
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

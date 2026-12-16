package bilibili

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"GDM/models"
)

var (
	reBV = regexp.MustCompile(`(?i)(BV[0-9A-Za-z]{10})`)
	reAV = regexp.MustCompile(`(?i)(?:^|[^0-9A-Za-z])av(\d+)(?:[^0-9A-Za-z]|$)`)
	reEP = regexp.MustCompile(`(?i)(?:/ep|ep_id=)(\d+)`)
	reSS = regexp.MustCompile(`(?i)(?:/ss|ss_id=)(\d+)`)
)

// Target 链接解析结果
type Target struct {
	// Kind 目标类型：video（普通视频）或 bangumi（剧集）
	Kind string `json:"kind"`
	// BVID 视频号
	BVID string `json:"bvid"`
	// AID 视频 av 号
	AID int64 `json:"aid"`
	// EPID 剧集号
	EPID int64 `json:"epId"`
	// SSID 剧集季号
	SSID int64 `json:"ssId"`
	// Page 分 P（从 1 开始）
	Page int `json:"page"`
}

// ParseTarget 从输入中识别出 B 站视频或剧集。
//
// 支持：完整链接、b23.tv 短链、裸 BV 号、裸 av 号。
func ParseTarget(ctx context.Context, c *Client, raw string) (*Target, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("请输入 B 站链接或 BV / av 号")
	}

	// 裸 BV / av 号
	if strings.HasPrefix(raw, "BV") || strings.HasPrefix(raw, "bv") {
		if m := reBV.FindStringSubmatch(raw); m != nil {
			return &Target{Kind: "video", BVID: m[1], Page: 1}, nil
		}
	}
	if m := reAV.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "/") {
		aid, _ := strconv.ParseInt(m[1], 10, 64)
		return &Target{Kind: "video", AID: aid, Page: 1}, nil
	}

	// 短链：跟随跳转拿到真实地址
	if strings.Contains(raw, "b23.tv") {
		resolved, err := c.resolveShortLink(ctx, raw)
		if err != nil {
			return nil, fmt.Errorf("解析短链失败: %w", err)
		}
		return ParseTarget(ctx, c, resolved)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("链接格式不正确: %w", err)
	}
	path := u.Path
	page := 1
	if p := u.Query().Get("p"); p != "" {
		if v, err := strconv.Atoi(p); err == nil && v > 0 {
			page = v
		}
	}

	// 剧集
	if strings.Contains(path, "/bangumi/") {
		t := &Target{Kind: "bangumi", Page: page}
		if m := reEP.FindStringSubmatch(raw); m != nil {
			t.EPID, _ = strconv.ParseInt(m[1], 10, 64)
		} else if m := reSS.FindStringSubmatch(raw); m != nil {
			t.SSID, _ = strconv.ParseInt(m[1], 10, 64)
		}
		if t.EPID == 0 && t.SSID == 0 {
			return nil, errors.New("无法从链接中识别剧集编号（ep / ss）")
		}
		return t, nil
	}

	// 普通视频
	if m := reBV.FindStringSubmatch(raw); m != nil {
		return &Target{Kind: "video", BVID: m[1], Page: page}, nil
	}
	if m := reAV.FindStringSubmatch(raw); m != nil {
		aid, _ := strconv.ParseInt(m[1], 10, 64)
		return &Target{Kind: "video", AID: aid, Page: page}, nil
	}
	return nil, errors.New("无法识别该链接，请确认是 B 站视频链接")
}

// resolveShortLink 解析 b23.tv 短链
func (c *Client) resolveShortLink(ctx context.Context, raw string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", DefaultUA)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	final := resp.Request.URL.String()
	if final == "" {
		return "", errors.New("短链没有返回跳转地址")
	}
	return final, nil
}

// SeasonResult 剧集季信息
type SeasonResult struct {
	Title string `json:"title"`
	// Cover 番剧封面地址（同样是 http 明文，需归一化后再用）
	Cover    string `json:"cover"`
	Episodes []struct {
		EpID      int64  `json:"ep_id"`
		BVID      string `json:"bvid"`
		AID       int64  `json:"aid"`
		CID       int64  `json:"cid"`
		Title     string `json:"title"`
		LongTitle string `json:"long_title"`
		Page      int    `json:"page"`
		Duration  int    `json:"duration"`
	} `json:"episodes"`
}

// season 查询剧集季信息（该接口的结果在 result 字段下，与普通接口不同）
func (c *Client) season(ctx context.Context, epID, ssID int64) (*SeasonResult, error) {
	q := url.Values{}
	if epID > 0 {
		q.Set("ep_id", strconv.FormatInt(epID, 10))
	}
	if ssID > 0 {
		q.Set("season_id", strconv.FormatInt(ssID, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBangumiView+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req, false)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var env struct {
		Code    int           `json:"code"`
		Message string        `json:"message"`
		Result  *SeasonResult `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("解析剧集信息失败: %w", err)
	}
	if env.Code != 0 || env.Result == nil {
		msg := env.Message
		if msg == "" {
			msg = fmt.Sprintf("code=%d", env.Code)
		}
		return nil, fmt.Errorf("获取剧集信息失败: %s", msg)
	}
	return env.Result, nil
}

// PageInfo 分 P 的展示信息
type PageInfo struct {
	Page     int    `json:"page"`
	Title    string `json:"title"`
	CID      int64  `json:"cid"`
	Duration int    `json:"duration"`
}

// Resolved 解析结果
type Resolved struct {
	Target    *Target    `json:"target"`
	Title     string     `json:"title"`
	Cover     string     `json:"cover"`
	Duration  int        `json:"duration"`
	Owner     string     `json:"owner"`
	OwnerFace string     `json:"ownerFace"`
	Pages     []PageInfo `json:"pages"`
	Qualities []int      `json:"qualities"`
	// Login 登录状态
	Login       bool   `json:"login"`
	Uname       string `json:"uname"`
	Face        string `json:"face"`
	Vip         bool   `json:"vip"`
	VipLabel    string `json:"vipLabel"`
	CurrentPage int    `json:"currentPage"`
	// CID 当前分 P 的 cid
	CID int64 `json:"cid"`
}

// Resolve 解析视频信息、分 P 列表与可用清晰度
func (c *Client) Resolve(ctx context.Context, target *Target) (*Resolved, error) {
	res := &Resolved{Target: target, CurrentPage: target.Page}

	// 登录状态
	if nav, err := c.Nav(ctx); err == nil && nav != nil {
		res.Login = nav.IsLogin
		res.Uname = nav.Uname
		res.Face = avatarURL(nav.Face)
		res.Vip = nav.IsVip()
		res.VipLabel = nav.VipLabel
	}

	if target.Kind == "bangumi" {
		season, err := c.season(ctx, target.EPID, target.SSID)
		if err != nil {
			return nil, err
		}
		res.Title = season.Title
		for _, ep := range season.Episodes {
			title := ep.LongTitle
			if title == "" {
				title = ep.Title
			}
			res.Pages = append(res.Pages, PageInfo{
				Page:     len(res.Pages) + 1,
				Title:    title,
				CID:      ep.CID,
				Duration: ep.Duration,
			})
		}
		if len(res.Pages) == 0 {
			return nil, errors.New("该剧集没有可下载的分集")
		}
		idx := target.Page - 1
		if idx < 0 || idx >= len(res.Pages) {
			idx = 0
		}
		res.CurrentPage = idx + 1
		res.CID = res.Pages[idx].CID
		res.Duration = res.Pages[idx].Duration
		// 番剧封面由 season 接口给出
		res.Cover = coverURL(season.Cover)
		if season.Title != "" {
			res.Owner = "剧集"
		}
	} else {
		bvid := target.BVID
		if bvid == "" && target.AID > 0 {
			info, err := c.viewByAID(ctx, target.AID)
			if err != nil {
				return nil, err
			}
			bvid = info.BVID
		}
		info, err := c.View(ctx, bvid)
		if err != nil {
			return nil, err
		}
		res.Title = info.Title
		res.Cover = coverURL(info.Pic)
		res.Duration = info.Duration
		res.Owner = info.Owner.Name
		res.OwnerFace = avatarURL(info.Owner.Face)
		for _, p := range info.Pages {
			title := p.Part
			if title == "" {
				title = fmt.Sprintf("P%d", p.Page)
			}
			res.Pages = append(res.Pages, PageInfo{
				Page:     p.Page,
				Title:    title,
				CID:      p.CID,
				Duration: p.Duration,
			})
		}
		if len(res.Pages) == 0 {
			res.Pages = append(res.Pages, PageInfo{Page: 1, Title: info.Title, CID: info.CID, Duration: info.Duration})
		}
		idx := target.Page - 1
		if idx < 0 || idx >= len(res.Pages) {
			idx = 0
		}
		res.CurrentPage = idx + 1
		res.CID = res.Pages[idx].CID
		target.BVID = info.BVID
	}

	// 可用清晰度
	if res.CID > 0 {
		if play, err := c.PlayURL(ctx, target.BVID, res.CID, 127); err == nil {
			res.Qualities = QualityList(play.AcceptQuality)
		}
	}
	// accept_quality 列出的是「视频支持」的档位，不代表当前账号有权下载。
	// 未登录时服务端只会给到 720P 及以下，这里提前过滤，
	// 免得用户选了一个根本拿不到的清晰度，最后下载下来还是 720P。
	if !res.Login {
		limited := res.Qualities[:0]
		for _, q := range res.Qualities {
			if q <= 64 {
				limited = append(limited, q)
			}
		}
		res.Qualities = limited
	}
	if len(res.Qualities) == 0 {
		res.Qualities = []int{80, 64, 32, 16}
	}
	return res, nil
}

// viewByAID 用 av 号查询视频
func (c *Client) viewByAID(ctx context.Context, aid int64) (*VideoInfo, error) {
	q := url.Values{}
	q.Set("aid", strconv.FormatInt(aid, 10))
	info := &VideoInfo{}
	if err := c.request(ctx, apiView, q, info); err != nil {
		return nil, err
	}
	return info, nil
}

// Plan 下载计划
type Plan struct {
	// FileName 建议的文件名
	FileName string `json:"fileName"`
	// Title 视频标题
	Title string `json:"title"`
	// Page 分 P
	Page int `json:"page"`
	// PageTitle 分 P 标题
	PageTitle string `json:"pageTitle"`
	// Quality 实际清晰度编号
	Quality int `json:"quality"`
	// QualityName 清晰度名称
	QualityName string `json:"qualityName"`
	// TotalSize 总字节数
	TotalSize int64 `json:"totalSize"`
	// Prefix 本地生成的文件头
	Prefix []byte `json:"-"`
	// Parts 远端片段
	Parts []models.FilePart `json:"-"`
	// SingleFile 是否是单文件（无需合并）
	SingleFile bool `json:"singleFile"`
	// FragmentFix 下载完成后需要修正的分片轨道号（无则不需要修正）
	FragmentFix *FragmentFix `json:"fragmentFix,omitempty"`
	// BVID 视频号（重新签发地址时需要）
	BVID string `json:"bvid"`
	// CID 分 P 的 cid
	CID int64 `json:"cid"`
	// QN 请求的清晰度
	QN int `json:"qn"`
}

// Spec 重新签发下载所需的参数
type Spec struct {
	BVID      string `json:"bvid"`
	CID       int64  `json:"cid"`
	QN        int    `json:"qn"`
	Page      int    `json:"page"`
	Title     string `json:"title"`
	PageTitle string `json:"pageTitle"`
	// Single 原计划是否为单文件。
	//
	// 重新签发必须保持与原计划相同的文件布局，
	// 否则续传的分块位置会错位，因此这里要记住走的是哪条路径。
	Single bool `json:"single"`
	// FragmentFix 原计划里音频轨道号的修正方案。
	//
	// 重新签发时必须沿用同一个轨道号，否则合并后的 moov 会变，
	// 已经下好的分片数据将无法与文件头对应。
	FragmentFix *FragmentFix `json:"fragmentFix,omitempty"`
}

// ToFileInfo 转成下载器使用的文件信息
func (p *Plan) ToFileInfo() *models.FileInfo {
	spec, _ := json.Marshal(Spec{
		BVID:        p.BVID,
		CID:         p.CID,
		QN:          p.QN,
		Page:        p.Page,
		Title:       p.Title,
		PageTitle:   p.PageTitle,
		Single:      p.SingleFile,
		FragmentFix: p.FragmentFix,
	})
	info := &models.FileInfo{
		FileName:     p.FileName,
		TotalSize:    p.TotalSize,
		Resumable:    true,
		Ext:          ".mp4",
		Parts:        p.Parts,
		DataOffset:   int64(len(p.Prefix)),
		PrefixData:   base64.StdEncoding.EncodeToString(p.Prefix),
		Resolver:     ResolverName,
		ResolverData: string(spec),
	}
	if len(p.Parts) > 0 {
		info.URL = p.Parts[0].URL
	}
	// 服务端可能因为账号权限或该视频不支持而换档，这里明确告知，
	// 免得用户选了 4K 却拿到 720P（或选了 360P 却拿到 1080P）的文件而不知情。
	if p.QN > 0 && p.Quality > 0 && p.Quality != p.QN {
		info.Note = fmt.Sprintf("所选画质 %s 不可用，已调整为 %s", QualityName(p.QN), p.QualityName)
	}
	return info
}

// ResolverName 下载地址重签发器的标识
const ResolverName = "bilibili"

// BuildPlan 解析出可直接交给下载器的下载计划。
//
// 优先走 DASH：视频与音频分两条流下载后合并成 mp4，
// 这样才能拿到 1080P 以上（含大会员 4K）的高画质。
// 服务端没有提供 DASH 时回退到单文件地址。
func (c *Client) BuildPlan(ctx context.Context, resolved *Resolved, qn int) (*Plan, error) {
	if resolved.CID == 0 {
		return nil, errors.New("缺少分 P 信息")
	}
	bvid := resolved.Target.BVID
	play, err := c.PlayURL(ctx, bvid, resolved.CID, qn)
	if err != nil {
		return nil, err
	}
	pageTitle := ""
	if len(resolved.Pages) > 0 {
		pageTitle = resolved.Pages[resolved.CurrentPage-1].Title
	}
	var dashErr error
	if play.Dash != nil && len(play.Dash.Video) > 0 {
		plan, err := c.buildDashPlan(ctx, play, qn, resolved.Title, resolved.CurrentPage, pageTitle, 0)
		if err == nil {
			plan.BVID = bvid
			plan.CID = resolved.CID
			plan.QN = qn
			return plan, nil
		}
		dashErr = err
		// DASH 流所在节点连不通时，改用音视频合一的单文件地址
		if single, serr := c.playURL(ctx, bvid, resolved.CID, qn, fnvalSingle, false); serr == nil && len(single.Durl) > 0 {
			play = single
		}
	}
	// 回退：单文件地址
	plan, err := c.buildSinglePlan(ctx, play, resolved.Title, resolved.CurrentPage, pageTitle)
	if err != nil {
		if dashErr != nil {
			return nil, fmt.Errorf("%w（分流流不可用：%v）", err, dashErr)
		}
		return nil, err
	}
	plan.BVID = bvid
	plan.CID = resolved.CID
	plan.QN = qn
	return plan, nil
}

// Refresh 重新签发下载计划。
//
// B 站的下载地址带时效签名，过期后需要重新签发；
// 文件布局（各段偏移与文件头长度）保持不变，续传才能接上。
func (c *Client) Refresh(ctx context.Context, spec Spec) (*Plan, error) {
	// 原计划是单文件就继续走单文件，保持文件布局不变
	if spec.Single {
		play, err := c.playURL(ctx, spec.BVID, spec.CID, spec.QN, fnvalSingle, false)
		if err != nil {
			return nil, err
		}
		plan, err := c.buildSinglePlan(ctx, play, spec.Title, spec.Page, spec.PageTitle)
		if err != nil {
			return nil, err
		}
		plan.BVID = spec.BVID
		plan.CID = spec.CID
		plan.QN = spec.QN
		return plan, nil
	}

	play, err := c.PlayURL(ctx, spec.BVID, spec.CID, spec.QN)
	if err != nil {
		return nil, err
	}
	if play.Dash == nil || len(play.Dash.Video) == 0 {
		return nil, errors.New("重新签发失败：服务端未返回分流地址")
	}
	// 沿用原计划的音频轨道号，保证重新签发后的文件头与已下载的数据一致
	var forcedAudioTrackID uint32
	if spec.FragmentFix != nil {
		forcedAudioTrackID = spec.FragmentFix.AudioTrackID
	}
	plan, err := c.buildDashPlan(ctx, play, spec.QN, spec.Title, spec.Page, spec.PageTitle, forcedAudioTrackID)
	if err != nil {
		return nil, err
	}
	plan.BVID = spec.BVID
	plan.CID = spec.CID
	plan.QN = spec.QN
	return plan, nil
}

// buildDashPlan 构造 DASH 下载计划（视频 + 音频合并）
//
// forcedAudioTrackID 大于 0 时强制音频轨道使用该编号（重新签发时沿用原方案）。
func (c *Client) buildDashPlan(ctx context.Context, play *PlayURL, qn int, title string, page int, pageTitle string, forcedAudioTrackID uint32) (*Plan, error) {
	videoCandidates := dashVideoCandidates(play.Dash.Video, qn)
	if len(videoCandidates) == 0 {
		return nil, errors.New("没有可用的视频流")
	}
	audioCandidates := dashAudioCandidates(play.Dash.Audio)

	videoGroups := groupVideoURLs(videoCandidates)
	audioGroups := groupAudioURLs(audioCandidates)
	videoIDs := make([]int, len(videoCandidates))
	for i, v := range videoCandidates {
		videoIDs[i] = v.ID
	}

	// 视频与音频并行探测，取最先连通的节点。
	// B 站同一条流会分配多个 CDN 节点，个别节点不通是常态，
	// 因此这里对所有候选并行试探，而不是只赌第一个地址。
	videoCh := make(chan probeResult, 1)
	audioCh := make(chan probeResult, 1)
	go func() {
		data, total, url, err := c.probeGroups(ctx, videoGroups)
		videoCh <- probeResult{data: data, total: total, url: url, err: err}
	}()
	go func() {
		data, total, url, err := c.probeGroups(ctx, audioGroups)
		audioCh <- probeResult{data: data, total: total, url: url, err: err}
	}()

	videoRes := <-videoCh
	if videoRes.err != nil {
		return nil, fmt.Errorf("获取视频流信息失败: %w", videoRes.err)
	}
	audioRes := <-audioCh

	videoHeader, err := parseStreamHeader(videoRes.data, videoRes.total)
	if err != nil {
		return nil, fmt.Errorf("解析视频流失败: %w", err)
	}

	var audioHeader *streamHeader
	audioTotal := int64(0)
	if audioRes.err == nil {
		audioHeader, err = parseStreamHeader(audioRes.data, audioRes.total)
		if err != nil {
			return nil, fmt.Errorf("解析音频流失败: %w", err)
		}
		audioTotal = audioRes.total
	}

	// 轨道号决策。
	//
	// 两条流是独立文件，轨道号各自从 1 开始，并不保证音频用 2。
	// 播放器按分片里 tfhd 的轨道号归类样本，moov 声明的轨道号必须与之一致，
	// 否则音频样本会被并进视频轨道（听不到声音，且时间轴在音频起点处回退）。
	// 轨道号冲突时只能给音频换一个号，而分片数据在远端无法改写，
	// 因此标记出来，等文件下载完成后在本地修正。
	videoTrackID, audioTrackID, needTrackFix := resolveTrackIDs(
		videoHeader.TrackID, audioTrackIDOf(audioHeader), forcedAudioTrackID, audioHeader != nil)

	prefix, err := buildPrefix(videoHeader, audioHeader, videoTrackID, audioTrackID)
	if err != nil {
		return nil, err
	}

	parts := make([]models.FilePart, 0, 2)
	fileOffset := int64(len(prefix))

	videoSize := videoRes.total - videoHeader.FragStart
	if videoSize <= 0 {
		return nil, errors.New("视频流数据不完整")
	}
	parts = append(parts, models.FilePart{
		URL:         videoRes.url,
		RemoteStart: videoHeader.FragStart,
		RemoteEnd:   videoRes.total - 1,
		FileStart:   fileOffset,
		Size:        videoSize,
	})
	fileOffset += videoSize

	audioPartIndex := -1
	if audioHeader != nil {
		audioSize := audioTotal - audioHeader.FragStart
		if audioSize > 0 {
			audioPartIndex = len(parts)
			parts = append(parts, models.FilePart{
				URL:         audioRes.url,
				RemoteStart: audioHeader.FragStart,
				RemoteEnd:   audioTotal - 1,
				FileStart:   fileOffset,
				Size:        audioSize,
			})
			fileOffset += audioSize
		}
	}

	// 以真正选中的轨道档位为准。
	// play.Quality 只是服务端对请求的应答（回显用户所选档位），
	// 而 dash 里可能同时存在多档流，实际下到的未必是它，
	// 用它会导致文件名写着 360P、内容却是 1080P。
	quality := videoIDs[0]
	if quality <= 0 {
		quality = play.Quality
	}
	plan := &Plan{
		Title:       title,
		Page:        page,
		PageTitle:   pageTitle,
		Quality:     quality,
		QualityName: QualityName(quality),
		TotalSize:   fileOffset,
		Prefix:      prefix,
		Parts:       parts,
	}
	if needTrackFix && audioPartIndex > 0 {
		plan.FragmentFix = &FragmentFix{
			AudioTrackID:   audioTrackID,
			AudioPartIndex: audioPartIndex,
		}
	}
	plan.FileName = BuildFileName(plan)
	return plan, nil
}

// probeResult 一次流头部探测的结果
type probeResult struct {
	data  []byte
	total int64
	url   string
	err   error
}

// probeConcurrency 同时探测的节点数上限
const probeConcurrency = 6

// groupVideoURLs 把视频候选按「清晰度 + 编码」分组。
//
// 同一组内是同一条流在不同 CDN 节点上的副本，
// 组与组之间按「清晰度降序、编码兼容性优先」排列，
// 逐组探测可以保证优先用上兼容性最好的 AVC 流。
func groupVideoURLs(candidates []DashVideo) [][]string {
	var groups [][]string
	var lastID, lastCodec int
	for i, v := range candidates {
		urls := streamURLs(v.BaseURL, v.BaseURL2)
		if len(urls) == 0 {
			continue
		}
		if i == 0 || v.ID != lastID || v.CodecID != lastCodec {
			groups = append(groups, []string{})
			lastID, lastCodec = v.ID, v.CodecID
		}
		g := len(groups) - 1
		groups[g] = append(groups[g], urls...)
	}
	return groups
}

// groupAudioURLs 把音频候选按「编码 + 码率」分组
func groupAudioURLs(candidates []DashAudio) [][]string {
	var groups [][]string
	var lastID, lastCodec int
	for i, a := range candidates {
		urls := streamURLs(a.BaseURL, a.BaseURL2)
		if len(urls) == 0 {
			continue
		}
		if i == 0 || a.ID != lastID || a.CodecID != lastCodec {
			groups = append(groups, []string{})
			lastID, lastCodec = a.ID, a.CodecID
		}
		g := len(groups) - 1
		groups[g] = append(groups[g], urls...)
	}
	return groups
}

// probeGroups 按优先级逐组探测，组内并行、组间串行。
//
// 这样既能快速跳过不通的节点，又保证优先用上更合适的编码。
func (c *Client) probeGroups(ctx context.Context, groups [][]string) ([]byte, int64, string, error) {
	var lastErr error
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		data, total, url, err := c.probeAny(ctx, g)
		if err == nil {
			return data, total, url, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("没有候选地址可用")
	}
	return nil, 0, "", lastErr
}

// probeAny 并行探测候选地址，返回最先连通的一个。
//
// B 站会为同一条流分配多个 CDN 节点，其中个别节点网络不通，
// 逐个串行等待会把整个流程拖得很长，因此这里并发试探。
func (c *Client) probeAny(ctx context.Context, urls []string) ([]byte, int64, string, error) {
	if len(urls) == 0 {
		return nil, 0, "", errors.New("没有候选地址")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type outcome struct {
		data  []byte
		total int64
		url   string
		err   error
	}
	ch := make(chan outcome, len(urls))
	sem := make(chan struct{}, probeConcurrency)
	for _, u := range urls {
		go func(u string) {
			sem <- struct{}{}
			defer func() { <-sem }()
			data, total, err := c.fetchStreamHead(ctx, u)
			ch <- outcome{data: data, total: total, url: u, err: err}
		}(u)
	}

	var lastErr error
	for i := 0; i < len(urls); i++ {
		r := <-ch
		if r.err == nil {
			return r.data, r.total, r.url, nil
		}
		if lastErr == nil {
			lastErr = r.err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有候选地址可用")
	}
	return nil, 0, "", lastErr
}

// buildPrefix 拼出合并后文件的头部（ftyp + 合并后的 moov）
//
// videoTrackID / audioTrackID 是合并后 moov 里两条轨道使用的编号，
// 必须与分片数据里 tfhd 的编号一致。
func buildPrefix(videoHeader *streamHeader, audioHeader *streamHeader, videoTrackID, audioTrackID uint32) ([]byte, error) {
	ftyp := videoHeader.FTyp
	if len(ftyp) == 0 {
		return nil, errors.New("视频流缺少 ftyp 盒")
	}
	if audioHeader == nil {
		// 没有音频流：直接沿用原始 moov
		out := make([]byte, 0, len(ftyp)+len(videoHeader.Moov))
		out = append(out, ftyp...)
		out = append(out, videoHeader.Moov...)
		return out, nil
	}
	moov, err := mergeMoov(videoHeader.Moov, audioHeader.Moov, videoTrackID, audioTrackID)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(ftyp)+len(moov))
	out = append(out, ftyp...)
	out = append(out, moov...)
	return out, nil
}

// buildSinglePlan 构造单文件下载计划（服务端未提供 DASH 时）
//
// durl 可能有多个元素，代表同一文件被切成若干段，需要按顺序拼接。
func (c *Client) buildSinglePlan(ctx context.Context, play *PlayURL, title string, page int, pageTitle string) (*Plan, error) {
	if len(play.Durl) == 0 {
		return nil, errors.New("没有可用的下载地址")
	}
	parts := make([]models.FilePart, 0, len(play.Durl))
	var total int64
	for _, d := range play.Durl {
		u := streamURL(d.URL, d.BackupURL)
		if u == "" {
			continue
		}
		size := d.Size
		if size <= 0 {
			size = d.Length
		}
		if size <= 0 {
			// 长度未知：交给下载器读到流结束
			parts = append(parts, models.FilePart{
				URL: u, RemoteStart: 0, RemoteEnd: -1, FileStart: total, Size: 0,
			})
			continue
		}
		parts = append(parts, models.FilePart{
			URL: u, RemoteStart: 0, RemoteEnd: size - 1, FileStart: total, Size: size,
		})
		total += size
	}
	if len(parts) == 0 {
		return nil, errors.New("没有可用的下载地址")
	}
	quality := play.Quality
	plan := &Plan{
		Title:       title,
		Page:        page,
		PageTitle:   pageTitle,
		Quality:     quality,
		QualityName: QualityName(quality),
		TotalSize:   total,
		SingleFile:  true,
		Parts:       parts,
	}
	plan.FileName = BuildFileName(plan)
	return plan, nil
}

// fetchStreamHead 读取远端流的头部，并返回文件总大小
func (c *Client) fetchStreamHead(ctx context.Context, rawURL string) ([]byte, int64, error) {
	const headSize = 256 << 10
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	c.applyHeaders(req, false)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", headSize-1))
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, headSize))
	if err != nil {
		return nil, 0, err
	}
	total := int64(0)
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		// 形如 "bytes 0-262143/12345678"
		if idx := strings.LastIndex(cr, "/"); idx >= 0 {
			total, _ = strconv.ParseInt(strings.TrimSpace(cr[idx+1:]), 10, 64)
		}
	}
	if total <= 0 {
		total = resp.ContentLength + int64(headSize)
	}
	return data, total, nil
}

// BuildFileName 依据标题与分 P 生成文件名
func BuildFileName(plan *Plan) string {
	name := sanitizeFileName(plan.Title)
	if name == "" {
		name = "bilibili"
	}
	parts := []string{name}
	// 分 P 标题与总标题相同时不重复拼接
	if plan.PageTitle != "" && plan.PageTitle != plan.Title {
		pageTitle := sanitizeFileName(plan.PageTitle)
		if pageTitle == "" {
			pageTitle = fmt.Sprintf("P%d", plan.Page)
		}
		parts = append(parts, pageTitle)
	} else if plan.Page > 1 {
		parts = append(parts, fmt.Sprintf("P%d", plan.Page))
	}
	parts = append(parts, plan.QualityName)
	return strings.Join(parts, "_") + ".mp4"
}

// sanitizeFileName 去掉文件名里的非法字符
func sanitizeFileName(raw string) string {
	raw = strings.TrimSpace(raw)
	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\r", " ", "\n", " ",
	)
	raw = replacer.Replace(raw)
	raw = strings.TrimSpace(raw)
	// 去掉首尾的点，避免生成隐藏文件
	raw = strings.Trim(raw, ".")
	if len([]rune(raw)) > 80 {
		raw = string([]rune(raw)[:80])
	}
	return raw
}

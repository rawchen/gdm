package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"GDM/bilibili"
	"GDM/models"
)

// BiliQR 登录二维码
type BiliQR struct {
	// Key 二维码标识，轮询时使用
	Key string `json:"key"`
	// URL 二维码内容
	URL string `json:"url"`
	// Image PNG 图片的 base64（不含 data URI 前缀）
	Image string `json:"image"`
}

// BiliAccount 账号信息
type BiliAccount struct {
	// Login 是否已登录
	Login bool `json:"login"`
	// Uname 用户名
	Uname string `json:"uname"`
	// Face 头像
	Face string `json:"face"`
	// Vip 是否大会员
	Vip bool `json:"vip"`
	// VipLabel 会员类型文案
	VipLabel string `json:"vipLabel"`
}

// BiliLoginStatus 扫码登录状态
type BiliLoginStatus struct {
	// Status 状态码
	Status int `json:"status"`
	// Message 状态描述
	Message string `json:"message"`
	// Success 是否登录成功
	Success bool `json:"success"`
	// Account 登录成功后的账号信息
	Account *BiliAccount `json:"account"`
}

// biliCtx 取请求上下文，未启动时用后台上下文
//
// 解析下载计划时要试探多个 CDN 节点，不通的节点会等到连接超时，
// 因此留出比普通接口更宽裕的时间。
func (a *App) biliCtx() (context.Context, context.CancelFunc) {
	if a.ctx != nil {
		return context.WithTimeout(a.ctx, 120*time.Second)
	}
	return context.WithTimeout(context.Background(), 120*time.Second)
}

// biliClient 按本地保存的登录态创建客户端
func (a *App) biliClient() *bilibili.Client {
	return bilibili.NewClient(bilibili.LoadState().Cookie)
}

// BiliGenerateQR 申请 B 站登录二维码
func (a *App) BiliGenerateQR() (*BiliQR, error) {
	ctx, cancel := a.biliCtx()
	defer cancel()

	qrCode, err := a.biliClient().GenerateQR(ctx)
	if err != nil {
		return nil, err
	}
	png, err := bilibili.QRPNG(qrCode.URL)
	if err != nil {
		return nil, fmt.Errorf("生成二维码图片失败: %w", err)
	}
	return &BiliQR{
		Key:   qrCode.Key,
		URL:   qrCode.URL,
		Image: base64.StdEncoding.EncodeToString(png),
	}, nil
}

// BiliPollQR 轮询扫码登录状态
func (a *App) BiliPollQR(key string) (*BiliLoginStatus, error) {
	ctx, cancel := a.biliCtx()
	defer cancel()

	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("二维码标识为空")
	}
	client := a.biliClient()
	res, err := client.PollQR(ctx, key)
	if err != nil {
		return nil, err
	}
	out := &BiliLoginStatus{
		Status:  res.Status,
		Message: res.Message,
		Success: res.Success,
	}
	if res.Success {
		// 持久化登录态
		state := bilibili.LoadState()
		state.Cookie = res.Cookie
		if err := state.Save(); err != nil {
			return nil, fmt.Errorf("保存登录状态失败: %w", err)
		}
		// 必须用保存后的登录态重新建客户端，
		// 否则拿到的还是扫码前的旧凭据，账号信息会一直是「未登录」。
		if nav, err := a.biliClient().Nav(ctx); err == nil && nav != nil {
			out.Account = &BiliAccount{
				Login:    nav.IsLogin,
				Uname:    nav.Uname,
				Face:     nav.Face,
				Vip:      nav.IsVip(),
				VipLabel: nav.VipLabel,
			}
		}
	}
	return out, nil
}

// BiliLogout 退出登录并清除本地登录态
func (a *App) BiliLogout() error {
	ctx, cancel := a.biliCtx()
	defer cancel()

	client := a.biliClient()
	_ = client.Logout(ctx)
	state := bilibili.LoadState()
	return state.Clear()
}

// BiliAccount 查询当前登录状态
func (a *App) BiliAccount() (*BiliAccount, error) {
	ctx, cancel := a.biliCtx()
	defer cancel()

	nav, err := a.biliClient().Nav(ctx)
	if err != nil {
		// 未登录是正常状态，不是错误
		if bilibili.IsNotLogin(err) {
			return &BiliAccount{Login: false}, nil
		}
		return nil, err
	}
	return &BiliAccount{
		Login:    nav.IsLogin,
		Uname:    nav.Uname,
		Face:     nav.Face,
		Vip:      nav.IsVip(),
		VipLabel: nav.VipLabel,
	}, nil
}

// BiliParse 解析 B 站视频，返回分 P 列表与可用清晰度
func (a *App) BiliParse(rawURL string, page int) (*bilibili.Resolved, error) {
	ctx, cancel := a.biliCtx()
	defer cancel()

	client := a.biliClient()
	target, err := bilibili.ParseTarget(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	if page > 0 {
		target.Page = page
	}
	return client.Resolve(ctx, target)
}

// BiliBuildPlan 生成 B 站视频的下载信息，可直接用于新建任务
func (a *App) BiliBuildPlan(rawURL string, page int, qn int) (*models.FileInfo, error) {
	ctx, cancel := a.biliCtx()
	defer cancel()

	client := a.biliClient()
	target, err := bilibili.ParseTarget(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	if page > 0 {
		target.Page = page
	}
	if qn <= 0 {
		qn = 80
	}
	resolved, err := client.Resolve(ctx, target)
	if err != nil {
		return nil, err
	}
	plan, err := client.BuildPlan(ctx, resolved, qn)
	if err != nil {
		return nil, err
	}
	info := plan.ToFileInfo()
	// 保留原始链接，便于界面展示与重新解析
	if len(plan.Parts) > 0 {
		info.URL = plan.Parts[0].URL
	}
	return info, nil
}

// registerBiliResolver 注册 B 站下载地址重签发器。
//
// B 站的下载地址带时效签名，续传时可能已经过期，
// 过期后按任务里保存的参数重新签发，保证能接上进度。
func (a *App) registerBiliResolver() {
	if a.manager == nil {
		return
	}
	a.manager.SetResolver(bilibili.ResolverName, func(data string) ([]models.FilePart, error) {
		ctx, cancel := a.biliCtx()
		defer cancel()

		var spec bilibili.Spec
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return nil, fmt.Errorf("解析 B 站下载参数失败: %w", err)
		}
		client := a.biliClient()
		plan, err := client.Refresh(ctx, spec)
		if err != nil {
			return nil, err
		}
		return plan.Parts, nil
	})

	// 注册下载完成后的本地修正。
	//
	// B 站的音视频是两条彼此独立的流，各自的轨道号从 1 开始，
	// 并不保证音频用 2。当两条流轨道号相同时，合并进同一个 moov 就得给
	// 音频换一个号，而分片数据在远端没法逐字节改写，只能下载完成后本地修正。
	// 不修正的话播放器会把音频样本并进视频轨道：听不到声音，
	// 且视频轨的时间轴在音频起点处回退到 0（播放时跳回开头）。
	a.manager.SetPostProcessor(bilibili.ResolverName, func(data string, path string, parts []models.FilePart, report func(string)) (string, error) {
		var spec bilibili.Spec
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return "", fmt.Errorf("解析 B 站下载参数失败: %w", err)
		}
		if spec.FragmentFix == nil {
			return "", nil
		}
		return "", bilibili.ApplyFragmentFix(path, parts, *spec.FragmentFix)
	})
}

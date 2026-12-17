// Package mp4frag 处理分片 MP4（fMP4）流的解析与合并。
//
// 分片 MP4 的结构是：
//
//	ftyp | moov(含 mvex) | sidx | moof+mdat | moof+mdat | ...
//
// 与渐进式 MP4 不同，它的 moov 里没有 chunk 偏移表（stco/co64），
// 样本数据由每个分片（moof + mdat）自带描述（tfhd/tfdt/trun）。
//
// 合并两条独立流（视频 + 音频）的做法是：
//
//  1. 用两条流各自的 moov 拼出一个新的 moov，里面有两条轨道
//     与一个同时描述两条轨道的 mvex；
//  2. 把两条流的分片数据首尾相接放在文件头之后；
//  3. 下载完成后在本地修正分片里的轨道号与分片序号
//     （见 fix.go）。
//
// 全程只搬运字节，不做任何转码，因此不需要 ffmpeg。
package mp4frag

import (
	"encoding/binary"
	"errors"
	"fmt"

	"GDM/mediamp4"
)

// tfhd 标志位
const (
	// FlagBaseDataOffset tfhd 带 base-data-offset 字段
	FlagBaseDataOffset uint32 = 0x000001
	// FlagDefaultBaseIsMoof tfhd 的默认基准是分片自身（moof）
	FlagDefaultBaseIsMoof uint32 = 0x020000
)

// Layout 描述一条分片 MP4 流在远端文件里的布局
type Layout struct {
	// TotalSize 远端文件总大小
	TotalSize int64
	// Ftyp 文件类型盒的完整字节
	Ftyp []byte
	// Moov moov 盒的完整字节
	Moov []byte
	// FragStart 分片区起点（第一个 moof 的偏移）
	FragStart int64
	// TrackID 分片（moof）里 tfhd 使用的轨道号
	TrackID uint32
	// Flags 第一个分片的 tfhd 标志位
	Flags uint32
}

// Result 合并结果
type Result struct {
	// Ftyp 文件类型盒（沿用视频流的）
	Ftyp []byte
	// Moov 合并后的 moov 盒
	Moov []byte
	// VideoTrackID 合并后 moov 里视频轨道的轨道号
	VideoTrackID uint32
	// AudioTrackID 合并后 moov 里音频轨道的轨道号
	AudioTrackID uint32
}

// Prefix 返回合并后的文件头（ftyp + moov）
func (r *Result) Prefix() []byte {
	out := make([]byte, 0, len(r.Ftyp)+len(r.Moov))
	out = append(out, r.Ftyp...)
	out = append(out, r.Moov...)
	return out
}

// IsFragmented 判断 moov 是否为分片 MP4 的 moov（含 mvex）
func IsFragmented(moov []byte) bool {
	if len(moov) < 8 {
		return false
	}
	_, ok := mediamp4.FindBox(moov, 8, int64(len(moov)), "mvex")
	return ok
}

// FragmentInfo 读取 moof 中 traf/tfhd 的轨道号与标志位
func FragmentInfo(moof []byte) (uint32, uint32) {
	for _, b := range mediamp4.ScanBoxes(moof, 8, int64(len(moof))) {
		if b.Type != "traf" {
			continue
		}
		for _, c := range mediamp4.ScanBoxes(moof, b.Payload, b.End()) {
			if c.Type != "tfhd" || c.Payload+8 > int64(len(moof)) {
				continue
			}
			// tfhd 结构：version+flags(4) track_ID(4) ...
			flags := binary.BigEndian.Uint32(moof[c.Payload:c.Payload+4]) & 0x00FFFFFF
			return binary.BigEndian.Uint32(moof[c.Payload+4 : c.Payload+8]), flags
		}
	}
	return 0, 0
}

// Merge 合并视频流与音频流（两条都是分片 MP4）。
//
// durationSec 是视频时长（秒）。分片 MP4 的时长写在 mehd 里，
// 有些流没有这个盒，这时用时长兜底补齐轨道时长。
func Merge(video, audio *Layout, durationSec float64) (*Result, error) {
	if video == nil || audio == nil {
		return nil, errors.New("缺少视频流或音频流")
	}
	if len(video.Moov) == 0 || len(audio.Moov) == 0 {
		return nil, errors.New("流数据不完整（缺少 moov）")
	}

	const (
		videoTrackID uint32 = 1
		audioTrackID uint32 = 2
	)

	mvhd, err := firstChild(video.Moov, "mvhd")
	if err != nil {
		return nil, fmt.Errorf("视频 moov: %w", err)
	}
	vTrak, err := firstChild(video.Moov, "trak")
	if err != nil {
		return nil, fmt.Errorf("视频 moov: %w", err)
	}
	aTrak, err := firstChild(audio.Moov, "trak")
	if err != nil {
		return nil, fmt.Errorf("音频 moov: %w", err)
	}

	if err := mediamp4.SetTrakTrackID(vTrak, videoTrackID); err != nil {
		return nil, fmt.Errorf("视频轨道: %w", err)
	}
	if err := mediamp4.SetTrakTrackID(aTrak, audioTrackID); err != nil {
		return nil, fmt.Errorf("音频轨道: %w", err)
	}

	// mvhd：沿用视频的，next_track_ID 指向下一条可用轨道号
	mvhd = append([]byte(nil), mvhd...)
	if len(mvhd) >= 12 {
		binary.BigEndian.PutUint32(mvhd[len(mvhd)-4:], audioTrackID+1)
	}

	// 补齐时长：分片 MP4 里这些字段通常是 0，严格的解析器
	// （Windows 自带播放器走 Media Foundation）会因此判定轨道不可播放。
	movieTS := mediamp4.MovieTimescale(video.Moov)
	videoDur := mediamp4.FragmentDuration(video.Moov)
	videoDurMovie := videoDur
	videoDurMedia := mediamp4.ScaleDuration(videoDur, movieTS, mediamp4.MediaTimescale(vTrak))

	audioTS := mediamp4.MovieTimescale(audio.Moov)
	audioDur := mediamp4.FragmentDuration(audio.Moov)
	audioDurMovie := mediamp4.ScaleDuration(audioDur, audioTS, movieTS)
	audioDurMedia := mediamp4.ScaleDuration(audioDur, audioTS, mediamp4.MediaTimescale(aTrak))

	// 有些流没有 mehd，用视频时长兜底
	if durationSec > 0 {
		if videoDurMovie == 0 {
			videoDurMovie = uint64(durationSec * float64(movieTS))
			videoDurMedia = uint64(durationSec * float64(mediamp4.MediaTimescale(vTrak)))
		}
		if audioDurMovie == 0 {
			audioDurMovie = uint64(durationSec * float64(movieTS))
			audioDurMedia = uint64(durationSec * float64(mediamp4.MediaTimescale(aTrak)))
		}
	}

	if movieTS > 0 {
		if content := mvhd[8:]; len(content) >= 20 {
			dur := videoDurMovie
			if audioDurMovie > dur {
				dur = audioDurMovie
			}
			mediamp4.SetDuration(content, dur)
		}
	}
	mediamp4.SetTrakDuration(vTrak, videoDurMovie, videoDurMedia)
	mediamp4.SetTrakDuration(aTrak, audioDurMovie, audioDurMedia)

	// mvex：mehd 取视频的，trex 需要同时描述两条轨道
	newMvex, err := buildMvex(video.Moov, audio.Moov, videoTrackID, audioTrackID)
	if err != nil {
		return nil, err
	}

	body := make([]byte, 0, len(mvhd)+len(vTrak)+len(aTrak)+len(newMvex))
	body = append(body, mvhd...)
	body = append(body, vTrak...)
	body = append(body, aTrak...)
	body = append(body, newMvex...)

	return &Result{
		Ftyp:         video.Ftyp,
		Moov:         mediamp4.Build("moov", body),
		VideoTrackID: videoTrackID,
		AudioTrackID: audioTrackID,
	}, nil
}

// firstChild 取出 moov 的第一个指定类型的子盒
func firstChild(moov []byte, typ string) ([]byte, error) {
	box, ok := mediamp4.FindBox(moov, 8, int64(len(moov)), typ)
	if !ok {
		return nil, fmt.Errorf("moov 缺少 %s 盒", typ)
	}
	child := mediamp4.Extract(moov, box)
	if len(child) == 0 {
		return nil, fmt.Errorf("moov 的 %s 盒数据不完整", typ)
	}
	return child, nil
}

// buildMvex 构造同时描述两条轨道的 mvex
func buildMvex(videoMoov, audioMoov []byte, videoTrackID, audioTrackID uint32) ([]byte, error) {
	var parts [][]byte

	// mehd：全局分片时长，沿用视频的
	if vMvex, ok := mediamp4.FindBox(videoMoov, 8, int64(len(videoMoov)), "mvex"); ok {
		if mehd, ok := mediamp4.FindBox(videoMoov, vMvex.Payload, vMvex.End(), "mehd"); ok {
			if b := mediamp4.Extract(videoMoov, mehd); b != nil {
				parts = append(parts, b)
			}
		}
	}

	// trex：视频轨道
	vTrex, err := findTrex(videoMoov, videoTrackID)
	if err != nil {
		return nil, err
	}
	parts = append(parts, vTrex)

	// trex：音频轨道
	aTrex, err := findTrex(audioMoov, audioTrackID)
	if err != nil {
		return nil, err
	}
	parts = append(parts, aTrex)

	body := make([]byte, 0)
	for _, p := range parts {
		body = append(body, p...)
	}
	return mediamp4.Build("mvex", body), nil
}

// findTrex 在 moov 中取出 trex，并把轨道号改写为 trackID
func findTrex(moov []byte, trackID uint32) ([]byte, error) {
	mvex, ok := mediamp4.FindBox(moov, 8, int64(len(moov)), "mvex")
	if !ok {
		return nil, errors.New("moov 缺少 mvex 盒")
	}
	for _, b := range mediamp4.FindBoxes(moov, mvex.Payload, mvex.End(), "trex") {
		trex := mediamp4.Extract(moov, b)
		if len(trex) < 16 {
			continue
		}
		// trex 结构：size(4) type(4) version+flags(4) track_ID(4) ...
		binary.BigEndian.PutUint32(trex[12:16], trackID)
		return trex, nil
	}
	return nil, errors.New("mvex 中缺少 trex 盒")
}

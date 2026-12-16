package bilibili

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// mp4Box 表示一个 ISO BMFF box
type mp4Box struct {
	Type    string
	Offset  int64 // 在源数据中的起始偏移
	Header  int64 // box 头长度（8 或 16）
	Size    int64 // box 总长度
	Payload int64 // 内容起始偏移
}

// End 返回 box 的结束偏移（不含）
func (b mp4Box) End() int64 { return b.Offset + b.Size }

// parseBoxes 解析 [start, end) 区间内的 box 列表
func parseBoxes(data []byte, start, end int64) []mp4Box {
	var list []mp4Box
	pos := start
	for pos+8 <= end {
		size := int64(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		header := int64(8)
		if size == 1 {
			if pos+16 > end {
				break
			}
			size = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			header = 16
		} else if size == 0 {
			// box 延伸到数据末尾
			size = end - pos
		}
		if size < header || pos+size > end {
			break
		}
		list = append(list, mp4Box{
			Type:    typ,
			Offset:  pos,
			Header:  header,
			Size:    size,
			Payload: pos + header,
		})
		pos += size
	}
	return list
}

// findBox 在 [start, end) 内查找第一个指定类型的 box
func findBox(data []byte, start, end int64, typ string) (mp4Box, bool) {
	for _, b := range parseBoxes(data, start, end) {
		if b.Type == typ {
			return b, true
		}
	}
	return mp4Box{}, false
}

// extractBox 取出 box 的完整字节（含头部）
func extractBox(data []byte, b mp4Box) []byte {
	out := make([]byte, b.Size)
	copy(out, data[b.Offset:b.End()])
	return out
}

// streamHeader 描述一个 DASH 分流文件的头部结构
type streamHeader struct {
	// FTyp 文件类型盒（合并后的文件沿用视频的）
	FTyp []byte
	// Moov moov 盒的完整字节
	Moov []byte
	// FragStart 片段区起点（第一个 moof 的偏移）
	FragStart int64
	// TotalSize 远端文件总大小
	TotalSize int64
	// TrackID 分片（moof）里 tfhd 使用的轨道号。
	//
	// 播放器按 tfhd 的轨道号把样本归入对应轨道，因此合并 moov 时
	// 必须沿用这个值：两条流都是独立文件，轨道号各自从 1 开始，
	// 并不保证音频流用的是 2。
	TrackID uint32
}

// parseStreamHeader 解析 DASH 分流文件的头部。
//
// B 站的 DASH 分流是「分片 MP4」结构：
//
//	ftyp | moov(含 mvex) | sidx | moof+mdat | moof+mdat | ...
//
// moof 里的 tfhd 带 default-base-is-moof 标志，
// 样本偏移相对 moof 自身计算，因此把两条流的片段直接首尾相接时
// 不需要修正任何偏移——这是能低成本合并的关键。
func parseStreamHeader(data []byte, totalSize int64) (*streamHeader, error) {
	if len(data) < 8 {
		return nil, errors.New("数据过短，无法解析")
	}
	h := &streamHeader{TotalSize: totalSize}
	fragStart := int64(-1)
	for _, b := range parseBoxes(data, 0, int64(len(data))) {
		switch b.Type {
		case "ftyp":
			h.FTyp = extractBox(data, b)
		case "moov":
			h.Moov = extractBox(data, b)
		case "moof":
			if fragStart < 0 {
				fragStart = b.Offset
				h.TrackID = fragmentTrackID(data, b)
			}
		}
	}
	if h.Moov == nil {
		return nil, errors.New("未找到 moov 盒")
	}
	if fragStart < 0 {
		return nil, errors.New("未找到 moof 盒（非分片 MP4，无法合并）")
	}
	h.FragStart = fragStart
	return h, nil
}

// fragmentTrackID 读取 moof 中 traf/tfhd 使用的轨道号
func fragmentTrackID(data []byte, moof mp4Box) uint32 {
	for _, c := range parseBoxes(data, moof.Payload, moof.End()) {
		if c.Type != "traf" {
			continue
		}
		for _, d := range parseBoxes(data, c.Payload, c.End()) {
			if d.Type == "tfhd" && d.Payload+8 <= moof.End() {
				// tfhd 结构：version+flags(4) track_ID(4) ...
				return binary.BigEndian.Uint32(data[d.Payload+4 : d.Payload+8])
			}
		}
	}
	return 0
}

// mergeMoov 合并视频流与音频流的 moov。
//
// 合并结果包含两条轨道以及一个同时描述两条轨道的 mvex。
//
// 轨道号必须与分片数据里 tfhd 的轨道号一致：播放器按 tfhd 的轨道号
// 把样本归入对应轨道，一旦对不上，音频样本会被并进视频轨道——
// 表现为「没有声音」，同时视频轨的时间轴在音频起点处回退到 0。
// 两条流是彼此独立的文件，轨道号各自从 1 开始，并不保证音频用 2，
// 因此这里沿用各流真实的轨道号。
func mergeMoov(videoMoov, audioMoov []byte, videoTrackID, audioTrackID uint32) ([]byte, error) {
	if len(videoMoov) < 8 || len(audioMoov) < 8 {
		return nil, errors.New("moov 数据不完整")
	}
	if videoTrackID == 0 {
		videoTrackID = 1
	}
	if audioTrackID == 0 {
		audioTrackID = 2
	}

	vStart, vEnd := int64(8), int64(len(videoMoov))
	aStart, aEnd := int64(8), int64(len(audioMoov))

	mvhdBox, ok := findBox(videoMoov, vStart, vEnd, "mvhd")
	if !ok {
		return nil, errors.New("视频 moov 缺少 mvhd")
	}
	vTrakBox, ok := findBox(videoMoov, vStart, vEnd, "trak")
	if !ok {
		return nil, errors.New("视频 moov 缺少 trak")
	}
	aTrakBox, ok := findBox(audioMoov, aStart, aEnd, "trak")
	if !ok {
		return nil, errors.New("音频 moov 缺少 trak")
	}

	vTrak := extractBox(videoMoov, vTrakBox)
	if err := setTrakTrackID(vTrak, videoTrackID); err != nil {
		return nil, err
	}
	aTrak := extractBox(audioMoov, aTrakBox)
	if err := setTrakTrackID(aTrak, audioTrackID); err != nil {
		return nil, err
	}

	// mvhd：沿用视频的，next_track_ID 指向下一条可用轨道号
	mvhd := extractBox(videoMoov, mvhdBox)
	if len(mvhd) >= 8 {
		next := videoTrackID + 1
		if audioTrackID >= next {
			next = audioTrackID + 1
		}
		binary.BigEndian.PutUint32(mvhd[len(mvhd)-4:], next)
	}

	// 补齐时长：分片 MP4 里这些字段通常是 0，严格的解析器
	// （Windows 自带播放器走 Media Foundation）会因此判定轨道不可播放。
	//
	// 两条流的 mehd 各用自己的 movie timescale 表示，换算到合并后的
	// movie timescale 后写入；mdhd 用各自的 media timescale。
	movieTS := movieTimescale(videoMoov)
	videoDurRaw := fragmentDuration(videoMoov)
	videoDurMovie := videoDurRaw
	videoDurMedia := scaleDuration(videoDurRaw, movieTS, mediaTimescale(vTrak))

	audioTS := movieTimescale(audioMoov)
	audioDurRaw := fragmentDuration(audioMoov)
	audioDurMovie := scaleDuration(audioDurRaw, audioTS, movieTS)
	audioDurMedia := scaleDuration(audioDurRaw, audioTS, mediaTimescale(aTrak))

	if movieTS > 0 {
		if content := mvhd[mvhdBox.Header:]; len(content) >= 20 {
			setDuration(content, videoDurMovie)
		}
	}
	setTrakDuration(vTrak, videoDurMovie, videoDurMedia)
	setTrakDuration(aTrak, audioDurMovie, audioDurMedia)

	// mvex：mehd 取视频的，trex 需要同时描述两条轨道
	newMvex, err := buildMvex(videoMoov, audioMoov, videoTrackID, audioTrackID)
	if err != nil {
		return nil, err
	}

	body := make([]byte, 0, len(mvhd)+len(vTrak)+len(aTrak)+len(newMvex))
	body = append(body, mvhd...)
	body = append(body, vTrak...)
	body = append(body, aTrak...)
	body = append(body, newMvex...)

	out := make([]byte, 0, len(body)+8)
	out = append(out, make([]byte, 4)...)
	out = append(out, []byte("moov")...)
	out = append(out, body...)
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	return out, nil
}

// buildMvex 构造同时描述两条轨道的 mvex
func buildMvex(videoMoov, audioMoov []byte, videoTrackID, audioTrackID uint32) ([]byte, error) {
	var parts [][]byte

	// mehd：全局分片时长，沿用视频的
	if vMvex, ok := findBox(videoMoov, 8, int64(len(videoMoov)), "mvex"); ok {
		if mehd, ok := findBox(videoMoov, vMvex.Payload, vMvex.End(), "mehd"); ok {
			parts = append(parts, extractBox(videoMoov, mehd))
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
	out := make([]byte, 0, len(body)+8)
	out = append(out, make([]byte, 4)...)
	out = append(out, []byte("mvex")...)
	out = append(out, body...)
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	return out, nil
}

// findTrex 在 moov 中取出 trex，并把轨道号改写为 trackID
func findTrex(moov []byte, trackID uint32) ([]byte, error) {
	mvex, ok := findBox(moov, 8, int64(len(moov)), "mvex")
	if !ok {
		return nil, fmt.Errorf("moov 缺少 mvex 盒")
	}
	for _, b := range parseBoxes(moov, mvex.Payload, mvex.End()) {
		if b.Type != "trex" {
			continue
		}
		trex := extractBox(moov, b)
		if len(trex) < 16 {
			continue
		}
		// trex 结构：size(4) type(4) version+flags(4) track_ID(4) ...
		binary.BigEndian.PutUint32(trex[12:16], trackID)
		return trex, nil
	}
	return nil, fmt.Errorf("mvex 中缺少 trex 盒")
}

// setTrakTrackID 设置 trak 中 tkhd 的轨道号
func setTrakTrackID(trak []byte, trackID uint32) error {
	tkhd, ok := findBox(trak, 8, int64(len(trak)), "tkhd")
	if !ok {
		return errors.New("trak 缺少 tkhd 盒")
	}
	// tkhd 结构：size(4) type(4) version+flags(4) creation(4) modification(4) track_ID(4)
	off := tkhd.Payload + 12
	if off+4 > int64(len(trak)) {
		return errors.New("tkhd 数据不完整")
	}
	binary.BigEndian.PutUint32(trak[off:off+4], trackID)
	return nil
}

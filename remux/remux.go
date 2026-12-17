// Package remux 把两条渐进式 MP4 流（视频 + 音频）在本地合并成一个 MP4。
//
// 与 ffmpeg 的区别：这里只做「容器层」的搬运与改写，
// 不做任何转码，因此不需要 ffmpeg，也不需要重新编码。
//
// 渐进式 MP4 的结构是：
//
//	ftyp | moov | mdat
//
// 其中 moov 里的 stco/co64 记录了每个数据块（chunk）在文件里的绝对偏移。
// 合并两条流时，音视频的样本数据会被搬到新的位置，
// 因此必须重写 stco/co64 里的偏移量，否则播放器会读错数据。
//
// 最终文件布局：
//
//	[ftyp][合并后的 moov][视频 mdat][音频 mdat]
//
// 合并后的 moov 里包含两条轨道（视频轨 1、音频轨 2）。
package remux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"GDM/mediamp4"
)

// Layout 描述一条渐进式 MP4 流在远端文件里的布局
type Layout struct {
	// TotalSize 远端文件总大小
	TotalSize int64
	// Ftyp 文件类型盒的完整字节
	Ftyp []byte
	// Moov moov 盒的完整字节
	Moov []byte
	// MdatOffset mdat 盒在远端文件中的起始偏移
	MdatOffset int64
	// MdatSize mdat 盒的总长度（含盒头）
	MdatSize int64
	// MdatHeader mdat 盒头长度（8 或 16）
	MdatHeader int64
	// MdatPayload mdat 数据在远端文件中的起始偏移
	MdatPayload int64
}

// PayloadSize 返回 mdat 数据长度
func (l *Layout) PayloadSize() int64 { return l.MdatSize - l.MdatHeader }

// Result 合并结果
type Result struct {
	// Ftyp 文件类型盒（沿用视频流的）
	Ftyp []byte
	// Moov 合并后的 moov 盒
	Moov []byte
	// VideoPayloadStart 视频数据在最终文件中的起始偏移
	VideoPayloadStart int64
	// AudioPayloadStart 音频数据在最终文件中的起始偏移
	AudioPayloadStart int64
}

// Prefix 返回合并后的文件头（ftyp + moov）
func (r *Result) Prefix() []byte {
	out := make([]byte, 0, len(r.Ftyp)+len(r.Moov))
	out = append(out, r.Ftyp...)
	out = append(out, r.Moov...)
	return out
}

// Merge 合并视频流与音频流。
//
// dataOffset 是远端数据在最终文件中的起始偏移（也就是文件头长度）。
// 因为文件头里 moov 的大小又反过来依赖偏移量，
// 所以需要迭代求解，见 MergeAuto。
func Merge(video, audio *Layout, dataOffset int64) (*Result, error) {
	if video == nil || audio == nil {
		return nil, errors.New("缺少视频流或音频流")
	}
	if len(video.Moov) == 0 || len(audio.Moov) == 0 {
		return nil, errors.New("流数据不完整（缺少 moov）")
	}

	// 最终文件里：视频 mdat 紧跟文件头，音频 mdat 紧跟视频 mdat
	videoPayloadStart := dataOffset + video.MdatHeader
	audioPayloadStart := dataOffset + video.MdatSize + audio.MdatHeader

	vt, err := findTrack(video.Moov, "vide")
	if err != nil {
		return nil, fmt.Errorf("视频流: %w", err)
	}
	at, err := findTrack(audio.Moov, "soun")
	if err != nil {
		return nil, fmt.Errorf("音频流: %w", err)
	}

	vOffsets, err := shiftOffsets(vt.offsets, video, videoPayloadStart)
	if err != nil {
		return nil, fmt.Errorf("视频流: %w", err)
	}
	aOffsets, err := shiftOffsets(at.offsets, audio, audioPayloadStart)
	if err != nil {
		return nil, fmt.Errorf("音频流: %w", err)
	}

	// 偏移量超过 4GB 时必须改用 co64（64 位偏移盒）
	use64 := needs64(vOffsets) || needs64(aOffsets)

	vTrak, err := rebuildTrak(vt.trak, vOffsets, use64, 1)
	if err != nil {
		return nil, fmt.Errorf("视频流: %w", err)
	}
	aTrak, err := rebuildTrak(at.trak, aOffsets, use64, 2)
	if err != nil {
		return nil, fmt.Errorf("音频流: %w", err)
	}
	mvhd, err := buildMvhd(video.Moov, vt, at)
	if err != nil {
		return nil, err
	}

	body := make([]byte, 0, len(mvhd)+len(vTrak)+len(aTrak))
	body = append(body, mvhd...)
	body = append(body, vTrak...)
	body = append(body, aTrak...)

	return &Result{
		Ftyp:              video.Ftyp,
		Moov:              mediamp4.Build("moov", body),
		VideoPayloadStart: videoPayloadStart,
		AudioPayloadStart: audioPayloadStart,
	}, nil
}

// MergeAuto 自动迭代求出最终的文件头。
//
// 文件头长度取决于 moov 的大小，而 moov 里写着的偏移量又取决于文件头长度，
// 两者互相依赖。这里迭代到长度稳定为止（通常 2 轮内收敛）。
func MergeAuto(video, audio *Layout) (*Result, error) {
	offset := int64(0)
	var res *Result
	for i := 0; i < 8; i++ {
		r, err := Merge(video, audio, offset)
		if err != nil {
			return nil, err
		}
		res = r
		next := int64(len(r.Ftyp) + len(r.Moov))
		if next == offset {
			return res, nil
		}
		offset = next
	}
	return res, nil
}

// track 是一条轨道的关键信息
type track struct {
	trak      []byte
	trackID   uint32
	handler   string
	offsets   []uint64
	offsetTyp string // "stco" 或 "co64"
	timescale uint32
	duration  uint64
}

// findTrack 在 moov 里找出指定类型（"vide"/"soun"）的轨道
func findTrack(moov []byte, handler string) (*track, error) {
	for _, trakBox := range mediamp4.FindBoxes(moov, 8, int64(len(moov)), "trak") {
		trak := mediamp4.Extract(moov, trakBox)
		t, err := parseTrack(trak)
		if err != nil {
			continue
		}
		if t.handler == handler {
			return t, nil
		}
	}
	return nil, fmt.Errorf("没有找到 %s 轨道", handler)
}

// parseTrack 解析一条轨道
func parseTrack(trak []byte) (*track, error) {
	t := &track{trak: trak}
	tkhd, ok := mediamp4.FindBox(trak, 8, int64(len(trak)), "tkhd")
	if !ok {
		return nil, errors.New("trak 缺少 tkhd")
	}
	t.trackID = readTrackID(mediamp4.Extract(trak, tkhd))

	mdia, ok := mediamp4.FindBox(trak, 8, int64(len(trak)), "mdia")
	if !ok {
		return nil, errors.New("trak 缺少 mdia")
	}
	mdiaBytes := mediamp4.Extract(trak, mdia)

	hdlr, ok := mediamp4.FindBox(mdiaBytes, 8, int64(len(mdiaBytes)), "hdlr")
	if !ok {
		return nil, errors.New("mdia 缺少 hdlr")
	}
	hdlrBytes := mediamp4.Extract(mdiaBytes, hdlr)
	if len(hdlrBytes) < 20 {
		return nil, errors.New("hdlr 数据不完整")
	}
	// hdlr 盒体：version+flags(4) pre_defined(4) handler_type(4) reserved(12) name
	// 盒头占前 8 字节，因此 handler_type 位于 [16:20]
	t.handler = string(hdlrBytes[16:20])

	mdhd, ok := mediamp4.FindBox(mdiaBytes, 8, int64(len(mdiaBytes)), "mdhd")
	if !ok {
		return nil, errors.New("mdia 缺少 mdhd")
	}
	tf, err := parseTimeFields(mediamp4.Extract(mdiaBytes, mdhd))
	if err != nil {
		return nil, err
	}
	t.timescale = tf.timescale
	t.duration = tf.duration

	minf, ok := mediamp4.FindBox(mdiaBytes, 8, int64(len(mdiaBytes)), "minf")
	if !ok {
		return nil, errors.New("mdia 缺少 minf")
	}
	minfBytes := mediamp4.Extract(mdiaBytes, minf)
	stbl, ok := mediamp4.FindBox(minfBytes, 8, int64(len(minfBytes)), "stbl")
	if !ok {
		return nil, errors.New("minf 缺少 stbl")
	}
	stblBytes := mediamp4.Extract(minfBytes, stbl)

	if box, ok := mediamp4.FindBox(stblBytes, 8, int64(len(stblBytes)), "stco"); ok {
		t.offsetTyp = "stco"
		t.offsets = readStco(mediamp4.Extract(stblBytes, box))
		return t, nil
	}
	if box, ok := mediamp4.FindBox(stblBytes, 8, int64(len(stblBytes)), "co64"); ok {
		t.offsetTyp = "co64"
		t.offsets = readCo64(mediamp4.Extract(stblBytes, box))
		return t, nil
	}
	return nil, errors.New("stbl 缺少 stco/co64")
}

// readTrackID 读取 tkhd 里的轨道号
func readTrackID(tkhd []byte) uint32 {
	if len(tkhd) < 8 {
		return 0
	}
	p := 8 // 盒头
	version := tkhd[p]
	if version == 1 {
		if len(tkhd) < p+24 {
			return 0
		}
		return binary.BigEndian.Uint32(tkhd[p+20 : p+24])
	}
	if len(tkhd) < p+16 {
		return 0
	}
	return binary.BigEndian.Uint32(tkhd[p+12 : p+16])
}

// readStco 读取 32 位 chunk 偏移
func readStco(box []byte) []uint64 {
	if len(box) < 16 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(box[12:16]))
	out := make([]uint64, 0, count)
	for i := 0; i < count; i++ {
		off := 16 + i*4
		if off+4 > len(box) {
			break
		}
		out = append(out, uint64(binary.BigEndian.Uint32(box[off:off+4])))
	}
	return out
}

// readCo64 读取 64 位 chunk 偏移
func readCo64(box []byte) []uint64 {
	if len(box) < 16 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(box[12:16]))
	out := make([]uint64, 0, count)
	for i := 0; i < count; i++ {
		off := 16 + i*8
		if off+8 > len(box) {
			break
		}
		out = append(out, binary.BigEndian.Uint64(box[off:off+8]))
	}
	return out
}

// shiftOffsets 把样本偏移从原文件位置换算到合并后文件的位置
func shiftOffsets(offsets []uint64, l *Layout, newBase int64) ([]uint64, error) {
	if len(offsets) == 0 {
		return nil, errors.New("没有 chunk 偏移")
	}
	end := l.MdatPayload + l.PayloadSize()
	out := make([]uint64, 0, len(offsets))
	for _, o := range offsets {
		if int64(o) < l.MdatPayload || int64(o) >= end {
			return nil, fmt.Errorf("样本偏移 %d 不在 mdat 数据区内", o)
		}
		out = append(out, uint64(newBase+int64(o)-l.MdatPayload))
	}
	return out, nil
}

// needs64 判断偏移量是否超出 32 位
func needs64(offsets []uint64) bool {
	for _, o := range offsets {
		if o > math.MaxUint32 {
			return true
		}
	}
	return false
}

// buildChunkOffsets 构造 stco 或 co64 盒
func buildChunkOffsets(offsets []uint64, use64 bool) []byte {
	typ := "stco"
	entry := 4
	if use64 {
		typ = "co64"
		entry = 8
	}
	body := make([]byte, 8+len(offsets)*entry)
	binary.BigEndian.PutUint32(body[4:8], uint32(len(offsets)))
	for i, o := range offsets {
		off := 8 + i*entry
		if use64 {
			binary.BigEndian.PutUint64(body[off:off+8], o)
		} else {
			binary.BigEndian.PutUint32(body[off:off+4], uint32(o))
		}
	}
	return mediamp4.Build(typ, body)
}

// rebuildTrak 重建轨道：替换 chunk 偏移盒并设置轨道号
func rebuildTrak(trak []byte, offsets []uint64, use64 bool, trackID uint32) ([]byte, error) {
	mdiaBox, ok := mediamp4.FindBox(trak, 8, int64(len(trak)), "mdia")
	if !ok {
		return nil, errors.New("trak 缺少 mdia")
	}
	mdia := mediamp4.Extract(trak, mdiaBox)

	minfBox, ok := mediamp4.FindBox(mdia, 8, int64(len(mdia)), "minf")
	if !ok {
		return nil, errors.New("mdia 缺少 minf")
	}
	minf := mediamp4.Extract(mdia, minfBox)

	stblBox, ok := mediamp4.FindBox(minf, 8, int64(len(minf)), "stbl")
	if !ok {
		return nil, errors.New("minf 缺少 stbl")
	}
	stbl := mediamp4.Extract(minf, stblBox)

	// 新的 chunk 偏移盒要放到 stco/co64 原来的位置上
	newChunk := buildChunkOffsets(offsets, use64)
	kids := mediamp4.Children(stbl)
	newKids := make([][]byte, 0, len(kids)+1)
	inserted := false
	for _, k := range kids {
		switch mediamp4.TypeOf(k) {
		case "stco", "co64":
			if !inserted {
				newKids = append(newKids, newChunk)
				inserted = true
			}
			continue
		}
		newKids = append(newKids, k)
	}
	if !inserted {
		newKids = append(newKids, newChunk)
	}
	newStbl := mediamp4.SetChildren(stbl, newKids)
	newMinf := mediamp4.ReplaceChild(minf, "stbl", newStbl)
	newMdia := mediamp4.ReplaceChild(mdia, "minf", newMinf)
	newTrak := mediamp4.ReplaceChild(trak, "mdia", newMdia)
	return setTrakTrackID(newTrak, trackID), nil
}

// setTrakTrackID 改写 tkhd 里的轨道号
func setTrakTrackID(trak []byte, trackID uint32) []byte {
	tkhdBox, ok := mediamp4.FindBox(trak, 8, int64(len(trak)), "tkhd")
	if !ok {
		return trak
	}
	tkhd := mediamp4.Extract(trak, tkhdBox)
	if len(tkhd) < 8 {
		return trak
	}
	p := 8
	version := tkhd[p]
	var off int
	switch version {
	case 1:
		if len(tkhd) < p+24 {
			return trak
		}
		off = p + 20
	default:
		if len(tkhd) < p+16 {
			return trak
		}
		off = p + 12
	}
	binary.BigEndian.PutUint32(tkhd[off:off+4], trackID)
	return mediamp4.ReplaceChild(trak, "tkhd", tkhd)
}

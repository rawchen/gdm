package bilibili

import "encoding/binary"

// 本文件处理合并 moov 时的时长字段。
//
// B 站的 DASH 流是分片 MP4：mvhd / tkhd / mdhd 的 duration 字段都是 0，
// 时长由 mvex 里的 mehd 与各分片的 tfdt 表达。这对 ffmpeg、PotPlayer 这类
// 支持分片 MP4 的播放器没问题，但 Windows 自带播放器走 Media Foundation，
// 遇到时长为 0 的轨道容易直接判定为不可播放。
//
// 合并时把时长补齐（mvhd / tkhd 用 movie timescale，mdhd 用各自的
// media timescale），既不影响分片 MP4 的语义，也能兼容更严格的解析器。

// boxVersion 返回 full box 的版本号
func boxVersion(data []byte, payload int64) byte {
	if payload < 0 || payload >= int64(len(data)) {
		return 0
	}
	return data[payload]
}

// movieTimescale 读取 moov 中 mvhd 的 timescale
func movieTimescale(moov []byte) uint32 {
	mvhd, ok := findBox(moov, 8, int64(len(moov)), "mvhd")
	if !ok {
		return 0
	}
	p := mvhd.Payload
	if boxVersion(moov, p) == 1 {
		// version+flags(4) creation(8) modification(8) timescale(4)
		if p+24 > int64(len(moov)) {
			return 0
		}
		return binary.BigEndian.Uint32(moov[p+20 : p+24])
	}
	// version+flags(4) creation(4) modification(4) timescale(4)
	if p+16 > int64(len(moov)) {
		return 0
	}
	return binary.BigEndian.Uint32(moov[p+12 : p+16])
}

// mediaTimescale 读取 trak 中 mdhd 的 timescale
func mediaTimescale(trak []byte) uint32 {
	mdia, ok := findBox(trak, 8, int64(len(trak)), "mdia")
	if !ok {
		return 0
	}
	mdhd, ok := findBox(trak, mdia.Payload, mdia.End(), "mdhd")
	if !ok {
		return 0
	}
	p := mdhd.Payload
	if boxVersion(trak, p) == 1 {
		if p+28 > int64(len(trak)) {
			return 0
		}
		return binary.BigEndian.Uint32(trak[p+24 : p+28])
	}
	if p+16 > int64(len(trak)) {
		return 0
	}
	return binary.BigEndian.Uint32(trak[p+12 : p+16])
}

// fragmentDuration 读取 moov 中 mehd 的分片总时长（单位为该 moov 的 movie timescale）
func fragmentDuration(moov []byte) uint64 {
	mvex, ok := findBox(moov, 8, int64(len(moov)), "mvex")
	if !ok {
		return 0
	}
	mehd, ok := findBox(moov, mvex.Payload, mvex.End(), "mehd")
	if !ok {
		return 0
	}
	p := mehd.Payload
	if boxVersion(moov, p) == 1 {
		if p+12 > int64(len(moov)) {
			return 0
		}
		return binary.BigEndian.Uint64(moov[p+4 : p+12])
	}
	if p+8 > int64(len(moov)) {
		return 0
	}
	return uint64(binary.BigEndian.Uint32(moov[p+4 : p+8]))
}

// durationOffset 返回 duration 字段在 box 内容中的偏移与长度。
//
// 盒子本身从 payload 开始算：full box 的 version+flags 占 4 字节。
func durationOffset(payload int64, version byte) (int64, int) {
	if version == 1 {
		// creation(8) modification(8) timescale(4) → duration(8)
		return payload + 28, 8
	}
	// creation(4) modification(4) timescale(4) → duration(4)
	return payload + 16, 4
}

// setDuration 写入 full box 的 duration 字段。
//
// box 是从 payload 开始的内容切片（不含 box 头）。
func setDuration(content []byte, dur uint64) bool {
	if len(content) < 20 {
		return false
	}
	version := content[0]
	off, size := durationOffset(0, version)
	if off+int64(size) > int64(len(content)) {
		return false
	}
	if size == 4 {
		if dur > 0xFFFFFFFF {
			return false
		}
		binary.BigEndian.PutUint32(content[off:off+4], uint32(dur))
		return true
	}
	binary.BigEndian.PutUint64(content[off:off+8], dur)
	return true
}

// trakDurationOffset 返回 trak 中 tkhd 的 duration 字段偏移
func trakDurationOffset(content []byte) (int64, int, bool) {
	if len(content) < 8 {
		return 0, 0, false
	}
	version := content[0]
	// tkhd 的字段布局与 mvhd 相同，但 track_ID / reserved 插在 timescale 之前
	if version == 1 {
		// creation(8) modification(8) track_ID(4) reserved(4) → duration(8)
		return 28, 8, true
	}
	// creation(4) modification(4) track_ID(4) reserved(4) → duration(4)
	return 20, 4, true
}

// setTrakDuration 写入 trak 中 tkhd 与 mdhd 的 duration。
//
// movieDur 为 movie timescale 下的时长（tkhd 用），
// mediaDur 为该轨道 media timescale 下的时长（mdhd 用）。
func setTrakDuration(trak []byte, movieDur, mediaDur uint64) {
	// tkhd
	if tkhd, ok := findBox(trak, 8, int64(len(trak)), "tkhd"); ok {
		content := trak[tkhd.Payload:]
		off, size, ok := trakDurationOffset(content)
		if ok && off+int64(size) <= int64(len(content)) {
			if size == 4 && movieDur <= 0xFFFFFFFF {
				binary.BigEndian.PutUint32(content[off:off+4], uint32(movieDur))
			} else if size == 8 {
				binary.BigEndian.PutUint64(content[off:off+8], movieDur)
			}
		}
	}
	// mdhd
	if mdia, ok := findBox(trak, 8, int64(len(trak)), "mdia"); ok {
		if mdhd, ok := findBox(trak, mdia.Payload, mdia.End(), "mdhd"); ok {
			content := trak[mdhd.Payload:]
			off, size := durationOffset(0, content[0])
			if off+int64(size) <= int64(len(content)) {
				if size == 4 && mediaDur <= 0xFFFFFFFF {
					binary.BigEndian.PutUint32(content[off:off+4], uint32(mediaDur))
				} else if size == 8 {
					binary.BigEndian.PutUint64(content[off:off+8], mediaDur)
				}
			}
		}
	}
}

// scaleDuration 在两个 timescale 之间换算时长
func scaleDuration(dur uint64, from, to uint32) uint64 {
	if dur == 0 || from == 0 || to == 0 {
		return 0
	}
	return dur * uint64(to) / uint64(from)
}

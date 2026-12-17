package mediamp4

import "encoding/binary"

// 本文件提供 moov / trak 里时长与轨道号字段的读写。
//
// 分片 MP4（fMP4）的 mvhd / tkhd / mdhd 时长字段通常是 0，
// 时长由 mvex 里的 mehd 与各分片的 tfdt 表达。这对 ffmpeg、
// PotPlayer 这类支持分片 MP4 的播放器没问题，但 Windows 自带播放器
// 走 Media Foundation，遇到时长为 0 的轨道容易直接判定为不可播放，
// 因此合并时会把时长补齐。

// BoxVersion 返回 full box 的版本号
func BoxVersion(data []byte, payload int64) byte {
	if payload < 0 || payload >= int64(len(data)) {
		return 0
	}
	return data[payload]
}

// MovieTimescale 读取 moov 中 mvhd 的 timescale
func MovieTimescale(moov []byte) uint32 {
	mvhd, ok := FindBox(moov, 8, int64(len(moov)), "mvhd")
	if !ok {
		return 0
	}
	p := mvhd.Payload
	if BoxVersion(moov, p) == 1 {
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

// MediaTimescale 读取 trak 中 mdhd 的 timescale
func MediaTimescale(trak []byte) uint32 {
	mdia, ok := FindBox(trak, 8, int64(len(trak)), "mdia")
	if !ok {
		return 0
	}
	mdhd, ok := FindBox(trak, mdia.Payload, mdia.End(), "mdhd")
	if !ok {
		return 0
	}
	p := mdhd.Payload
	if BoxVersion(trak, p) == 1 {
		// version+flags(4) creation(8) modification(8) timescale(4)
		if p+24 > int64(len(trak)) {
			return 0
		}
		return binary.BigEndian.Uint32(trak[p+20 : p+24])
	}
	// version+flags(4) creation(4) modification(4) timescale(4)
	if p+16 > int64(len(trak)) {
		return 0
	}
	return binary.BigEndian.Uint32(trak[p+12 : p+16])
}

// FragmentDuration 读取 moov 中 mehd 的分片总时长（单位为该 moov 的 movie timescale）
func FragmentDuration(moov []byte) uint64 {
	mvex, ok := FindBox(moov, 8, int64(len(moov)), "mvex")
	if !ok {
		return 0
	}
	mehd, ok := FindBox(moov, mvex.Payload, mvex.End(), "mehd")
	if !ok {
		return 0
	}
	p := mehd.Payload
	if BoxVersion(moov, p) == 1 {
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
		// version+flags(4) creation(8) modification(8) timescale(4) → duration(8)
		return payload + 24, 8
	}
	// version+flags(4) creation(4) modification(4) timescale(4) → duration(4)
	return payload + 16, 4
}

// SetDuration 写入 full box 的 duration 字段。
//
// box 是从 payload 开始的内容切片（不含 box 头）。
func SetDuration(content []byte, dur uint64) bool {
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

// SetTrakDuration 写入 trak 中 tkhd 与 mdhd 的 duration。
//
// movieDur 为 movie timescale 下的时长（tkhd 用），
// mediaDur 为该轨道 media timescale 下的时长（mdhd 用）。
func SetTrakDuration(trak []byte, movieDur, mediaDur uint64) {
	// tkhd
	if tkhd, ok := FindBox(trak, 8, int64(len(trak)), "tkhd"); ok {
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
	if mdia, ok := FindBox(trak, 8, int64(len(trak)), "mdia"); ok {
		if mdhd, ok := FindBox(trak, mdia.Payload, mdia.End(), "mdhd"); ok {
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

// ScaleDuration 在两个 timescale 之间换算时长
func ScaleDuration(dur uint64, from, to uint32) uint64 {
	if dur == 0 || from == 0 || to == 0 {
		return 0
	}
	return dur * uint64(to) / uint64(from)
}

// SetTrakTrackID 改写 trak 中 tkhd 的轨道号
func SetTrakTrackID(trak []byte, trackID uint32) error {
	tkhd, ok := FindBox(trak, 8, int64(len(trak)), "tkhd")
	if !ok {
		return errNoTkhd
	}
	// tkhd 结构：version+flags(4) creation modification track_ID(4)
	var off int64
	if BoxVersion(trak, tkhd.Payload) == 1 {
		// creation(8) modification(8) → track_ID 在第 20 字节
		off = tkhd.Payload + 20
	} else {
		// creation(4) modification(4) → track_ID 在第 12 字节
		off = tkhd.Payload + 12
	}
	if off+4 > int64(len(trak)) {
		return errNoTkhd
	}
	binary.BigEndian.PutUint32(trak[off:off+4], trackID)
	return nil
}

// errNoTkhd 表示 trak 里缺少 tkhd 盒
var errNoTkhd = errBox("trak 缺少 tkhd 盒")

// errBox 是一个简单的错误类型
type errBox string

func (e errBox) Error() string { return string(e) }

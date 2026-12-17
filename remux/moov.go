package remux

import (
	"encoding/binary"
	"errors"

	"GDM/mediamp4"
)

// timeFields 是 mdhd / mvhd 里的时间字段
type timeFields struct {
	version   byte
	timescale uint32
	duration  uint64
}

// parseTimeFields 解析 mdhd 或 mvhd 的时间字段。
//
// 两种盒的布局一致：version+flags(4)、creation、modification、timescale、duration。
// version 0 时 creation/modification/duration 各 4 字节，version 1 时为 8 字节。
func parseTimeFields(box []byte) (timeFields, error) {
	var tf timeFields
	if len(box) < 8 {
		return tf, errors.New("盒数据不完整")
	}
	p := 8 // 盒头
	if len(box) < p+4 {
		return tf, errors.New("盒数据不完整")
	}
	tf.version = box[p]
	switch tf.version {
	case 1:
		if len(box) < p+32 {
			return tf, errors.New("盒数据不完整")
		}
		tf.timescale = binary.BigEndian.Uint32(box[p+20 : p+24])
		tf.duration = binary.BigEndian.Uint64(box[p+24 : p+32])
	default:
		if len(box) < p+20 {
			return tf, errors.New("盒数据不完整")
		}
		tf.timescale = binary.BigEndian.Uint32(box[p+12 : p+16])
		tf.duration = uint64(binary.BigEndian.Uint32(box[p+16 : p+20]))
	}
	return tf, nil
}

// setDuration 改写 mdhd / mvhd 里的时长
func setDuration(box []byte, dur uint64) {
	if len(box) < 8 {
		return
	}
	p := 8
	if box[p] == 1 {
		if len(box) < p+32 {
			return
		}
		binary.BigEndian.PutUint64(box[p+24:p+32], dur)
		return
	}
	if len(box) < p+20 {
		return
	}
	binary.BigEndian.PutUint32(box[p+16:p+20], uint32(dur))
}

// scaleDuration 把时长从一个时间基换算到另一个
func scaleDuration(dur uint64, from, to uint32) uint64 {
	if from == 0 || to == 0 || from == to {
		return dur
	}
	return dur * uint64(to) / uint64(from)
}

// buildMvhd 构造合并后的 mvhd。
//
// 沿用视频流的 mvhd（矩阵、速率等全局信息），把时长改成两条轨道的较大值，
// 并把 next_track_ID 指向下一条可用轨道号。
func buildMvhd(videoMoov []byte, vt, at *track) ([]byte, error) {
	mvhdBox, ok := mediamp4.FindBox(videoMoov, 8, int64(len(videoMoov)), "mvhd")
	if !ok {
		return nil, errors.New("moov 缺少 mvhd")
	}
	mvhd := mediamp4.Extract(videoMoov, mvhdBox)
	mf, err := parseTimeFields(mvhd)
	if err != nil {
		return nil, err
	}
	movieTS := mf.timescale

	videoDur := scaleDuration(vt.duration, vt.timescale, movieTS)
	audioDur := scaleDuration(at.duration, at.timescale, movieTS)
	dur := videoDur
	if audioDur > dur {
		dur = audioDur
	}
	setDuration(mvhd, dur)

	// next_track_ID 固定在盒尾
	if len(mvhd) >= 4 {
		binary.BigEndian.PutUint32(mvhd[len(mvhd)-4:], 3)
	}
	return mvhd, nil
}

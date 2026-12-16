package bilibili

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"GDM/models"
)

// FragmentFix 描述合并后需要修正的分片信息。
//
// B 站的 DASH 音视频是两条彼此独立的流，轨道号各自从 1 开始。
// 当两条流的轨道号相同时，合并进同一个 moov 就必须给其中一条换一个号，
// 而分片数据（moof）在远端，下载时无法逐字节改写，
// 只能在文件下载完成后于本地修正。
type FragmentFix struct {
	// AudioTrackID 合并后 moov 中音频轨道使用的轨道号
	AudioTrackID uint32 `json:"audioTrackId"`
	// AudioPartIndex 音频流在 Parts 中的下标
	AudioPartIndex int `json:"audioPartIndex"`
}

// ApplyFragmentFix 修正已下载完成的合并文件里的分片轨道号。
//
// 分片数据来自远端，轨道号写在每个 moof 的 traf/tfhd 里，
// 而合并后的 moov 只能声明一条音频轨道。两者不一致时播放器会把
// 音频样本并进视频轨道：听不到声音，且视频轨的时间轴在音频起点处
// 回退到 0（播放时表现为跳回开头重新播放）。
//
// 这里把音频分片的轨道号改成 moov 里声明的值，并把分片序号
// 接到视频分片之后，保证整个文件的分片序号连续递增。
func ApplyFragmentFix(path string, parts []models.FilePart, fix FragmentFix) error {
	if fix.AudioPartIndex <= 0 || fix.AudioPartIndex >= len(parts) {
		return errors.New("音频分片下标无效")
	}
	if fix.AudioTrackID == 0 {
		return errors.New("音频轨道号无效")
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	// 音频段之前的那一段（视频）的最后一个分片序号，
	// 音频分片从它的下一个开始，保证全文件分片序号连续。
	seq := uint32(0)
	prev := parts[fix.AudioPartIndex-1]
	if prev.Size > 0 {
		last, err := lastFragmentSequence(f, prev.FileStart, prev.Size)
		if err != nil {
			return err
		}
		seq = last
	}

	audio := parts[fix.AudioPartIndex]
	if audio.Size <= 0 {
		return errors.New("音频分片大小无效")
	}
	if _, err := patchFragmentRange(f, audio.FileStart, audio.Size, fix.AudioTrackID, seq+1); err != nil {
		return err
	}
	return nil
}

// lastFragmentSequence 返回区间内最后一个 moof 的分片序号；
// 没有分片时返回 0。
func lastFragmentSequence(f *os.File, start, size int64) (uint32, error) {
	var last uint32
	err := scanFragments(f, start, size, nil, func(moof []byte) uint32 {
		last = fragmentSequence(moof)
		return 0
	})
	return last, err
}

// patchFragmentRange 改写区间内所有 moof 的轨道号与分片序号。
//
// 返回改写后下一个可用的分片序号。
func patchFragmentRange(f *os.File, start, size int64, trackID uint32, seq uint32) (uint32, error) {
	next := seq
	err := scanFragments(f, start, size, func(moof []byte) []byte {
		changed := false
		if s := fragmentSequence(moof); s != 0 {
			// mfhd 结构：version+flags(4) sequence_number(4)
			if off, ok := findChildOffset(moof, "mfhd"); ok && off+8 <= int64(len(moof)) {
				binary.BigEndian.PutUint32(moof[off+4:off+8], next)
				changed = true
			}
		}
		if off, ok := findTrafTrackIDOffset(moof); ok && off+8 <= int64(len(moof)) {
			binary.BigEndian.PutUint32(moof[off+4:off+8], trackID)
			changed = true
		}
		next++
		if !changed {
			return nil
		}
		return moof
	}, nil)
	return next, err
}

// scanFragments 顺序扫描区间内的顶层 box。
//
// rewrite 非 nil 时，对每个 moof 调用 rewrite 得到新的字节；
// 返回非 nil 则写回文件。onMoof 非 nil 时用于读取分片信息（此时不写回）。
func scanFragments(f *os.File, start, size int64, rewrite func([]byte) []byte, onMoof func([]byte) uint32) error {
	if start < 0 || size <= 0 {
		return errors.New("分片区间无效")
	}
	end := start + size
	pos := start
	header := make([]byte, 16)

	for pos+8 <= end {
		if _, err := f.ReadAt(header[:8], pos); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		boxSize := int64(binary.BigEndian.Uint32(header[:4]))
		typ := string(header[4:8])
		hdrLen := int64(8)
		switch boxSize {
		case 1:
			if _, err := f.ReadAt(header[:16], pos); err != nil {
				return err
			}
			boxSize = int64(binary.BigEndian.Uint64(header[8:16]))
			hdrLen = 16
		case 0:
			// 延伸到区间末尾
			boxSize = end - pos
		}
		if boxSize < hdrLen || pos+boxSize > end {
			// 结构异常，停止扫描，避免越界
			break
		}

		if typ == "moof" {
			buf := make([]byte, boxSize)
			if _, err := f.ReadAt(buf, pos); err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if onMoof != nil {
				onMoof(buf)
			}
			if rewrite != nil {
				if out := rewrite(buf); out != nil {
					if _, err := f.WriteAt(out, pos); err != nil {
						return err
					}
				}
			}
		}
		pos += boxSize
	}
	return nil
}

// fragmentSequence 读取 moof 里 mfhd 的分片序号
func fragmentSequence(moof []byte) uint32 {
	off, ok := findChildOffset(moof, "mfhd")
	if !ok || off+8 > int64(len(moof)) {
		return 0
	}
	return binary.BigEndian.Uint32(moof[off+4 : off+8])
}

// findChildOffset 查找 moof 直接子盒中指定类型的 payload 偏移
func findChildOffset(moof []byte, typ string) (int64, bool) {
	for _, b := range parseBoxes(moof, 8, int64(len(moof))) {
		if b.Type == typ {
			return b.Payload, true
		}
	}
	return 0, false
}

// findTrafTrackIDOffset 查找 moof 中 traf/tfhd 的轨道号字段偏移
func findTrafTrackIDOffset(moof []byte) (int64, bool) {
	for _, b := range parseBoxes(moof, 8, int64(len(moof))) {
		if b.Type != "traf" {
			continue
		}
		for _, c := range parseBoxes(moof, b.Payload, b.End()) {
			if c.Type == "tfhd" {
				return c.Payload, true
			}
		}
	}
	return 0, false
}

// DescribeFragmentFix 便于排查问题的调试信息
func DescribeFragmentFix(parts []models.FilePart, fix FragmentFix) string {
	return fmt.Sprintf("音频轨道号=%d 音频分片下标=%d 分片数=%d",
		fix.AudioTrackID, fix.AudioPartIndex, len(parts))
}

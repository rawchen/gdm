package mp4frag

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"GDM/mediamp4"
	"GDM/models"
)

// Fix 描述合并完成后需要在本地修正的分片信息。
//
// 音视频是两条彼此独立的分片流：轨道号各自从 1 开始，
// 分片序号也各自从 1 开始。合并进同一个 moov 之后，
// 轨道号必须与 moov 里声明的一致，分片序号也要在整个文件里连续递增，
// 否则播放器会把音频样本并进视频轨道（听不到声音，
// 且视频轨时间轴在音频起点处回退到 0，表现为跳回开头重播）。
type Fix struct {
	// VideoPartIndex 视频流在 Parts 中的下标
	VideoPartIndex int `json:"videoPartIndex"`
	// AudioPartIndex 音频流在 Parts 中的下标
	AudioPartIndex int `json:"audioPartIndex"`
	// VideoTrackID 合并后 moov 里视频轨道的轨道号
	VideoTrackID uint32 `json:"videoTrackId"`
	// AudioTrackID 合并后 moov 里音频轨道的轨道号
	AudioTrackID uint32 `json:"audioTrackId"`
}

// ApplyFix 修正已下载完成的合并文件里的分片信息。
//
// 分片数据来自远端，轨道号与分片序号写在每个 moof 里，
// 只能在文件下载完成后于本地改写。
func ApplyFix(path string, parts []models.FilePart, fix Fix) error {
	if fix.VideoPartIndex < 0 || fix.VideoPartIndex >= len(parts) {
		return errors.New("视频分片下标无效")
	}
	if fix.AudioPartIndex < 0 || fix.AudioPartIndex >= len(parts) {
		return errors.New("音频分片下标无效")
	}
	if fix.VideoTrackID == 0 || fix.AudioTrackID == 0 {
		return errors.New("轨道号无效")
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	seq := uint32(1)
	// 先视频后音频，保证整个文件的分片序号连续递增
	seq, err = patchRegion(f, parts[fix.VideoPartIndex], fix.VideoTrackID, seq)
	if err != nil {
		return fmt.Errorf("视频分片: %w", err)
	}
	if _, err := patchRegion(f, parts[fix.AudioPartIndex], fix.AudioTrackID, seq); err != nil {
		return fmt.Errorf("音频分片: %w", err)
	}
	return nil
}

// patchRegion 修正一个分片区里所有 moof 的轨道号、分片序号与基准偏移。
//
// 返回改写后下一个可用的分片序号。
func patchRegion(f *os.File, part models.FilePart, trackID uint32, seq uint32) (uint32, error) {
	if part.Size <= 0 {
		return seq, errors.New("分片大小无效")
	}
	start := part.FileStart
	end := start + part.Size
	// 整段数据在远端文件里的位置与在目标文件里的位置差了多少。
	// 片段被搬到新位置后，分片里写死的基准偏移要同步平移。
	delta := part.FileStart - part.RemoteStart

	pos := start
	header := make([]byte, 16)
	for pos+8 <= end {
		if _, err := f.ReadAt(header[:8], pos); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return seq, err
		}
		boxSize := int64(binary.BigEndian.Uint32(header[:4]))
		typ := string(header[4:8])
		hdrLen := int64(8)
		switch boxSize {
		case 1:
			if _, err := f.ReadAt(header[:16], pos); err != nil {
				return seq, err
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
				return seq, err
			}
			if out := patchMoof(buf, trackID, seq, delta); out != nil {
				if _, err := f.WriteAt(out, pos); err != nil {
					return seq, err
				}
			}
			seq++
		}
		pos += boxSize
	}
	return seq, nil
}

// patchMoof 改写一个 moof 的轨道号、分片序号与基准偏移
func patchMoof(moof []byte, trackID uint32, seq uint32, delta int64) []byte {
	changed := false

	// mfhd：分片序号
	if off, ok := childPayload(moof, "mfhd"); ok && off+8 <= int64(len(moof)) {
		binary.BigEndian.PutUint32(moof[off+4:off+8], seq)
		changed = true
	}

	// traf/tfhd：轨道号与基准偏移
	for _, traf := range mediamp4.ScanBoxes(moof, 8, int64(len(moof))) {
		if traf.Type != "traf" {
			continue
		}
		for _, tfhd := range mediamp4.ScanBoxes(moof, traf.Payload, traf.End()) {
			if tfhd.Type != "tfhd" || tfhd.Payload+8 > int64(len(moof)) {
				continue
			}
			p := tfhd.Payload
			binary.BigEndian.PutUint32(moof[p+4:p+8], trackID)
			changed = true
			flags := binary.BigEndian.Uint32(moof[p:p+4]) & 0x00FFFFFF
			if flags&FlagBaseDataOffset != 0 {
				// base_data_offset 在 track_ID 之后，占 8 字节
				off := p + 8
				if off+8 <= int64(len(moof)) {
					base := binary.BigEndian.Uint64(moof[off : off+8])
					if base != 0 {
						binary.BigEndian.PutUint64(moof[off:off+8], uint64(int64(base)+delta))
					}
				}
			}
		}
	}

	if !changed {
		return nil
	}
	return moof
}

// childPayload 查找 moof 直接子盒中指定类型的 payload 偏移
func childPayload(moof []byte, typ string) (int64, bool) {
	for _, b := range mediamp4.ScanBoxes(moof, 8, int64(len(moof))) {
		if b.Type == typ {
			return b.Payload, true
		}
	}
	return 0, false
}

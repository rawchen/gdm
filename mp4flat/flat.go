// Package mp4flat 把分片 MP4（fMP4）摊平成通用播放器支持的渐进式 MP4。
//
// 分片 MP4 的结构是 ftyp | moov(含 mvex) | moof+mdat | …，
// 每个样本由分片自带的 tfhd/tfdt/trun 描述。Windows 自带播放器
// 走 Media Foundation，其 MP4 解析器只认 moov 里的 stbl 表，
// 遇到 moof 会直接判定为不可播放。
//
// 这里在下载完成后解析两条流的分片，得到完整样本表，再按时间交织
// 重写成 ftyp | moov(含 stbl) | mdat 的标准结构。
// 全程只搬运字节，不转码，也不需要 ffmpeg。
package mp4flat

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"GDM/mediamp4"
)

// windowSec 是音视频交织窗口的长度（秒）。
const windowSec = 1.0

// Region 描述文件里一段分片数据的位置。
type Region struct {
	Start int64 // 起始偏移（本地文件里的绝对位置）
	Size  int64 // 长度
}

// sample 是一个媒体样本（视频帧或音频块）。
type sample struct {
	offset int64  // 样本数据在文件中的绝对偏移
	size   uint32 // 样本字节数
	dts    uint64 // 解码时间戳，单位为轨道 timescale
	dur    uint32 // 样本时长，单位为轨道 timescale
	cto    int32  // 合成时间偏移，cts = dts + cto
	sync   bool   // 是否为同步样本（关键帧）
}

// trackInfo 是一条轨道的解析结果。
type trackInfo struct {
	trak      []byte
	handler   string
	timescale uint32
	samples   []sample
}

// chunk 是一组连续存放的样本。
type chunk struct {
	first int   // 该轨道内的样本起始下标
	count int   // 样本数
	src   int64 // 源文件中的起始偏移
	size  int64 // 源数据字节数
	dst   int64 // 目标文件中的起始偏移
}

// Convert 把 path 指向的分片 MP4 原地转成渐进式 MP4。
//
// video / audio 是两条流在文件里的分片数据区（第一个 moof 到文件末尾）。
// 转换先写临时文件，成功后再替换原文件，失败不会破坏原文件。
func Convert(path string, video, audio Region) error {
	if video.Size <= 0 || audio.Size <= 0 {
		return errors.New("分片数据区无效")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	ftyp, moov, err := readHeader(f)
	if err != nil {
		return err
	}
	if len(ftyp) == 0 || len(moov) == 0 {
		return errors.New("缺少 ftyp 或 moov 盒")
	}

	var vt, at *trackInfo
	for _, b := range mediamp4.FindBoxes(moov, 8, int64(len(moov)), "trak") {
		t, err := parseTrack(mediamp4.Extract(moov, b))
		if err != nil {
			continue
		}
		switch t.handler {
		case "vide":
			vt = t
		case "soun":
			at = t
		}
	}
	if vt == nil || at == nil {
		return errors.New("moov 缺少视频或音频轨道")
	}

	vt.samples, err = scanSamples(f, video)
	if err != nil {
		return fmt.Errorf("解析视频分片: %w", err)
	}
	at.samples, err = scanSamples(f, audio)
	if err != nil {
		return fmt.Errorf("解析音频分片: %w", err)
	}
	if len(vt.samples) == 0 || len(at.samples) == 0 {
		return errors.New("分片里没有样本")
	}

	vchunks, achunks := interleave(vt, at)

	// mdat 超过 4GB 时要用 64 位盒长，数据区起点随之变化。
	var totalData int64
	for i := range vchunks {
		totalData += vchunks[i].size
	}
	for i := range achunks {
		totalData += achunks[i].size
	}
	mdatHeader := int64(8)
	if totalData+16 > math.MaxUint32 {
		mdatHeader = 16
	}

	// moov 里 chunk 偏移盒的长度取决于是否超过 4GB，
	// 而偏移值又取决于 moov 的长度，迭代到稳定即可。
	// stco 里写的是 chunk 的最终位置，而 moov 的长度又取决于 stco 的
	// 条目数与类型，所以先按上一轮的头部长度算偏移，再生成头部。
	// 第一轮头部长度为 0，第二轮即可收敛。
	use64 := false
	var header []byte
	for i := 0; i < 4; i++ {
		dst := int64(len(ftyp)+len(header)) + mdatHeader
		for w := 0; w < maxInt(len(vchunks), len(achunks)); w++ {
			if w < len(vchunks) {
				vchunks[w].dst = dst
				dst += vchunks[w].size
			}
			if w < len(achunks) {
				achunks[w].dst = dst
				dst += achunks[w].size
			}
		}
		next := dst-mdatHeader > math.MaxUint32
		newHeader, err := buildMoov(moov, vt, at, vchunks, achunks, next)
		if err != nil {
			return err
		}
		if next == use64 && len(newHeader) == len(header) {
			header = newHeader
			break
		}
		use64 = next
		header = newHeader
	}

	tmp := path + ".flat.tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)

	if _, err := out.Write(ftyp); err != nil {
		out.Close()
		return err
	}
	if _, err := out.Write(header); err != nil {
		out.Close()
		return err
	}
	mdat := make([]byte, mdatHeader)
	if mdatHeader == 16 {
		binary.BigEndian.PutUint32(mdat[0:4], 1)
		copy(mdat[4:8], "mdat")
		binary.BigEndian.PutUint64(mdat[8:16], uint64(totalData+16))
	} else {
		binary.BigEndian.PutUint32(mdat[0:4], uint32(totalData+8))
		copy(mdat[4:8], "mdat")
	}
	if _, err := out.Write(mdat); err != nil {
		out.Close()
		return err
	}
	for w := 0; w < maxInt(len(vchunks), len(achunks)); w++ {
		if w < len(vchunks) {
			if err := copyChunk(f, out, vt.samples, vchunks[w]); err != nil {
				out.Close()
				return err
			}
		}
		if w < len(achunks) {
			if err := copyChunk(f, out, at.samples, achunks[w]); err != nil {
				out.Close()
				return err
			}
		}
	}
	if err := out.Close(); err != nil {
		return err
	}

	// Windows 不允许删除仍被打开的文件，替换前必须先关闭源文件。
	_ = f.Close()
	st, statErr := os.Stat(path)
	if err := os.Remove(path); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if statErr == nil {
		_ = os.Chtimes(path, st.ModTime(), st.ModTime())
	}
	return nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// readHeader 读取 ftyp 与完整的 moov。
func readHeader(f *os.File) ([]byte, []byte, error) {
	const headSize = 512 * 1024
	head := make([]byte, headSize)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	head = head[:n]

	var ftyp, moov []byte
	for _, b := range mediamp4.ScanBoxes(head, 0, int64(n)) {
		switch b.Type {
		case "ftyp":
			ftyp = mediamp4.Extract(head, b)
		case "moov":
			if b.End() <= int64(n) {
				moov = mediamp4.Extract(head, b)
			} else {
				full := make([]byte, b.Size)
				if _, err := f.ReadAt(full, b.Offset); err != nil {
					return nil, nil, err
				}
				moov = full
			}
		}
	}
	return ftyp, moov, nil
}

// parseTrack 读取轨道类型与时间基。
func parseTrack(trak []byte) (*trackInfo, error) {
	t := &trackInfo{trak: trak}
	mdia, ok := mediamp4.FindBox(trak, 8, int64(len(trak)), "mdia")
	if !ok {
		return nil, errors.New("trak 缺少 mdia")
	}
	mdiaBytes := mediamp4.Extract(trak, mdia)

	hdlr, ok := mediamp4.FindBox(mdiaBytes, 8, int64(len(mdiaBytes)), "hdlr")
	if !ok || hdlr.Payload+12 > hdlr.End() {
		return nil, errors.New("mdia 缺少 hdlr")
	}
	// hdlr 盒体：version+flags(4) pre_defined(4) handler_type(4)
	t.handler = string(mdiaBytes[hdlr.Payload+8 : hdlr.Payload+12])

	mdhd, ok := mediamp4.FindBox(mdiaBytes, 8, int64(len(mdiaBytes)), "mdhd")
	if !ok {
		return nil, errors.New("mdia 缺少 mdhd")
	}
	p := mdhd.Payload
	if mediamp4.BoxVersion(mdiaBytes, p) == 1 {
		if p+24 > int64(len(mdiaBytes)) {
			return nil, errors.New("mdhd 数据不完整")
		}
		t.timescale = binary.BigEndian.Uint32(mdiaBytes[p+20 : p+24])
	} else {
		if p+16 > int64(len(mdiaBytes)) {
			return nil, errors.New("mdhd 数据不完整")
		}
		t.timescale = binary.BigEndian.Uint32(mdiaBytes[p+12 : p+16])
	}
	if t.timescale == 0 {
		return nil, errors.New("轨道 timescale 无效")
	}
	return t, nil
}

// scanSamples 扫描一个分片区里的所有 moof，按解码顺序返回样本。
func scanSamples(f *os.File, region Region) ([]sample, error) {
	var out []sample
	pos := region.Start
	end := region.Start + region.Size
	hdr := make([]byte, 16)
	for pos+8 <= end {
		if _, err := f.ReadAt(hdr[:8], pos); err != nil {
			break
		}
		size := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		headLen := int64(8)
		if size == 1 {
			if _, err := f.ReadAt(hdr[:16], pos); err != nil {
				break
			}
			size = int64(binary.BigEndian.Uint64(hdr[8:16]))
			headLen = 16
		} else if size == 0 {
			size = end - pos
		}
		if size < headLen || pos+size > end {
			break
		}
		if typ == "moof" {
			buf := make([]byte, size)
			if _, err := f.ReadAt(buf, pos); err != nil {
				return nil, err
			}
			ss, err := parseMoof(buf, pos)
			if err != nil {
				return nil, err
			}
			out = append(out, ss...)
		}
		pos += size
	}
	return out, nil
}

// parseMoof 解析一个 moof 里的全部 traf。
func parseMoof(moof []byte, moofPos int64) ([]sample, error) {
	var out []sample
	for _, traf := range mediamp4.ScanBoxes(moof, 8, int64(len(moof))) {
		if traf.Type != "traf" {
			continue
		}
		var baseDts uint64
		var defDur, defSize, defFlags uint32
		var baseOffset int64 = -1
		baseIsMoof := false

		for _, b := range mediamp4.ScanBoxes(moof, traf.Payload, traf.End()) {
			p := b.Payload
			switch b.Type {
			case "tfhd":
				if p+8 > int64(len(moof)) {
					continue
				}
				flags := binary.BigEndian.Uint32(moof[p:p+4]) & 0x00FFFFFF
				o := p + 8
				if flags&0x001 != 0 && o+8 <= int64(len(moof)) {
					baseOffset = int64(binary.BigEndian.Uint64(moof[o : o+8]))
					o += 8
				}
				if flags&0x002 != 0 {
					o += 4
				}
				if flags&0x008 != 0 && o+4 <= int64(len(moof)) {
					defDur = binary.BigEndian.Uint32(moof[o : o+4])
					o += 4
				}
				if flags&0x010 != 0 && o+4 <= int64(len(moof)) {
					defSize = binary.BigEndian.Uint32(moof[o : o+4])
					o += 4
				}
				if flags&0x020 != 0 && o+4 <= int64(len(moof)) {
					defFlags = binary.BigEndian.Uint32(moof[o : o+4])
					o += 4
				}
				baseIsMoof = flags&0x020000 != 0
			case "tfdt":
				if mediamp4.BoxVersion(moof, p) == 1 {
					if p+12 <= int64(len(moof)) {
						baseDts = binary.BigEndian.Uint64(moof[p+4 : p+12])
					}
				} else if p+8 <= int64(len(moof)) {
					baseDts = uint64(binary.BigEndian.Uint32(moof[p+4 : p+8]))
				}
			case "trun":
				if p+8 > int64(len(moof)) {
					continue
				}
				vf := binary.BigEndian.Uint32(moof[p : p+4])
				flags := vf & 0x00FFFFFF
				ver := byte(vf >> 24)
				count := binary.BigEndian.Uint32(moof[p+4 : p+8])
				o := p + 8

				var dataOffset int64
				var firstFlags uint32
				if flags&0x001 != 0 && o+4 <= int64(len(moof)) {
					dataOffset = int64(int32(binary.BigEndian.Uint32(moof[o : o+4])))
					o += 4
				}
				if flags&0x004 != 0 && o+4 <= int64(len(moof)) {
					firstFlags = binary.BigEndian.Uint32(moof[o : o+4])
					o += 4
				}

				base := moofPos
				switch {
				case baseOffset >= 0:
					base = baseOffset
				case !baseIsMoof:
					base = moofPos + int64(len(moof))
				}
				dataStart := base + dataOffset

				dts := baseDts
				for i := uint32(0); i < count; i++ {
					s := sample{dur: defDur, size: defSize, dts: dts, sync: sampleIsSync(defFlags)}
					if i == 0 && flags&0x004 != 0 {
						s.sync = sampleIsSync(firstFlags)
					}
					if flags&0x100 != 0 && o+4 <= int64(len(moof)) {
						s.dur = binary.BigEndian.Uint32(moof[o : o+4])
						o += 4
					}
					if flags&0x200 != 0 && o+4 <= int64(len(moof)) {
						s.size = binary.BigEndian.Uint32(moof[o : o+4])
						o += 4
					}
					if flags&0x400 != 0 && o+4 <= int64(len(moof)) {
						s.sync = sampleIsSync(binary.BigEndian.Uint32(moof[o : o+4]))
						o += 4
					}
					if flags&0x800 != 0 && o+4 <= int64(len(moof)) {
						v := binary.BigEndian.Uint32(moof[o : o+4])
						o += 4
						if ver == 1 {
							s.cto = int32(v)
						} else {
							s.cto = int32(v)
						}
					}
					s.offset = dataStart
					out = append(out, s)
					dataStart += int64(s.size)
					dts += uint64(s.dur)
				}
			}
		}
	}
	return out, nil
}

// sampleIsSync 判断样本是否为关键帧。
//
// 实测 YouTube 的分片：0x00000000 是关键帧，0x00010000 是非关键帧；
// 同时兼容 ISO 标准的 sample_is_non_sync_sample（bit 15）。
func sampleIsSync(flags uint32) bool {
	return flags&(0x00010000|0x00008000) == 0
}

// interleave 按时间窗口把两条轨道的样本切成一一对应的 chunk。
func interleave(vt, at *trackInfo) ([]chunk, []chunk) {
	v, a := vt.samples, at.samples
	t0 := math.Inf(1)
	if len(v) > 0 {
		t0 = math.Min(t0, float64(v[0].dts)/float64(vt.timescale))
	}
	if len(a) > 0 {
		t0 = math.Min(t0, float64(a[0].dts)/float64(at.timescale))
	}
	vw := windowIndexes(v, vt.timescale, t0)
	aw := windowIndexes(a, at.timescale, t0)

	var vc, ac []chunk
	vi, ai := 0, 0
	for w := 0; w <= len(vw)+len(aw); w++ {
		vstart := vi
		for vi < len(v) && vw[vi] <= w {
			vi++
		}
		astart := ai
		for ai < len(a) && aw[ai] <= w {
			ai++
		}
		if vi > vstart {
			vc = append(vc, makeChunk(v, vstart, vi-vstart))
		}
		if ai > astart {
			ac = append(ac, makeChunk(a, astart, ai-astart))
		}
	}
	return vc, ac
}

func windowIndexes(ss []sample, timescale uint32, t0 float64) []int {
	out := make([]int, len(ss))
	for i, s := range ss {
		out[i] = int(math.Floor(float64(s.dts)/float64(timescale) - t0))
		if out[i] < 0 {
			out[i] = 0
		}
	}
	return out
}

func makeChunk(ss []sample, start, count int) chunk {
	// 源数据里相邻分片之间夹着 moof/mdat 盒头，不能按首尾偏移算长度，
	// 必须累加样本自身的字节数。
	var size int64
	for i := start; i < start+count; i++ {
		size += int64(ss[i].size)
	}
	return chunk{first: start, count: count, src: ss[start].offset, size: size}
}

// buildMoov 生成渐进式 MP4 的 moov：沿用 mvhd 与两条 trak，
// 替换各自的 stbl，并去掉分片专用的 mvex。
func buildMoov(moov []byte, vt, at *trackInfo, vc, ac []chunk, use64 bool) ([]byte, error) {
	mvhd, ok := mediamp4.FindBox(moov, 8, int64(len(moov)), "mvhd")
	if !ok {
		return nil, errors.New("moov 缺少 mvhd")
	}
	vTrak, err := replaceStbl(vt, vc, use64)
	if err != nil {
		return nil, fmt.Errorf("视频轨道: %w", err)
	}
	aTrak, err := replaceStbl(at, ac, use64)
	if err != nil {
		return nil, fmt.Errorf("音频轨道: %w", err)
	}
	body := make([]byte, 0, int(mvhd.Size)+len(vTrak)+len(aTrak))
	body = append(body, mediamp4.Extract(moov, mvhd)...)
	body = append(body, vTrak...)
	body = append(body, aTrak...)
	return mediamp4.Build("moov", body), nil
}

func replaceStbl(info *trackInfo, chunks []chunk, use64 bool) ([]byte, error) {
	mdiaBox, ok := mediamp4.FindBox(info.trak, 8, int64(len(info.trak)), "mdia")
	if !ok {
		return nil, errors.New("trak 缺少 mdia")
	}
	mdia := mediamp4.Extract(info.trak, mdiaBox)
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

	var stsd []byte
	for _, b := range mediamp4.Children(stbl) {
		if mediamp4.TypeOf(b) == "stsd" {
			stsd = b
			break
		}
	}
	if len(stsd) == 0 {
		return nil, errors.New("stbl 缺少 stsd")
	}

	body := make([]byte, 0, 1024+len(stsd))
	body = append(body, stsd...)
	body = append(body, buildStts(info.samples)...)
	if hasCto(info.samples) {
		body = append(body, buildCtts(info.samples)...)
	}
	if hasNonSync(info.samples) {
		body = append(body, buildStss(info.samples)...)
	}
	body = append(body, buildStsc(chunks)...)
	body = append(body, buildStsz(info.samples)...)
	body = append(body, buildStco(chunks, use64)...)

	newStbl := mediamp4.Build("stbl", body)
	newMinf := mediamp4.ReplaceChild(minf, "stbl", newStbl)
	newMdia := mediamp4.ReplaceChild(mdia, "minf", newMinf)
	return mediamp4.ReplaceChild(info.trak, "mdia", newMdia), nil
}

func hasCto(ss []sample) bool {
	for _, s := range ss {
		if s.cto != 0 {
			return true
		}
	}
	return false
}

func hasNonSync(ss []sample) bool {
	for _, s := range ss {
		if !s.sync {
			return true
		}
	}
	return false
}

// buildStts 由样本时长序列生成 stts（run-length 压缩）。
func buildStts(ss []sample) []byte {
	type entry struct{ count, delta uint32 }
	var entries []entry
	for _, s := range ss {
		if len(entries) > 0 && entries[len(entries)-1].delta == s.dur {
			entries[len(entries)-1].count++
		} else {
			entries = append(entries, entry{1, s.dur})
		}
	}
	body := make([]byte, 8+8*len(entries))
	binary.BigEndian.PutUint32(body[4:8], uint32(len(entries)))
	for i, e := range entries {
		binary.BigEndian.PutUint32(body[8+i*8:], e.count)
		binary.BigEndian.PutUint32(body[12+i*8:], e.delta)
	}
	return mediamp4.Build("stts", body)
}

// buildCtts 生成 version 1 的 ctts（支持负偏移）。
func buildCtts(ss []sample) []byte {
	type entry struct {
		count  uint32
		offset int32
	}
	var entries []entry
	for _, s := range ss {
		if len(entries) > 0 && entries[len(entries)-1].offset == s.cto {
			entries[len(entries)-1].count++
		} else {
			entries = append(entries, entry{1, s.cto})
		}
	}
	body := make([]byte, 8+8*len(entries))
	body[0] = 1
	binary.BigEndian.PutUint32(body[4:8], uint32(len(entries)))
	for i, e := range entries {
		binary.BigEndian.PutUint32(body[8+i*8:], e.count)
		binary.BigEndian.PutUint32(body[12+i*8:], uint32(e.offset))
	}
	return mediamp4.Build("ctts", body)
}

// buildStss 生成同步样本表，序号从 1 开始。
func buildStss(ss []sample) []byte {
	var nums []uint32
	for i, s := range ss {
		if s.sync {
			nums = append(nums, uint32(i+1))
		}
	}
	body := make([]byte, 8+4*len(nums))
	binary.BigEndian.PutUint32(body[4:8], uint32(len(nums)))
	for i, n := range nums {
		binary.BigEndian.PutUint32(body[8+i*4:], n)
	}
	return mediamp4.Build("stss", body)
}

// buildStsc 生成 sample-to-chunk 表。
func buildStsc(chunks []chunk) []byte {
	type entry struct{ first, per uint32 }
	var entries []entry
	for i, c := range chunks {
		n := uint32(c.count)
		if len(entries) > 0 && entries[len(entries)-1].per == n {
			continue
		}
		entries = append(entries, entry{uint32(i + 1), n})
	}
	body := make([]byte, 8+12*len(entries))
	binary.BigEndian.PutUint32(body[4:8], uint32(len(entries)))
	for i, e := range entries {
		o := 8 + i*12
		binary.BigEndian.PutUint32(body[o:o+4], e.first)
		binary.BigEndian.PutUint32(body[o+4:o+8], e.per)
		binary.BigEndian.PutUint32(body[o+8:o+12], 1)
	}
	return mediamp4.Build("stsc", body)
}

func buildStsz(ss []sample) []byte {
	body := make([]byte, 12+4*len(ss))
	binary.BigEndian.PutUint32(body[8:12], uint32(len(ss)))
	for i, s := range ss {
		binary.BigEndian.PutUint32(body[12+i*4:], s.size)
	}
	return mediamp4.Build("stsz", body)
}

func buildStco(chunks []chunk, use64 bool) []byte {
	typ, unit := "stco", 4
	if use64 {
		typ, unit = "co64", 8
	}
	body := make([]byte, 8+unit*len(chunks))
	binary.BigEndian.PutUint32(body[4:8], uint32(len(chunks)))
	for i, c := range chunks {
		if use64 {
			binary.BigEndian.PutUint64(body[8+i*8:], uint64(c.dst))
		} else {
			binary.BigEndian.PutUint32(body[8+i*4:], uint32(c.dst))
		}
	}
	return mediamp4.Build(typ, body)
}

// copyChunk 把一个 chunk 的样本写到目标位置。
//
// 源数据里相邻分片之间夹着 moof/mdat 盒头，只有同一个分片内的样本
// 在源文件里才是连续的，因此按连续区段分别拷贝。
func copyChunk(src *os.File, dst io.Writer, ss []sample, c chunk) error {
	if c.count <= 0 || c.size <= 0 {
		return nil
	}
	end := c.first + c.count
	for i := c.first; i < end; {
		j := i + 1
		for j < end && ss[j].offset == ss[j-1].offset+int64(ss[j-1].size) {
			j++
		}
		var size int64
		for k := i; k < j; k++ {
			size += int64(ss[k].size)
		}
		if _, err := io.CopyN(dst, io.NewSectionReader(src, ss[i].offset, size), size); err != nil {
			return err
		}
		i = j
	}
	return nil
}

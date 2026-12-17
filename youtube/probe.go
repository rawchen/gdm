package youtube

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"GDM/mediamp4"
	"GDM/mp4frag"
	"GDM/remux"
)

// 探测远端 MP4 时读取的头部大小
const (
	probeHeadSize = 512 * 1024
	probeTailSize = 1024 * 1024
)

// httpGetRange 发起一个 Range 请求，返回响应体与远端文件总大小。
//
// 部分服务器会忽略 Range 直接返回 200 与整个文件，
// 此时只读取需要的前缀并立即关闭连接，避免把整条流拉下来。
func httpGetRange(ctx context.Context, client *http.Client, url, ua string, start, end int64) ([]byte, int64, error) {
	if end < start {
		return nil, 0, fmt.Errorf("非法的字节范围 %d-%d", start, end)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if end >= start {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	total := int64(-1)
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		// 形如 "bytes 0-1023/12345678"
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if v, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
				total = v
			}
		}
	} else if resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	var reader io.Reader = resp.Body
	if resp.StatusCode == http.StatusOK && end >= start {
		// 服务器忽略了 Range：只取需要的部分
		reader = io.LimitReader(resp.Body, end-start+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, 0, err
	}
	return data, total, nil
}

// findMoovIn 从一段以盒边界开始的数据里找 moov
func findMoovIn(data []byte) []byte {
	for _, b := range mediamp4.ParseBoxes(data, 0, int64(len(data))) {
		if b.Type == "moov" {
			return mediamp4.Extract(data, b)
		}
	}
	return nil
}

// findMoovInTail 从文件尾部的一段数据里找 moov。
//
// 尾部的起点未必落在盒边界上，所以按四字节特征定位后再校验盒长。
// mdat 的样本数据里也可能碰巧出现 "moov" 字样，
// 因此还要确认候选盒里确实有 trak，才认它是真正的 moov。
func findMoovInTail(data []byte) []byte {
	var fallback []byte
	for i := 4; i+4 <= len(data); i++ {
		if string(data[i:i+4]) != "moov" {
			continue
		}
		start := int64(i - 4)
		size := int64(binary.BigEndian.Uint32(data[i-4 : i]))
		if size < 8 || start+size > int64(len(data)) {
			continue
		}
		cand := data[start : start+size]
		if !hasTrack(cand) {
			continue
		}
		// moov 恰好是最后一个盒时长度能对上，这种最可信
		if start+size == int64(len(data)) {
			return cand
		}
		if fallback == nil {
			fallback = cand
		}
	}
	return fallback
}

// hasTrack 判断一个 moov 盒里有没有轨道
func hasTrack(moov []byte) bool {
	return len(mediamp4.FindBoxes(moov, 8, int64(len(moov)), "trak")) > 0
}

// layout 描述一条远端 MP4 流的布局。
//
// YouTube 的 CDN 有两种返回方式：
//
//   - 渐进式 MP4：ftyp | moov | mdat，样本偏移记在 moov 的 stco/co64 里；
//   - 分片 MP4（fMP4）：ftyp | moov(含 mvex) | sidx | moof+mdat…，
//     每个分片自带样本描述。
//
// 两种结构都要支持，因此这里把共有的部分（ftyp/moov）与各自特有的
// 部分（mdat 区间 / 分片起点）放在一起。
type layout struct {
	// total 远端文件总大小
	total int64
	// ftyp 文件类型盒
	ftyp []byte
	// moov moov 盒
	moov []byte
	// fragmented 是否为分片 MP4
	fragmented bool

	// mdatOffset mdat 盒在远端文件中的起始偏移（渐进式）
	mdatOffset int64
	// mdatSize mdat 盒的总长度（含盒头，渐进式）
	mdatSize int64
	// mdatHeader mdat 盒头长度（8 或 16，渐进式）
	mdatHeader int64

	// fragStart 分片区起点（第一个 moof 的偏移，分片式）
	fragStart int64
	// trackID 分片里 tfhd 使用的轨道号（分片式）
	trackID uint32
	// flags 分片里 tfhd 的标志位（分片式）
	flags uint32
}

// progressive 转成渐进式 MP4 的布局
func (l *layout) progressive() *remux.Layout {
	return &remux.Layout{
		TotalSize:   l.total,
		Ftyp:        l.ftyp,
		Moov:        l.moov,
		MdatOffset:  l.mdatOffset,
		MdatSize:    l.mdatSize,
		MdatHeader:  l.mdatHeader,
		MdatPayload: l.mdatOffset + l.mdatHeader,
	}
}

// fragmentedLayout 转成分片 MP4 的布局
func (l *layout) fragmentedLayout() *mp4frag.Layout {
	return &mp4frag.Layout{
		TotalSize: l.total,
		Ftyp:      l.ftyp,
		Moov:      l.moov,
		FragStart: l.fragStart,
		TrackID:   l.trackID,
		Flags:     l.flags,
	}
}

// containerName 返回封装格式的名字，用于报错时说明
func containerName(fragmented bool) string {
	if fragmented {
		return "分片 MP4(fMP4)"
	}
	return "渐进式 MP4"
}

// probeLayout 探测一条远端 MP4 流的布局。
//
// 只需要读取文件头（以及必要时的文件尾），不必下载整条流。
func probeLayout(ctx context.Context, client *http.Client, url, ua string) (*layout, error) {
	head, total, err := httpGetRange(ctx, client, url, ua, 0, probeHeadSize-1)
	if err != nil {
		return nil, fmt.Errorf("读取文件头失败：%w", err)
	}
	if total <= 0 {
		total = int64(len(head))
	}

	l := &layout{total: total}
	var mdat *mediamp4.Box
	var moof *mediamp4.Box
	var moovBox *mediamp4.Box

	// 用容错的扫描：盒体可以超出已读取的内容。
	// 分片 MP4 里第一个 mdat 往往比探测窗口还大，
	// 严格解析会把它当成结构异常丢掉，从而误判成「找不到 mdat」。
	for _, b := range mediamp4.ScanBoxes(head, 0, int64(len(head))) {
		switch b.Type {
		case "ftyp":
			l.ftyp = mediamp4.Extract(head, b)
		case "moov":
			if moovBox == nil {
				bb := b
				moovBox = &bb
				l.moov = mediamp4.Extract(head, b)
			}
		case "mdat":
			if mdat == nil {
				bb := b
				mdat = &bb
			}
		case "moof":
			if moof == nil {
				bb := b
				moof = &bb
			}
		}
	}

	// moov 不在文件头（常见于未做 faststart 的文件），去后面找
	if moovBox == nil {
		switch {
		case mdat != nil && mdat.End() < total:
			// moov 紧跟在 mdat 后面，直接取这一段。
			// 限定长度，避免 mdat 长度写得不对时把整个文件拉下来。
			end := total - 1
			if end > mdat.End()+probeTailSize-1 {
				end = mdat.End() + probeTailSize - 1
			}
			rest, _, err := httpGetRange(ctx, client, url, ua, mdat.End(), end)
			if err == nil {
				l.moov = findMoovIn(rest)
			}
		default:
			start := total - probeTailSize
			if start < 0 {
				start = 0
			}
			tail, _, err := httpGetRange(ctx, client, url, ua, start, total-1)
			if err == nil {
				l.moov = findMoovInTail(tail)
			}
		}
	}
	if len(l.moov) == 0 {
		return nil, errors.New("无法定位 moov 盒，文件结构异常")
	}
	// moov 太大，探测窗口没覆盖完，单独把它取回来
	if moovBox != nil && moovBox.End() > int64(len(head)) {
		full, _, err := httpGetRange(ctx, client, url, ua, moovBox.Offset, moovBox.End()-1)
		if err != nil {
			return nil, fmt.Errorf("读取 moov 盒失败：%w", err)
		}
		l.moov = mediamp4.Extract(full, mediamp4.Box{
			Type: "moov", Offset: 0, Header: moovBox.Header, Size: moovBox.Size, Payload: moovBox.Header,
		})
		if len(l.moov) == 0 {
			return nil, errors.New("无法定位 moov 盒，文件结构异常")
		}
	}

	// 分片 MP4（ftyp|moov|moof|mdat…）：moov 里只有初始片段信息，
	// 样本数据由每个分片自带描述。
	if mp4frag.IsFragmented(l.moov) {
		if moof == nil {
			return nil, errors.New("无法定位 moof 盒，文件结构异常")
		}
		moofBytes := mediamp4.Extract(head, *moof)
		if len(moofBytes) == 0 {
			// 第一个 moof 太大，单独取它的头
			full, _, err := httpGetRange(ctx, client, url, ua, moof.Offset, moof.End()-1)
			if err != nil {
				return nil, fmt.Errorf("读取 moof 盒失败：%w", err)
			}
			moofBytes = mediamp4.Extract(full, mediamp4.Box{
				Type: "moof", Offset: 0, Header: moof.Header, Size: moof.Size, Payload: moof.Header,
			})
		}
		if len(moofBytes) == 0 {
			return nil, errors.New("无法定位 moof 盒，文件结构异常")
		}
		l.fragmented = true
		l.fragStart = moof.Offset
		l.trackID, l.flags = mp4frag.FragmentInfo(moofBytes)
		return l, nil
	}

	if mdat == nil {
		return nil, errors.New("无法定位 mdat 盒，文件结构异常")
	}
	l.mdatOffset = mdat.Offset
	l.mdatSize = mdat.Size
	l.mdatHeader = mdat.Header
	if l.mdatSize <= 0 || l.mdatOffset+l.mdatSize > total {
		return nil, errors.New("mdat 盒长度异常")
	}
	return l, nil
}

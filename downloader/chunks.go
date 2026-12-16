package downloader

import (
	"encoding/base64"
	"sync/atomic"

	"GDM/models"
)

const (
	// defaultChunkSize 默认分块大小（4MB）。
	//
	// 分块越小，队列的再平衡能力越强（任意一块完成后立刻可以领取下一块），
	// 但请求数也会相应增加。4MB 是在「请求开销」与「尾部拖拽」之间的平衡点。
	defaultChunkSize = 4 << 20

	// minChunkSize 最小分块大小（64KB），过小会导致请求数爆炸。
	minChunkSize = 64 << 10

	// maxChunkSize 最大分块大小（64MB），过大则失去再平衡意义。
	maxChunkSize = 64 << 20

	// chunkAlign 分块大小对齐单位（4KB），对齐后写盘更友好。
	chunkAlign = 4096
)

// chunk 表示一个待下载的数据块
type chunk struct {
	index   int   // 分块序号
	start   int64 // 起始偏移（含）
	end     int64 // 结束偏移（含）
	attempt int   // 已尝试次数
	part    int   // 所属片段序号；-1 表示单 URL 模式
}

// size 返回分块字节数
func (c chunk) size() int64 {
	if c.end < c.start {
		return 0
	}
	return c.end - c.start + 1
}

// chunkFlags 记录每个分块是否已完成。
//
// 使用 atomic.Bool 是因为分块由多个工作协程并发完成，
// 而读写需要在不持有锁的情况下高频查询。
type chunkFlags []atomic.Bool

// done 判断分块是否已完成
func (f chunkFlags) done(i int) bool {
	if i < 0 || i >= len(f) {
		return false
	}
	return f[i].Load()
}

// setDone 标记分块已完成
func (f chunkFlags) setDone(i int) {
	if i < 0 || i >= len(f) {
		return
	}
	f[i].Store(true)
}

// countDone 统计已完成分块数
func (f chunkFlags) countDone() int {
	n := 0
	for i := range f {
		if f[i].Load() {
			n++
		}
	}
	return n
}

// encode 将完成状态打包为 base64 位图（高位在前）。
//
// 相比逐块记录 JSON 数组，位图的体积只有 1/8：
// 100GB 文件按 4MB 分块共 25600 块，位图仅 3.2KB。
func (f chunkFlags) encode() string {
	if len(f) == 0 {
		return ""
	}
	buf := make([]byte, (len(f)+7)/8)
	for i := range f {
		if f[i].Load() {
			buf[i/8] |= 1 << (7 - uint(i%8))
		}
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// decodeChunkFlags 解析 base64 位图，长度不足的部分视为未完成
func decodeChunkFlags(s string, n int) chunkFlags {
	flags := make(chunkFlags, n)
	if s == "" || n <= 0 {
		return flags
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return flags
	}
	for i := 0; i < n && i/8 < len(raw); i++ {
		if raw[i/8]&(1<<(7-uint(i%8))) != 0 {
			flags[i].Store(true)
		}
	}
	return flags
}

// buildChunkPlan 计算分块方案。
//
// size 为文件总大小，threads 为最大并发连接数，wantChunk 为期望的分块大小。
// 返回实际使用的分块大小与分块总数。
//
// 关键点：保证分块数量至少是连接数的两倍，这样队列中始终有富余的待下载块，
// 任意一条连接提前完成后都能立刻领取新块，有效并发数不会塌陷——
// 这正是「下载到 90% 突然掉速」的根本解法。
func buildChunkPlan(size int64, threads int, wantChunk int64) (int64, int) {
	if size <= 0 {
		return 0, 0
	}
	if threads < 1 {
		threads = 1
	}
	chunkSize := wantChunk
	if chunkSize <= 0 {
		chunkSize = defaultChunkSize
	}
	if chunkSize > maxChunkSize {
		chunkSize = maxChunkSize
	}
	if chunkSize < minChunkSize {
		chunkSize = minChunkSize
	}
	// 对齐到 4KB（向下取整），保证写盘偏移对齐
	chunkSize = (chunkSize / chunkAlign) * chunkAlign
	if chunkSize < minChunkSize {
		chunkSize = minChunkSize
	}

	// 保证每个连接至少能分到 2 个块：分块太多会让请求数膨胀，太少则无法再平衡
	if want := size / int64(threads*2); want > 0 && chunkSize > want {
		chunkSize = (want / chunkAlign) * chunkAlign
		if chunkSize < minChunkSize {
			chunkSize = minChunkSize
		}
	}
	if chunkSize > size {
		chunkSize = size
	}
	count := int((size + chunkSize - 1) / chunkSize)
	if count < 1 {
		count = 1
	}
	return chunkSize, count
}

// chunkAt 返回第 index 块的边界
func chunkAt(index int, chunkSize, size int64) chunk {
	start := int64(index) * chunkSize
	end := start + chunkSize - 1
	if end > size-1 {
		end = size - 1
	}
	return chunk{index: index, start: start, end: end, part: -1}
}

// buildPartChunks 为多段下载生成分块方案。
//
// 关键点：分块不跨越片段边界。每个分块只属于一个片段，
// 因此一个分块就对应一个明确的远端 Range 请求，
// 写盘时也能直接用分块的文件内偏移落位。
//
// chunkSize 为 0 或负数时退化为「每段一个分块」。
func buildPartChunks(parts []models.FilePart, chunkSize int64) []chunk {
	list := make([]chunk, 0, len(parts))
	for pi, p := range parts {
		if p.Size <= 0 {
			// 长度未知：整段作为一个分块，读到流结束
			list = append(list, chunk{index: len(list), start: p.FileStart, end: -1, part: pi})
			continue
		}
		size := chunkSize
		if size <= 0 {
			size = p.Size
		}
		for off := int64(0); off < p.Size; off += size {
			start := p.FileStart + off
			end := start + size - 1
			if end > p.FileStart+p.Size-1 {
				end = p.FileStart + p.Size - 1
			}
			list = append(list, chunk{index: len(list), start: start, end: end, part: pi})
		}
	}
	return list
}

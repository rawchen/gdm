// Package mediamp4 提供 ISO BMFF（MP4）盒结构的解析与构造工具。
//
// 只做字节级的最基础操作：列盒、找盒、取盒、拼盒。
// 具体业务（分片 MP4 的轨道号修正、渐进式 MP4 的合并等）由各自的包组合。
package mediamp4

import "encoding/binary"

// Box 表示一个 ISO BMFF 盒
type Box struct {
	// Type 盒类型（4 字节，如 "moov"、"trak"）
	Type string
	// Offset 该盒在原始数据中的起始偏移
	Offset int64
	// Header 盒头长度（8 或 16）
	Header int64
	// Size 盒总长度（含盒头）
	Size int64
	// Payload 盒内容的起始偏移
	Payload int64
}

// End 返回盒的结束偏移（不含）
func (b Box) End() int64 { return b.Offset + b.Size }

// ParseBoxes 解析 [start, end) 区间内的盒列表。
//
// 遇到不合法或越界的盒会停止解析并返回已解析到的部分，
// 这样即使数据尾部被截断也能拿到前面的有效盒。
func ParseBoxes(data []byte, start, end int64) []Box {
	var list []Box
	pos := start
	for pos+8 <= end && pos+8 <= int64(len(data)) {
		size := int64(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		header := int64(8)
		switch size {
		case 1:
			// 64 位长度：盒头变成 16 字节
			if pos+16 > end || pos+16 > int64(len(data)) {
				return list
			}
			size = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			header = 16
		case 0:
			// 长度 0 表示延伸到数据末尾
			size = end - pos
		}
		if size < header || pos+size > end {
			return list
		}
		list = append(list, Box{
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

// ScanBoxes 解析 [start, end) 区间内的盒列表，允许盒的内容超出缓冲区。
//
// 与 ParseBoxes 的区别：ParseBoxes 遇到「盒长度超出缓冲区」就停止，
// 而这里只要求盒头在缓冲区内，盒体可以只读到一部分。
//
// 用途是探测远端文件的结构：例如分片 MP4 里第一个片段的 mdat
// 往往比探测窗口还大，严格解析会把它当成结构异常丢掉，
// 但其实只要知道它的起始偏移与长度就够了。
func ScanBoxes(data []byte, start, end int64) []Box {
	var list []Box
	pos := start
	for pos+8 <= end && pos+8 <= int64(len(data)) {
		size := int64(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		header := int64(8)
		switch size {
		case 1:
			// 64 位长度：盒头变成 16 字节
			if pos+16 > end || pos+16 > int64(len(data)) {
				return list
			}
			size = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			header = 16
		case 0:
			// 长度 0 表示延伸到数据末尾
			size = end - pos
		}
		if size < header {
			return list
		}
		list = append(list, Box{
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

// FindBox 在 [start, end) 内查找第一个指定类型的盒
func FindBox(data []byte, start, end int64, typ string) (Box, bool) {
	for _, b := range ParseBoxes(data, start, end) {
		if b.Type == typ {
			return b, true
		}
	}
	return Box{}, false
}

// FindBoxes 在 [start, end) 内查找所有指定类型的盒
func FindBoxes(data []byte, start, end int64, typ string) []Box {
	var out []Box
	for _, b := range ParseBoxes(data, start, end) {
		if b.Type == typ {
			out = append(out, b)
		}
	}
	return out
}

// Extract 取出盒的完整字节（含盒头）
func Extract(data []byte, b Box) []byte {
	if b.Offset < 0 || b.End() > int64(len(data)) {
		return nil
	}
	out := make([]byte, b.Size)
	copy(out, data[b.Offset:b.End()])
	return out
}

// TypeOf 取出一个盒字节的类型
func TypeOf(box []byte) string {
	if len(box) < 8 {
		return ""
	}
	return string(box[4:8])
}

// Build 按类型与内容拼出一个盒
func Build(typ string, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
	copy(out[4:8], typ)
	copy(out[8:], body)
	return out
}

// Children 取出直接子盒的完整字节列表
func Children(parent []byte) [][]byte {
	if len(parent) < 8 {
		return nil
	}
	header := int64(8)
	size := int64(binary.BigEndian.Uint32(parent[0:4]))
	if size == 1 && len(parent) >= 16 {
		size = int64(binary.BigEndian.Uint64(parent[8:16]))
		header = 16
	}
	if size <= 0 || size > int64(len(parent)) {
		size = int64(len(parent))
	}
	if header >= size {
		return nil
	}
	var out [][]byte
	for _, b := range ParseBoxes(parent, header, size) {
		out = append(out, parent[b.Offset:b.End()])
	}
	return out
}

// SetChildren 用给定的子盒列表重建一个盒（盒类型保持不变）
func SetChildren(parent []byte, kids [][]byte) []byte {
	body := make([]byte, 0, len(parent))
	for _, k := range kids {
		body = append(body, k...)
	}
	return Build(TypeOf(parent), body)
}

// ReplaceChild 替换直接子盒。
//
// 找到同类型子盒时原地替换（保持它在兄弟盒中的位置），
// 找不到时追加到末尾。返回重建后的盒。
func ReplaceChild(parent []byte, typ string, child []byte) []byte {
	kids := Children(parent)
	out := make([][]byte, 0, len(kids)+1)
	replaced := false
	for _, k := range kids {
		if TypeOf(k) == typ {
			out = append(out, child)
			replaced = true
			continue
		}
		out = append(out, k)
	}
	if !replaced {
		out = append(out, child)
	}
	return SetChildren(parent, out)
}

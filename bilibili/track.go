package bilibili

// resolveTrackIDs 决定合并后 moov 里两条轨道使用的轨道号。
//
// 两条 DASH 流是彼此独立的文件，轨道号各自从 1 开始，并不保证音频用 2。
// 播放器按分片里 tfhd 的轨道号把样本归入对应轨道，moov 声明的轨道号
// 必须与之一致：
//
//   - 两者不同：直接沿用，无需任何额外处理；
//   - 两者相同：必须给其中一条换一个号。视频分片远多于音频分片，
//     改音频更划算，但音频分片数据在远端没法逐字节改写，
//     只能等文件下载完成后在本地修正（needFix 为 true）。
//
// forcedAudioTrackID 大于 0 时强制使用该编号（重新签发时沿用原方案，
// 保证文件头与已经下载的数据一致）。
//
// hasAudio 为 false 时只返回视频轨道号。
func resolveTrackIDs(videoTrackID, audioTrackID, forcedAudioTrackID uint32, hasAudio bool) (uint32, uint32, bool) {
	if videoTrackID == 0 {
		videoTrackID = 1
	}
	if !hasAudio {
		return videoTrackID, 0, false
	}

	switch {
	case forcedAudioTrackID > 0:
		// 重新签发：沿用原方案的轨道号
		return videoTrackID, forcedAudioTrackID, audioTrackID != forcedAudioTrackID
	case audioTrackID == 0 || audioTrackID == videoTrackID:
		// 轨道号缺失或与视频冲突：给音频换一个号，下载完成后修正分片数据
		return videoTrackID, videoTrackID + 1, true
	default:
		return videoTrackID, audioTrackID, false
	}
}

// audioTrackIDOf 取音频流分片里使用的轨道号
func audioTrackIDOf(header *streamHeader) uint32 {
	if header == nil {
		return 0
	}
	return header.TrackID
}

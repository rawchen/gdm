package youtube

import (
	"archive/tar"
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ulikunitz/xz"
)

// ffmpeg 下载源。
//
// 用 BtbN/FFmpeg-Builds 的 LGPL 构建：只需要「封装」与「音频转码」，
// 不需要 x264/x265 等 GPL 组件，随应用分发不会有许可问题。
//
// 走 GitHub 代理（国内直连经常超时），代理不通时会自动退回直连。
const (
	ffmpegReleaseAPI = ghProxyPrefix + "https://api.github.com/repos/BtbN/FFmpeg-Builds/releases/latest"
	ffmpegReleaseURL = ghProxyPrefix + "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/"
)

// ffmpegAssetName 返回当前平台对应的构建包名。
//
// BtbN 只发布 Windows / Linux 构建：
//   - Windows：ffmpeg-master-latest-win64-lgpl.zip（arm64 用 winarm64）
//   - Linux：ffmpeg-master-latest-linux64-lgpl.tar.xz（arm64 用 linuxarm64）
//
// macOS 没有官方构建，只能让用户自行用系统包管理器安装，
// 再在设置里手动指定 ffmpeg 路径。
func ffmpegAssetName() (string, error) {
	switch runtime.GOOS {
	case "windows":
		switch runtime.GOARCH {
		case "amd64":
			return "ffmpeg-master-latest-win64-lgpl.zip", nil
		case "arm64":
			return "ffmpeg-master-latest-winarm64-lgpl.zip", nil
		}
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "ffmpeg-master-latest-linux64-lgpl.tar.xz", nil
		case "arm64":
			return "ffmpeg-master-latest-linuxarm64-lgpl.tar.xz", nil
		}
	case "darwin":
		return "", fmt.Errorf("暂不提供 macOS 版 ffmpeg 自动安装，请用 Homebrew 等方式安装后在「ffmpeg 路径」中指定")
	}
	return "", fmt.Errorf("当前平台（%s/%s）暂不支持自动安装 ffmpeg", runtime.GOOS, runtime.GOARCH)
}

// installFfmpeg 下载并安装 ffmpeg。
//
// 安装方式与 yt-dlp 一致：装到同一个内核目录，界面上的「安装解析内核」
// 一次装齐三个组件（yt-dlp / QuickJS / ffmpeg）。
//
// ffmpeg 是可选组件：装不上也不影响基础的 1080p 下载，
// 只是用不了 2K/4K（VP9/AV1）与 Opus 高音质。
func installFfmpeg(ctx context.Context, toolsDir string, client *http.Client, progress func(InstallProgress)) error {
	report := func(stage InstallStage, pct float64, msg string) {
		if progress != nil {
			progress(InstallProgress{
				Component: "ffmpeg",
				Name:      "ffmpeg",
				Stage:     stage,
				Percent:   pct,
				Message:   msg,
			})
		}
	}

	name, err := ffmpegAssetName()
	if err != nil {
		return err
	}

	asset := releaseAsset{Name: name, URL: ffmpegReleaseURL + name}
	if info, err := fetchRelease(ctx, ffmpegReleaseAPI, client); err == nil {
		for _, a := range info.Assets {
			if strings.EqualFold(a.Name, name) {
				asset = a
				break
			}
		}
	}
	// API 返回的是 github.com 直链，同样要走代理
	asset.URL = proxyURL(asset.URL)

	report(StageDownload, 0, "正在获取 ffmpeg 构建包…")
	tmp := filepath.Join(toolsDir, name+".download")
	defer os.Remove(tmp)

	sum, err := downloadAsset(ctx, asset, tmp, client, func(done, total int64) {
		pct := 0.0
		if total > 0 {
			pct = float64(done) / float64(total) * 100
		}
		report(StageDownload, pct, fmt.Sprintf("正在下载 ffmpeg… %.0f%%", pct))
	})
	if err != nil {
		return err
	}

	report(StageVerify, 0, "正在校验 ffmpeg…")
	if want := digestOf(asset); want != "" && !strings.EqualFold(sum, want) {
		return fmt.Errorf("文件校验失败（期望 %s，实际 %s）", want, sum)
	}

	report(StageInstall, 0, "正在解压 ffmpeg…")
	dst := FfmpegPath(toolsDir)
	binTmp := filepath.Join(toolsDir, ffmpegName()+".extract")
	if err := extractFfmpeg(tmp, name, binTmp); err != nil {
		os.Remove(binTmp)
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binTmp, 0o755); err != nil {
			os.Remove(binTmp)
			return err
		}
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		os.Remove(binTmp)
		return err
	}
	if err := os.Rename(binTmp, dst); err != nil {
		os.Remove(binTmp)
		return err
	}

	report(StageDone, 100, "ffmpeg 安装完成")
	return nil
}

// extractFfmpeg 从构建包里取出 ffmpeg 可执行文件。
//
// 构建包里的目录结构是 <包名>/bin/ffmpeg（Windows 是 ffmpeg.exe），
// 这里按文件名匹配，不依赖具体的目录层级。
func extractFfmpeg(archivePath, assetName, dst string) error {
	if strings.HasSuffix(assetName, ".zip") {
		return extractFromZip(archivePath, dst)
	}
	return extractFromTarXz(archivePath, dst)
}

// extractFromZip 从 zip 里取出 ffmpeg
func extractFromZip(archivePath, dst string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 ffmpeg 压缩包失败：%w", err)
	}
	defer r.Close()

	want := ffmpegName()
	for _, f := range r.File {
		if filepath.Base(f.Name) != want {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeBinary(dst, rc)
		rc.Close()
		return err
	}
	return fmt.Errorf("压缩包里没有找到 %s", want)
}

// extractFromTarXz 从 tar.xz 里取出 ffmpeg
func extractFromTarXz(archivePath, dst string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	xr, err := xz.NewReader(f)
	if err != nil {
		return fmt.Errorf("解压 ffmpeg 压缩包失败：%w", err)
	}
	tr := tar.NewReader(xr)
	want := ffmpegName()
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("解压 ffmpeg 压缩包失败：%w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != want {
			continue
		}
		return writeBinary(dst, tr)
	}
	return fmt.Errorf("压缩包里没有找到 %s", want)
}

// writeBinary 把内容写入目标文件（先写临时文件再改名）
func writeBinary(dst string, r io.Reader) error {
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

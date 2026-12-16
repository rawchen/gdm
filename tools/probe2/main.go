// 临时诊断：分享链接在「无 Referer」下的分块表现
package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"GDM/config"
)

func main() {
	share := os.Args[1]
	ua := config.DefaultUA

	noReferer := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 0 && via[0].Header.Get("Referer") == "" {
				req.Header.Del("Referer")
			}
			return nil
		},
	}
	noRedir := &http.Client{
		Timeout:       60 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := noRedir.Get(share)
	if err != nil {
		fmt.Println("取 Location 失败:", err)
		return
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()

	offsets := []int64{0, 482344960, 486539264, 490733568, 494927872, 500000000}
	for _, off := range offsets {
		fmt.Printf("偏移 %10d | 分享链接(无Referer): %-34s | 直连真实地址: %s\n",
			off,
			probe(noReferer, share, off, ua),
			probe(noReferer, loc, off, ua))
	}
}

func probe(client *http.Client, url string, off int64, ua string) string {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+1023))
	r, err := client.Do(req)
	if err != nil {
		return "ERR " + err.Error()
	}
	defer r.Body.Close()
	io.Copy(io.Discard, io.LimitReader(r.Body, 2048))
	return fmt.Sprintf("%d CR=%q len=%s", r.StatusCode, r.Header.Get("Content-Range"), r.Header.Get("Content-Length"))
}

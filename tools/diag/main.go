// 诊断工具：多连接并发下载速度对照
//
//	go run ./tools/diag -url "https://example.com/f.zip" -conns 8 -http1 -bufsize 524288
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	url := flag.String("url", "", "下载地址")
	conns := flag.Int("conns", 1, "并发连接数")
	http1 := flag.Bool("http1", false, "强制 HTTP/1.1（禁用 h2）")
	bufSize := flag.Int("bufsize", 0, "Transport 读缓冲大小，0 表示默认")
	seconds := flag.Int("seconds", 12, "测试时长")
	ua := flag.String("ua", "", "User-Agent")
	flag.Parse()

	if *url == "" {
		fmt.Println("必须指定 -url")
		os.Exit(1)
	}

	transport := &http.Transport{DisableCompression: true}
	if *http1 {
		transport.ForceAttemptHTTP2 = false
		transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}
	if *bufSize > 0 {
		transport.ReadBufferSize = *bufSize
	}
	client := &http.Client{Transport: transport}

	// 探测总大小
	total := int64(0)
	if req, err := http.NewRequest(http.MethodHead, *url, nil); err == nil {
		if resp, err := client.Do(req); err == nil {
			total = resp.ContentLength
			resp.Body.Close()
		}
	}
	if total <= 0 {
		total = 500 << 20
	}
	fmt.Printf("总大小: %.1f MB, 并发 %d, %s, 读缓冲 %d\n",
		float64(total)/(1024*1024), *conns, map[bool]string{true: "HTTP/1.1", false: "HTTP/2"}[*http1], *bufSize)

	var downloaded int64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	perConn := make([]int64, *conns)

	for i := 0; i < *conns; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			seg := total / int64(*conns)
			start := int64(idx) * seg
			end := start + seg - 1
			if idx == *conns-1 {
				end = total - 1
			}
			req, err := http.NewRequest(http.MethodGet, *url, nil)
			if err != nil {
				return
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
			if *ua != "" {
				req.Header.Set("User-Agent", *ua)
			}
			resp, err := client.Do(req)
			if err != nil {
				fmt.Printf("  连接 %d 请求失败: %v\n", idx, err)
				return
			}
			defer resp.Body.Close()
			fmt.Printf("  连接 %d: %s %s\n", idx, resp.Proto, resp.Status)
			buf := make([]byte, 512*1024)
			for {
				n, rerr := resp.Body.Read(buf)
				if n > 0 {
					atomic.AddInt64(&downloaded, int64(n))
					perConn[idx] += int64(n)
				}
				if rerr != nil {
					if rerr != io.EOF {
						fmt.Printf("  连接 %d 错误: %v\n", idx, rerr)
					}
					return
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		}(i)
	}

	start := time.Now()
	last := int64(0)
	lastTime := start
	for time.Since(start) < time.Duration(*seconds)*time.Second {
		time.Sleep(1 * time.Second)
		cur := atomic.LoadInt64(&downloaded)
		now := time.Now()
		fmt.Printf("  t=%2.0fs 累计=%7.1f MB 瞬时=%5.2f MB/s\n",
			now.Sub(start).Seconds(), float64(cur)/(1024*1024),
			float64(cur-last)/now.Sub(lastTime).Seconds()/(1024*1024))
		last, lastTime = cur, now
	}
	close(stop)
	wg.Wait()

	elapsed := time.Since(start).Seconds()
	fmt.Printf("\n总速率: %.2f MB/s（%.1f MB / %.0fs）\n",
		float64(downloaded)/(1024*1024)/elapsed, float64(downloaded)/(1024*1024), elapsed)
	fmt.Println("每连接:")
	for i, v := range perConn {
		fmt.Printf("  #%d: %.1f MB\n", i, float64(v)/(1024*1024))
	}
}

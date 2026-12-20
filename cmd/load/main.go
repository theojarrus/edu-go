// Fixed arrival rate HTTP client. Measure at the client including body reads.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	base := flag.String("base", "http://127.0.0.1:18080", "Ingress base URL")
	path := flag.String("path", "/analyze", "endpoint")
	rate := flag.Int("rate", 500, "scheduled requests per second")
	sec := flag.Int("sec", 300, "duration in seconds")
	flag.Parse()
	if *rate < 1 || *sec < 1 {
		flag.Usage()
		os.Exit(2)
	}
	n := *rate * *sec
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 128, MaxConnsPerHost: 128}}
	var wg sync.WaitGroup
	var hits, failed atomic.Int64
	elapsed := make([]float64, n)
	good := make([]bool, n)
	start := time.Now()
	fmt.Printf("start=%s path=%s target=%d/s duration=%ds\n", start.UTC().Format(time.RFC3339Nano), *path, *rate, *sec)
	for i := 0; i < n; i++ {
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / time.Duration(*rate))))
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var req *http.Request
			if *path == "/analyze" {
				x := 490 + (i*7)%21
				if i%500 == 250 {
					x += 170
				}
				body := fmt.Sprintf(`{"timestamp":%d,"cpu":35,"rps":%d}`, time.Now().UnixMilli(), x)
				req, _ = http.NewRequest("POST", *base+*path, bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
			} else {
				req, _ = http.NewRequest("GET", *base+*path, nil)
			}
			req.Host = "streamgo.local"
			t := time.Now()
			resp, err := c.Do(req)
			if err == nil {
				count, errRead := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				good[i] = resp.StatusCode == 200 && errRead == nil && count > 0
				if resp.Header.Get("X-Cache") == "HIT" {
					hits.Add(1)
				}
			}
			elapsed[i] = float64(time.Since(t)) / 1e6
			if !good[i] {
				failed.Add(1)
			}
		}(i)
	}
	wg.Wait()
	time.Sleep(time.Until(start.Add(time.Duration(*sec) * time.Second)))
	duration := time.Since(start).Seconds()
	up := 0
	var sum float64
	for i := 0; i < *sec; i++ {
		ok := 0
		for j := i * *rate; j < (i+1)**rate; j++ {
			if good[j] {
				ok++
			}
			sum += elapsed[j]
		}
		if ok == *rate {
			up++
		}
		fmt.Fprintf(os.Stderr, "%d,%d,%d\n", i+1, ok, *rate-ok)
	}
	slices.Sort(elapsed)
	q := func(p float64) float64 { return elapsed[int(math.Ceil(p*float64(n)))-1] }
	fmt.Printf("HTTP 200=%d errors=%d elapsed=%.3fs goodput=%.2f/s\n", int64(n)-failed.Load(), failed.Load(), duration, float64(int64(n)-failed.Load())/duration)
	fmt.Printf("ms mean=%.3f p50=%.3f p95=%.3f p99=%.3f max=%.3f\n", sum/float64(n), q(.5), q(.95), q(.99), q(1))
	fmt.Printf("error-free seconds=%d/%d cache_hits=%d\n", up, *sec, hits.Load())
	if failed.Load() > 0 {
		os.Exit(1)
	}
}

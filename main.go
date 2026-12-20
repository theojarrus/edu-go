package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
)

var (
	events    = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_events_total", Help: "Processed events."})
	anomalies = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_anomalies_total", Help: "Observations outside two sigma."})
	eligible  = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_scored_total", Help: "Full-window decisions."})
	latency   = promauto.NewHistogram(prometheus.HistogramOpts{Name: "stream_duration_seconds", Help: "Time in analyze handler.", Buckets: []float64{.00025, .0005, .001, .002, .003, .005, .01, .025, .05, .1, .25, .5, 1}})
	failures  = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_errors_total", Help: "Processing errors."})
	hits      = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_cache_hits_total", Help: "Summary cache hits."})
)

const listKey = "stream:rps"
const cacheKey = "stream:summary"

type job struct {
	ctx   context.Context
	event Event
	reply chan outcome
}
type outcome struct {
	result Result
	err    error
}
type service struct {
	db    *redis.Client
	queue chan job
}

// Redis serializes MULTI/EXEC across pods. All workers see one stream.
func (s *service) process(ctx context.Context, e Event) (Result, error) {
	tx := s.db.TxPipeline()
	previous := tx.LRange(ctx, listKey, 0, window-1)
	tx.LPush(ctx, listKey, *e.RPS)
	tx.LTrim(ctx, listKey, 0, history-1)
	if _, err := tx.Exec(ctx); err != nil {
		return Result{}, err
	}
	a, err := numbers(previous.Val())
	if err != nil {
		return Result{}, err
	}
	r := evaluate(a, *e.RPS)
	events.Inc()
	if r.Ready {
		eligible.Inc()
	}
	if r.Anomaly {
		anomalies.Inc()
	}
	return r, nil
}

func (s *service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-s.queue:
			value, err := s.process(j.ctx, j.event)
			j.reply <- outcome{value, err}
		}
	}
}

func unavailable(w http.ResponseWriter) {
	failures.Inc()
	http.Error(w, "unavailable", http.StatusServiceUnavailable)
}

func (s *service) analyze(w http.ResponseWriter, r *http.Request) {
	timer := prometheus.NewTimer(latency)
	defer timer.ObserveDuration()
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	var e Event
	if d.Decode(&e) != nil || d.Decode(&struct{}{}) != io.EOF ||
		e.Timestamp <= 0 || e.CPU == nil || *e.CPU < 0 || *e.CPU > 100 ||
		e.RPS == nil || *e.RPS < 0 || *e.RPS > 1e12 {
		http.Error(w, "invalid metric", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	j := job{ctx: ctx, event: e, reply: make(chan outcome, 1)}
	select {
	case s.queue <- j:
	default:
		unavailable(w)
		return
	}
	select {
	case out := <-j.reply:
		if out.err != nil {
			unavailable(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(out.result); err != nil {
			log.Print(err)
		}
	case <-ctx.Done():
		unavailable(w)
	}
}

// A read-only report can tolerate one second of staleness.
// Scoring never uses this snapshot, even during a cache hit.
func (s *service) summary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	bypass := r.URL.Query().Get("cache") == "off"
	w.Header().Set("Content-Type", "application/json")
	if !bypass {
		cached, err := s.db.Get(ctx, cacheKey).Bytes()
		if err == nil {
			hits.Inc()
			w.Header().Set("X-Cache", "HIT")
			w.Write(cached)
			return
		}
		if !errors.Is(err, redis.Nil) {
			unavailable(w)
			return
		}
	}
	raw, err := s.db.LRange(ctx, listKey, 0, history-1).Result()
	if err != nil {
		unavailable(w)
		return
	}
	a, err := numbers(raw)
	if err != nil {
		unavailable(w)
		return
	}
	n := len(a)
	if n == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var sum float64
	for _, x := range a {
		sum += x
	}
	slices.Sort(a)
	b, err := json.Marshal(Summary{n, sum / float64(n), a[(95*n-1)/100], a[n-1]})
	if err != nil {
		unavailable(w)
		return
	}
	if !bypass {
		if err := s.db.Set(ctx, cacheKey, b, time.Second).Err(); err != nil {
			log.Print(err)
		}
		w.Header().Set("X-Cache", "MISS")
	} else {
		w.Header().Set("X-Cache", "BYPASS")
	}
	w.Write(b)
}

func (s *service) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
	defer cancel()
	if err := s.db.Ping(ctx).Err(); err != nil {
		http.Error(w, "redis", 503)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /analyze", s.analyze)
	mux.HandleFunc("GET /summary", s.summary)
	mux.HandleFunc("GET /ready", s.ready)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

func main() {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer db.Close()
	s := &service{db: db, queue: make(chan job, 256)}
	workers, stop := context.WithCancel(context.Background())
	defer stop()
	for i := 0; i < 16; i++ {
		go s.worker(workers)
	}
	go func() { log.Print(http.ListenAndServe("127.0.0.1:6060", nil)) }()
	server := &http.Server{Addr: ":8080", Handler: s.routes(), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, done := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer done()
	exited := make(chan error, 1)
	go func() { exited <- server.ListenAndServe() }()
	log.Printf("listening :8080 workers=16 window=%d redis=%s", window, addr)
	select {
	case err := <-exited:
		log.Fatal(err)
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(drain); err != nil {
			log.Print(err)
		}
	}
}

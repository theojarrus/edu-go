package main

import (
	"math"
	"math/rand"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBoundary(t *testing.T) {
	a := make([]float64, window)
	for i := range a {
		a[i] = 9 + float64(2*(i%2))
	}
	r := evaluate(a, 12)
	if !r.Ready || r.Forecast != 10 || r.Sigma != 1 || r.Anomaly || *r.Z != 2 {
		t.Fatal(r)
	}
	if !evaluate(a, 7.99).Anomaly || !evaluate(a, 12.01).Anomaly {
		t.Fatal("outside")
	}
	if evaluate(a[:49], 999).Ready || evaluate(a[:49], 999).Anomaly {
		t.Fatal("warm-up")
	}
	clear(a)
	if evaluate(a, 0).Anomaly || !evaluate(a, 1).Anomaly {
		t.Fatal("flat window")
	}
}

func TestSynthetic(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	var a []float64
	var tp, fp, tn, fn, within int
	var absolute float64
	const total = 10000
	for i := 0; i < total+window; i++ {
		x := 500 + 12*math.Sin(float64(i)/150) + 14*rng.NormFloat64()
		spike := i >= window && (i-window)%100 == 75
		if spike {
			x += 160
		}
		r := evaluate(a, x)
		if r.Ready {
			absolute += math.Abs(r.Forecast - x)
			if math.Abs(r.Forecast-x) <= 0.1*x {
				within++
			}
			switch {
			case spike && r.Anomaly:
				tp++
			case spike:
				fn++
			case r.Anomaly:
				fp++
			default:
				tn++
			}
		}
		a = append(a, x)
		if len(a) > window {
			a = a[1:]
		}
	}
	fpr := 100 * float64(fp) / float64(fp+tn)
	t.Logf("seed=42 N=%d within10%%=%d (%.2f%%) MAE=%.3f", total, within, 100*float64(within)/total, absolute/total)
	t.Logf("TP=%d FP=%d TN=%d FN=%d FPR=%.3f%%", tp, fp, tn, fn, fpr)
	if within <= 7000 || fpr >= 10 || tp < 95 {
		t.Fatal("quality target missed")
	}
}

func TestInvalidJSON(t *testing.T) {
	s := &service{}
	for _, body := range []string{"{}", `{"timestamp":1,"cpu":101,"rps":4}`, `{"timestamp":1,"cpu":2,"rps":-1}`, `{"timestamp":1,"cpu":5,"rps":1}{}`} {
		w := httptest.NewRecorder()
		s.analyze(w, httptest.NewRequest("POST", "/analyze", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("%s: %d", body, w.Code)
		}
	}
}

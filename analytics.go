package main

import (
	"math"
	"strconv"
)

const window = 50
const history = 4096

type Event struct {
	Timestamp int64    `json:"timestamp"`
	CPU       *float64 `json:"cpu"`
	RPS       *float64 `json:"rps"`
}

type Result struct {
	Samples  int      `json:"samples"`
	Ready    bool     `json:"ready"`
	Forecast float64  `json:"forecast"`
	Sigma    float64  `json:"sigma"`
	Z        *float64 `json:"z"`
	Anomaly  bool     `json:"anomaly"`
}

// The caller reads the previous window BEFORE inserting the new observation.
// Welford's update avoids losing precision on a nearly constant signal.
func evaluate(prev []float64, x float64) Result {
	var mean, m2 float64
	for i, v := range prev {
		delta := v - mean
		mean += delta / float64(i+1)
		m2 += delta * (v - mean)
	}
	r := Result{Samples: len(prev), Forecast: mean, Ready: len(prev) == window}
	if len(prev) == 0 {
		return r
	}
	r.Sigma = math.Sqrt(m2 / float64(len(prev)))
	if !r.Ready {
		return r
	}
	if r.Sigma == 0 {
		r.Anomaly = x != mean
		return r
	}
	z := (x - mean) / r.Sigma
	if !math.IsInf(z, 0) {
		r.Z = &z
	}
	r.Anomaly = math.Abs(z) > 2
	return r
}

func numbers(raw []string) ([]float64, error) {
	a := make([]float64, len(raw))
	for i, s := range raw {
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, err
		}
		a[i] = n
	}
	return a, nil
}

type Summary struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean"`
	P95   float64 `json:"p95"`
	Max   float64 `json:"max"`
}

package agent

import (
	"net/http"
	"testing"
)

func BenchmarkFetchMetrics(b *testing.B) {
	a := Agent{Log: log}
	b.ReportAllocs()
	for b.Loop() {
		a.fetchMetrics()
	}
}

func BenchmarkSendBatch(b *testing.B) {
	a := Agent{Log: log}
	var batch []Metric
	for range 5 {
		batch = append(batch, a.fetchMetrics()...)
	}
	client := NewHTTPClient("http://metrics.test", "benchmark-key")
	client.SetTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.Body.Close()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
	}))
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		n, err := sendBatch(ctx, batch, client, log)
		if err != nil || n != int64(len(batch)) {
			b.Fatalf("sent %d of %d metrics: %v", n, len(batch), err)
		}
	}
}

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/k057ya/go-metrics/internal/agent"
	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/repository"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type routerTransport struct{ router http.Handler }

func (t routerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	rec := httptest.NewRecorder()
	t.router.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func BenchmarkMetricsPipeline(b *testing.B) {
	const key = "benchmark-key"
	const polls = 5
	ctx := b.Context()
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(io.Discard), zap.InfoLevel)).Sugar()
	storage, err := repository.NewMemStorage(ctx, "", false, time.Hour, log)
	if err != nil {
		b.Fatal(err)
	}
	client := agent.NewHTTPClient("http://metrics.test", key)
	client.SetTransport(routerTransport{newRouter(storage, key, log)})

	// Пять опросов за один отчёт. Имена повторяются, значения меняются.
	var batch []model.Metrics
	for poll := range polls {
		for i, id := range []string{
			"Alloc", "HeapAlloc", "HeapIdle", "HeapInuse", "HeapReleased", "HeapSys",
			"StackInuse", "StackSys", "GCSys", "MSpanSys", "NextGC", "Sys", "TotalAlloc",
			"FreeMemory", "TotalMemory",
		} {
			value := float64((i+1)*1048576 + poll*4096)
			batch = append(batch, model.Metrics{ID: id, MType: model.MetricsTypeGauge, Value: &value})
		}
		for core := range 16 {
			value := float64(core*5+poll) + 0.25
			id := "CPUutilization" + strconv.Itoa(core+1)
			batch = append(batch, model.Metrics{ID: id, MType: model.MetricsTypeGauge, Value: &value})
		}
		batch = append(batch, model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))})
	}
	body, err := json.Marshal(batch)
	if err != nil {
		b.Fatal(err)
	}

	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		resp, err := client.RequestContext(ctx, "/updates", body)
		if err != nil {
			b.Fatal(err)
		}
		if resp.StatusCode() != http.StatusOK || len(resp.Body()) == 0 {
			b.Fatalf("unexpected response: %s %s", resp.Status(), resp.Body())
		}
	}
	count, err := storage.Get(ctx, "PollCount")
	if err != nil || count.Delta == nil || *count.Delta != int64(b.N)*polls {
		b.Fatalf("unexpected PollCount: %s, error: %v", count.StringValue(), err)
	}
}

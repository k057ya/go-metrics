package repository

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/k057ya/go-metrics/internal/model"
	"go.uber.org/zap"
)

func BenchmarkMemStorage(b *testing.B) {
	ctx := b.Context()
	storage := &MemStorage{data: make(map[string]model.Metrics), log: zap.NewNop().Sugar()}
	counter := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}
	batch := []model.Metrics{counter}
	for core := range 32 {
		value := float64(core)*2.5 + 0.25
		id := "CPUutilization" + strconv.Itoa(core+1)
		batch = append(batch, model.Metrics{ID: id, MType: model.MetricsTypeGauge, Value: &value})
	}
	if _, err := storage.BatchUpdate(ctx, batch); err != nil {
		b.Fatal(err)
	}

	b.Run("Get", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := storage.Get(ctx, counter.ID); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Update", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := storage.Update(ctx, counter.ID, counter); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("BatchUpdate", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			updated, err := storage.BatchUpdate(ctx, batch)
			if err != nil || len(updated) != len(batch) {
				b.Fatalf("updated %d of %d metrics: %v", len(updated), len(batch), err)
			}
		}
	})
	b.Run("BatchUpdateSync", func(b *testing.B) {
		path := filepath.Join(b.TempDir(), "metrics.json")
		syncStorage, err := NewMemStorage(ctx, path, false, 0, storage.log)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			updated, err := syncStorage.BatchUpdate(ctx, batch)
			if err != nil || len(updated) != len(batch) {
				b.Fatalf("updated %d of %d metrics: %v", len(updated), len(batch), err)
			}
		}
	})
	b.Run("List", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			metrics, err := storage.List(ctx)
			if err != nil || len(metrics) != len(batch) {
				b.Fatalf("listed %d of %d metrics: %v", len(metrics), len(batch), err)
			}
		}
	})
}

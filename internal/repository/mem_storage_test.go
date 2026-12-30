package repository

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestMemStorageCloseSavesLastUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		storage, err := NewMemStorage(ctx, path, false, time.Minute, zap.NewNop().Sugar())
		require.NoError(t, err)
		metric := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}
		_, err = storage.Update(t.Context(), metric.ID, metric)
		require.NoError(t, err)
		time.Sleep(time.Minute)
		synctest.Wait()
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.JSONEq(t, `[{"id":"PollCount","type":"counter","delta":1}]`, string(data))

		// После сигнала фоновое сохранение остановлено, а активный запрос ещё может записать метрику.
		cancel()
		synctest.Wait()
		_, err = storage.Update(t.Context(), metric.ID, metric)
		require.NoError(t, err)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		beforeClose, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, data, beforeClose)

		require.NoError(t, storage.Close())
		data, err = os.ReadFile(path)
		require.NoError(t, err)
		require.JSONEq(t, `[{"id":"PollCount","type":"counter","delta":2}]`, string(data))
	})
}

func TestMemStorageClosePreservesExistingBackupWithoutUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	const previous = `[{"id":"Alloc","type":"gauge","value":42}]`
	require.NoError(t, os.WriteFile(path, []byte(previous), 0o600))
	storage, err := NewMemStorage(t.Context(), path, false, time.Hour, zap.NewNop().Sugar())
	require.NoError(t, err)
	require.NoError(t, storage.Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, previous, string(data))
}

func TestMemStorageBatchUpdate(t *testing.T) {
	storage := &MemStorage{data: make(map[string]model.Metrics), log: zap.NewNop().Sugar()}
	invalid := model.Metrics{ID: "Alloc", MType: model.MetricsTypeGauge}
	counter := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}

	updated, err := storage.BatchUpdate(t.Context(), []model.Metrics{invalid})
	require.NoError(t, err)
	require.Nil(t, updated)

	updated, err = storage.BatchUpdate(t.Context(), []model.Metrics{counter, invalid, counter})
	require.NoError(t, err)
	require.Len(t, updated, 2)
	require.Equal(t, int64(1), *updated[0].Delta)
	require.Equal(t, int64(2), *updated[1].Delta)
}

func TestMemStorageBatchUpdateSyncBackup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "metrics.json")
	log := zap.NewNop().Sugar()
	storage, err := NewMemStorage(ctx, path, false, 0, log)
	require.NoError(t, err)

	invalid := model.Metrics{ID: "Invalid", MType: model.MetricsTypeGauge}
	for _, batch := range [][]model.Metrics{nil, {invalid}} {
		updated, err := storage.BatchUpdate(ctx, batch)
		require.NoError(t, err)
		require.Nil(t, updated)
		require.NoFileExists(t, path)
	}

	counter := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}
	conflict := model.Metrics{ID: counter.ID, MType: model.MetricsTypeGauge, Value: new(1.0)}
	gauge := model.Metrics{ID: "Alloc", MType: model.MetricsTypeGauge, Value: new(12.5)}
	updated, err := storage.BatchUpdate(ctx, []model.Metrics{counter, invalid, conflict, gauge, counter})
	require.NoError(t, err)
	total := counter
	total.Delta = new(int64(2))
	require.Equal(t, []model.Metrics{counter, gauge, total}, updated)

	restored, err := NewMemStorage(ctx, path, true, 0, log)
	require.NoError(t, err)
	saved, err := restored.List(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []model.Metrics{total, gauge}, saved)
}

func TestMemStorageBatchUpdateBackupError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	const previous = "[]"
	require.NoError(t, os.WriteFile(path, []byte(previous), 0o600))
	storage, err := NewMemStorage(t.Context(), path, false, 0, zap.NewNop().Sugar())
	require.NoError(t, err)

	// Второе значение нельзя записать в JSON. Если бы бэкап выполнялся после
	// каждой метрики, первая уже попала бы в файл до ошибки сериализации.
	batch := []model.Metrics{
		{ID: "Alloc", MType: model.MetricsTypeGauge, Value: new(12.5)},
		{ID: "HeapAlloc", MType: model.MetricsTypeGauge, Value: new(math.Inf(1))},
	}
	updated, err := storage.BatchUpdate(t.Context(), batch)
	require.Error(t, err)
	require.Equal(t, batch, updated)
	actual, err := storage.List(t.Context())
	require.NoError(t, err)
	require.ElementsMatch(t, batch, actual)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, previous, string(data))
}

func TestMemStorageConcurrentBatches(t *testing.T) {
	storage := &MemStorage{data: make(map[string]model.Metrics), log: zap.NewNop().Sugar()}
	batch := make([]model.Metrics, 64)
	for i := range batch {
		batch[i] = model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}
	}
	var results [8][]model.Metrics
	var errs [len(results)]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		wg.Go(func() {
			<-start
			results[i], errs[i] = storage.BatchUpdate(t.Context(), batch)
		})
	}
	close(start)
	wg.Wait()

	// Внутри пакета значения счётчика идут подряд, без вклинивания других пакетов.
	for i, updated := range results {
		require.NoError(t, errs[i])
		require.Len(t, updated, len(batch))
		for j, m := range updated {
			require.Equal(t, *updated[0].Delta+int64(j), *m.Delta)
		}
	}
	final, err := storage.Get(t.Context(), "PollCount")
	require.NoError(t, err)
	require.Equal(t, int64(len(batch)*len(results)), *final.Delta)
}

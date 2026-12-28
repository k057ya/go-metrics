package repository

import (
	"context"
	"os"
	"path/filepath"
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

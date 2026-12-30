package repository

import (
	"testing"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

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

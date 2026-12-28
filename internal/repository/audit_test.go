package repository

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/requestcontext"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type auditEvents chan AuditEvent

func (events auditEvents) WriteEvent(event AuditEvent) error {
	events <- event
	return nil
}

func TestAuditableStorageMissingIP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		core, logs := observer.New(zap.WarnLevel)
		log := zap.New(core).Sugar()
		base := &MemStorage{data: make(map[string]model.Metrics), log: log}
		storage := &AuditableStorage{Storage: base, Log: log}
		events := make(auditEvents, 2)
		storage.AddListener(events)
		counter := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}

		_, err := storage.Update(t.Context(), counter.ID, counter)
		require.NoError(t, err)
		ctx := requestcontext.WithClientIP(t.Context(), "")
		_, err = storage.BatchUpdate(ctx, []model.Metrics{counter})
		require.NoError(t, err)
		synctest.Wait()

		require.Empty(t, events)
		require.Equal(t, 2, logs.Len())
		saved, err := storage.Get(ctx, counter.ID)
		require.NoError(t, err)
		require.Equal(t, int64(2), *saved.Delta)
	})
}

func TestAuditableStorageBatchEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := zap.NewNop().Sugar()
		base := &MemStorage{data: make(map[string]model.Metrics), log: log}
		storage := &AuditableStorage{Storage: base, Log: log}
		events := make(auditEvents, 2)
		storage.AddListener(events)
		ctx := requestcontext.WithClientIP(t.Context(), "::1")
		invalid := model.Metrics{ID: "Alloc", MType: model.MetricsTypeGauge}
		valid := model.Metrics{ID: "HeapAlloc", MType: model.MetricsTypeGauge, Value: new(12.5)}

		_, err := storage.BatchUpdate(ctx, nil)
		require.NoError(t, err)
		_, err = storage.BatchUpdate(ctx, []model.Metrics{invalid})
		require.NoError(t, err)
		synctest.Wait()
		require.Empty(t, events)

		_, err = storage.BatchUpdate(ctx, []model.Metrics{invalid, valid})
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, events, 1)
		require.Equal(t, AuditEvent{Time: time.Now().Unix(), Updated: []string{valid.ID}, IP: "::1"}, <-events)
	})
}

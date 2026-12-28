package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/requestcontext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type auditEvents chan AuditEvent

func (events auditEvents) WriteEvent(ctx context.Context, event AuditEvent) error {
	select {
	case events <- event:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Возвращаем непустой результат даже при ошибке, как при сбое записи резервной копии.
type pendingAuditStorage struct {
	Storage
	result <-chan error
}

func (s pendingAuditStorage) Update(_ context.Context, _ string, m model.Metrics) (model.Metrics, error) {
	return m, <-s.result
}

func (s pendingAuditStorage) BatchUpdate(_ context.Context, batch []model.Metrics) ([]model.Metrics, error) {
	return batch, <-s.result
}

func TestAuditableStorageNotifiesOnlyAfterSuccessfulWrite(t *testing.T) {
	writeErr := errors.New("storage write failed")
	for _, tt := range []struct {
		name  string
		batch bool
		err   error
	}{
		{name: "update"},
		{name: "update error", err: writeErr},
		{name: "batch", batch: true},
		{name: "batch error", batch: true, err: writeErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				result := make(chan error, 1)
				storage := &AuditableStorage{Storage: pendingAuditStorage{result: result}}
				events := make(auditEvents, 2)
				storage.AddListener(events)
				const ip = "192.0.2.15"
				ctx := requestcontext.WithClientIP(t.Context(), ip)
				m := model.Metrics{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))}
				done := make(chan error, 1)
				go func() {
					var err error
					if tt.batch {
						_, err = storage.BatchUpdate(ctx, []model.Metrics{m})
					} else {
						_, err = storage.Update(ctx, m.ID, m)
					}
					done <- err
				}()

				synctest.Wait()
				assert.Empty(t, done)
				assert.Empty(t, events)
				// Сдвигаем виртуальные часы, чтобы отличить время записи от начала запроса.
				time.Sleep(time.Second)
				result <- tt.err
				assert.ErrorIs(t, <-done, tt.err)
				require.NoError(t, storage.Shutdown(t.Context()))
				if tt.err != nil {
					require.Empty(t, events)
					return
				}
				require.Len(t, events, 1)
				require.Equal(t, AuditEvent{Time: time.Now().Unix(), Updated: []string{m.ID}, IP: ip}, <-events)
			})
		})
	}
}

func TestAuditableStorageDeliversBatchToFileAndHTTP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	synctest.Test(t, func(t *testing.T) {
		file, err := NewFileAuditListener(path)
		require.NoError(t, err)
		defer func() { assert.NoError(t, file.Close()) }()
		receiver, err := NewHTTPAuditListener("http://receiver.test/audit")
		require.NoError(t, err)
		var bodies []string
		receiver.client.Transport = auditTransport(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			bodies = append(bodies, string(body))
			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
		})

		base := &MemStorage{data: make(map[string]model.Metrics), log: zap.NewNop().Sugar()}
		storage := &AuditableStorage{Storage: base}
		storage.AddListener(file)
		storage.AddListener(receiver)
		ctx := requestcontext.WithClientIP(t.Context(), "2001:db8::1")
		_, err = storage.BatchUpdate(ctx, []model.Metrics{
			{ID: "Alloc", MType: model.MetricsTypeGauge, Value: new(12.5)},
			{ID: "Invalid", MType: model.MetricsTypeGauge},
			{ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(1))},
		})
		assert.NoError(t, err)
		require.NoError(t, storage.Shutdown(t.Context()))

		want := fmt.Sprintf(`{"ts":%d,"metrics":["Alloc","PollCount"],"ip_address":"2001:db8::1"}`, time.Now().Unix())
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.JSONEq(t, want, string(data))
		require.Len(t, bodies, 1)
		require.JSONEq(t, want, bodies[0])
	})
}

func TestAuditableStorageListenerFailure(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	log := zap.New(core).Sugar()
	base := &MemStorage{data: make(map[string]model.Metrics), log: log}
	storage := &AuditableStorage{Storage: base, Log: log}
	receiver, err := NewHTTPAuditListener("http://receiver.test/audit")
	require.NoError(t, err)
	var attempts int
	receiver.client.Transport = auditTransport(func(*http.Request) (*http.Response, error) {
		attempts++
		if attempts == 1 {
			return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})
	events := make(auditEvents, 2)
	storage.AddListener(receiver)
	storage.AddListener(events)
	ctx := requestcontext.WithClientIP(t.Context(), "192.0.2.15")
	for _, id := range []string{"Alloc", "HeapAlloc"} {
		_, err := storage.Update(ctx, id, model.Metrics{ID: id, MType: model.MetricsTypeGauge, Value: new(1.0)})
		assert.NoError(t, err)
	}
	require.NoError(t, storage.Shutdown(t.Context()))
	require.Equal(t, 2, attempts)
	require.Equal(t, 1, logs.FilterMessage("unable to write audit event").Len())
	require.Len(t, events, 2)
	require.Equal(t, []string{"Alloc"}, (<-events).Updated)
	require.Equal(t, []string{"HeapAlloc"}, (<-events).Updated)
}

func TestAuditableStorageMissingIP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		core, logs := observer.New(zap.WarnLevel)
		log := zap.New(core).Sugar()
		base := &MemStorage{data: make(map[string]model.Metrics), log: log}
		storage := &AuditableStorage{Storage: base, Log: log}
		events := make(auditEvents, 2)
		storage.AddListener(events)
		defer storage.Shutdown(t.Context())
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
		defer storage.Shutdown(t.Context())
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

func TestAuditableStorageIndependentQueues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		core, logs := observer.New(zap.WarnLevel)
		log := zap.New(core).Sugar()
		base := &MemStorage{data: make(map[string]model.Metrics), log: log}
		storage := &AuditableStorage{Storage: base, Log: log}
		slow, fast := make(auditEvents), make(auditEvents)
		storage.AddListener(slow)
		storage.AddListener(fast)
		ctx, cancel := context.WithCancel(requestcontext.WithClientIP(t.Context(), "::1"))
		defer cancel()

		// У медленного подписчика одно событие в работе и полная очередь.
		// Следующее событие должен пропустить только он.
		for i := range auditQueueSize + 2 {
			m := model.Metrics{ID: strconv.Itoa(i), MType: model.MetricsTypeGauge, Value: new(1.0)}
			_, err := storage.Update(ctx, m.ID, m)
			require.NoError(t, err)
			require.Equal(t, []string{m.ID}, (<-fast).Updated)
			if i == 0 {
				synctest.Wait()
			}
		}
		require.Equal(t, 1, logs.FilterMessage("audit queue full, dropping event").Len())
		cancel() // Завершение исходного запроса не отменяет доставку.

		done := make(chan error, 1)
		go func() { done <- storage.Shutdown(t.Context()) }()
		synctest.Wait()
		require.Empty(t, done)
		for i := range auditQueueSize + 1 {
			require.Equal(t, []string{strconv.Itoa(i)}, (<-slow).Updated)
		}
		require.NoError(t, <-done)
		require.NoError(t, storage.Shutdown(t.Context()))
	})
}

func TestAuditableStorageShutdownCancelsHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener, err := NewHTTPAuditListener("http://receiver.test/audit")
		require.NoError(t, err)
		var attempts int
		var requestErr error
		listener.client.Transport = auditTransport(func(req *http.Request) (*http.Response, error) {
			attempts++
			<-req.Context().Done()
			requestErr = req.Context().Err()
			return nil, requestErr
		})
		storage := &AuditableStorage{}
		storage.AddListener(listener)
		ctx := requestcontext.WithClientIP(t.Context(), "::1")
		metrics := []model.Metrics{{ID: "Alloc"}}
		storage.notify(ctx, metrics)
		storage.notify(ctx, metrics)
		synctest.Wait()
		require.Equal(t, 1, attempts)

		stop, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.ErrorIs(t, storage.Shutdown(stop), context.DeadlineExceeded)
		require.NoError(t, storage.Shutdown(t.Context()))
		require.ErrorIs(t, requestErr, context.Canceled)
		storage.notify(ctx, metrics)
		require.Equal(t, 1, attempts)
	})
}

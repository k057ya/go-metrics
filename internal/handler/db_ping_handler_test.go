package handler_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/k057ya/go-metrics/internal/handler"
	"github.com/k057ya/go-metrics/internal/repository"
	"github.com/stretchr/testify/require"
)

type pingStorage struct {
	repository.Storage
	err error
}

func (s pingStorage) Ping(context.Context) error { return s.err }

func TestPingDBWithAudit(t *testing.T) {
	for _, tt := range []struct {
		name    string
		storage repository.Storage
		status  int
		body    string
	}{
		{"available", pingStorage{}, http.StatusOK, ""},
		{"unavailable", pingStorage{err: context.DeadlineExceeded}, http.StatusInternalServerError, "database is unavailable\n"},
		{"not configured", &repository.MemStorage{}, http.StatusInternalServerError, "database storage is not configured\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			storage := &repository.AuditableStorage{Storage: &repository.AuditableStorage{Storage: tt.storage}}
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			resp := httptest.NewRecorder()
			handler.PingDB(resp, req, storage)
			require.Equal(t, tt.status, resp.Code)
			require.Equal(t, tt.body, resp.Body.String())
		})
	}
}

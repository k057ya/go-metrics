package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-resty/resty/v2"
	"github.com/k057ya/go-metrics/internal/agent"
	"github.com/k057ya/go-metrics/internal/repository"
	"github.com/k057ya/go-metrics/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestRouterMetricsWithSignatureKey(t *testing.T) {
	const key = "test-key"
	log := zap.NewNop().Sugar()
	tests := []struct {
		name       string
		gzip       bool
		acceptGzip bool
		clientKey  string
	}{
		{name: "unsigned"},
		{name: "unsigned gzip response", acceptGzip: true},
		{name: "unsigned gzip request and response", gzip: true, acceptGzip: true},
		{name: "signed gzip", gzip: true, acceptGzip: true, clientKey: key},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			storage, err := repository.NewMemStorage(context.Background(), filepath.Join(t.TempDir(), "metrics.json"), false, 0, log)
			require.NoError(t, err)
			server := httptest.NewServer(newRouter(storage, key, log))
			t.Cleanup(server.Close)
			client := resty.New().
				SetBaseURL(server.URL).
				SetHeader("Content-Type", "application/json").
				SetHeader("Accept-Encoding", "gzip")
			if test.gzip {
				client = agent.NewHTTPClient(server.URL, test.clientKey).Client
			}
			if !test.acceptGzip {
				client.SetHeader("Accept-Encoding", "identity")
			}

			request := func(path string, body string, wantStatus int) []byte {
				t.Helper()
				response, err := client.R().SetBody([]byte(body)).Post(path)
				require.NoError(t, err)
				require.Equal(t, wantStatus, response.StatusCode(), "response: %s", response.Body())
				assert.Equal(t, service.GenSignatureBase64(response.Body(), key), response.Header().Get("HashSHA256"))
				if wantStatus == http.StatusOK {
					assert.Contains(t, response.Header().Get("Content-Type"), "application/json")
				}
				if test.acceptGzip {
					assert.Equal(t, "gzip", response.Header().Get("Content-Encoding"))
				} else {
					assert.Empty(t, response.Header().Get("Content-Encoding"))
				}
				return response.Body()
			}

			request("/value/", `{"id":"PollCount","type":"counter"}`, http.StatusNotFound)
			request("/update/", `{"id":"PollCount","type":"counter","delta":1}`, http.StatusOK)
			request("/update/", `{"id":"PollCount","type":"counter","delta":2}`, http.StatusOK)
			body := request("/value/", `{"id":"PollCount","type":"counter"}`, http.StatusOK)
			assert.JSONEq(t, `{"id":"PollCount","type":"counter","delta":3}`, string(body))

			request("/update/", `{"id":"Alloc","type":"gauge","value":12.5}`, http.StatusOK)
			body = request("/value/", `{"id":"Alloc","type":"gauge"}`, http.StatusOK)
			assert.JSONEq(t, `{"id":"Alloc","type":"gauge","value":12.5}`, string(body))

			request("/updates", `[{"id":"PollCount","type":"counter","delta":4},{"id":"Alloc","type":"gauge","value":25}]`, http.StatusOK)
			body = request("/value/", `{"id":"PollCount","type":"counter"}`, http.StatusOK)
			assert.JSONEq(t, `{"id":"PollCount","type":"counter","delta":7}`, string(body))
			body = request("/value/", `{"id":"Alloc","type":"gauge"}`, http.StatusOK)
			assert.JSONEq(t, `{"id":"Alloc","type":"gauge","value":25}`, string(body))
		})
	}
}

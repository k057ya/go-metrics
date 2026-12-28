package repository

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileAuditListenerConcurrentAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	const previous = `{"metrics":["existing"]}`
	require.NoError(t, os.WriteFile(path, []byte(previous), 0o600))
	listener := NewFileAuditListener(path)

	events := make([]AuditEvent, 16)
	var wg sync.WaitGroup
	for i := range events {
		events[i] = AuditEvent{
			Time:    int64(i),
			Updated: []string{"metric\n" + strconv.Itoa(i)},
			IP:      "127.0.0.1",
		}
		wg.Go(func() {
			assert.NoError(t, listener.WriteEvent(events[i]))
		})
	}
	wg.Wait()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(data), "\n")
	require.Len(t, lines, len(events)+2)
	assert.Equal(t, previous, lines[0])
	assert.Empty(t, lines[len(lines)-1])
	got := make([]AuditEvent, len(events))
	for i := range got {
		require.NoError(t, json.Unmarshal([]byte(lines[i+1]), &got[i]))
	}
	assert.ElementsMatch(t, events, got)
}

func TestHTTPAuditListener(t *testing.T) {
	event := AuditEvent{
		Time:    42,
		Updated: []string{"Alloc", "PollCount"},
		IP:      "::1",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"ts":42,"metrics":["Alloc","PollCount"],"ip_address":"::1"}`, string(body))
		if r.URL.Path == "/unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		assert.Equal(t, "/audit", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	require.NoError(t, NewHTTPAuditListener(server.URL+"/audit").WriteEvent(event))
	require.ErrorContains(t, NewHTTPAuditListener(server.URL+"/unavailable").WriteEvent(event), "503")
}

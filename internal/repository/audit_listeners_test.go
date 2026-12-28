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

func TestNewFileAuditListenerOpenError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "audit.jsonl")
	listener, err := NewFileAuditListener(path)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Nil(t, listener)
}

func TestFileAuditListenerKeepsFileOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	listener, err := NewFileAuditListener(path)
	require.NoError(t, err)

	// После переименования запись должна идти в тот же открытый файл.
	moved := path + ".moved"
	require.NoError(t, os.Rename(path, moved))
	event := AuditEvent{Time: 42, Updated: []string{"Alloc"}, IP: "127.0.0.1"}
	require.NoError(t, listener.WriteEvent(event))
	require.NoError(t, listener.Close())
	require.ErrorIs(t, listener.WriteEvent(event), os.ErrClosed)
	require.NoFileExists(t, path)
	data, err := os.ReadFile(moved)
	require.NoError(t, err)
	require.JSONEq(t, `{"ts":42,"metrics":["Alloc"],"ip_address":"127.0.0.1"}`, string(data))
}

func TestFileAuditListenerConcurrentAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	const previous = `{"metrics":["existing"]}`
	require.NoError(t, os.WriteFile(path, []byte(previous), 0o600))
	listener, err := NewFileAuditListener(path)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, listener.Close()) })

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

func TestNewHTTPAuditListener(t *testing.T) {
	for _, rawURL := range []string{
		"", "/audit", "receiver.test/audit", "//receiver.test/audit",
		"ftp://receiver.test/audit", "http:///audit", "https://:8080/audit",
		"http://bad host/audit", "http://localhost:bad", "http://localhost:65536",
		"http://localhost:0", "http://[::1",
	} {
		listener, err := NewHTTPAuditListener(rawURL)
		assert.Error(t, err, "URL %q", rawURL)
		assert.Nil(t, listener, "URL %q", rawURL)
	}
	for _, rawURL := range []string{
		"http://localhost:8080/audit", "https://receiver.test/events?source=metrics", "http://[::1]:8000",
	} {
		listener, err := NewHTTPAuditListener(rawURL)
		assert.NoError(t, err, "URL %q", rawURL)
		assert.NotNil(t, listener, "URL %q", rawURL)
	}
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

	listener, err := NewHTTPAuditListener(server.URL + "/audit")
	require.NoError(t, err)
	require.NoError(t, listener.WriteEvent(event))

	unavailable, err := NewHTTPAuditListener(server.URL + "/unavailable")
	require.NoError(t, err)
	require.ErrorContains(t, unavailable.WriteEvent(event), "503")
}

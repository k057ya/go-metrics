package repository

import (
	"context"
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
	"testing/synctest"
	"time"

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
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, listener.WriteEvent(ctx, event), context.Canceled)
	require.NoError(t, listener.WriteEvent(t.Context(), event))
	require.NoError(t, listener.Close())
	require.ErrorIs(t, listener.WriteEvent(t.Context(), event), os.ErrClosed)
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
			assert.NoError(t, listener.WriteEvent(t.Context(), events[i]))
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
		if r.URL.Path == "/forbidden" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		assert.Equal(t, "/audit", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	listener, err := NewHTTPAuditListener(server.URL + "/audit")
	require.NoError(t, err)
	require.NoError(t, listener.WriteEvent(t.Context(), event))

	forbidden, err := NewHTTPAuditListener(server.URL + "/forbidden")
	require.NoError(t, err)
	require.ErrorContains(t, forbidden.WriteEvent(t.Context(), event), "403")
}

type auditTransport func(*http.Request) (*http.Response, error)

func (transport auditTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return transport(req)
}

func TestHTTPAuditListenerRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener, err := NewHTTPAuditListener("https://receiver.test/audit")
		require.NoError(t, err)
		event := AuditEvent{Time: 42, Updated: []string{"Alloc"}, IP: "::1"}
		start := time.Now()
		var attempts []time.Duration
		listener.client.Transport = auditTransport(func(req *http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Since(start))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"ts":42,"metrics":["Alloc"],"ip_address":"::1"}`, string(body))
			switch len(attempts) {
			case 1:
				return nil, io.ErrUnexpectedEOF
			case 2:
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}, nil
			case 3:
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			default:
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			}
		})
		require.NoError(t, listener.WriteEvent(t.Context(), event))
		require.Equal(t, []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond, 1750 * time.Millisecond}, attempts)
	})
}

func TestHTTPAuditListenerRetryLimits(t *testing.T) {
	for _, tt := range []struct {
		status   int
		attempts int
	}{
		{http.StatusBadRequest, 1},
		{http.StatusTooManyRequests, 4},
		{http.StatusServiceUnavailable, 4},
	} {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				listener, err := NewHTTPAuditListener("http://receiver.test/audit")
				require.NoError(t, err)
				var attempts int
				listener.client.Transport = auditTransport(func(*http.Request) (*http.Response, error) {
					attempts++
					return &http.Response{StatusCode: tt.status, Body: http.NoBody}, nil
				})
				err = listener.WriteEvent(t.Context(), AuditEvent{})
				require.ErrorContains(t, err, strconv.Itoa(tt.status))
				require.Equal(t, tt.attempts, attempts)
			})
		})
	}
}

func TestHTTPAuditListenerCancelDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener, err := NewHTTPAuditListener("http://receiver.test/audit")
		require.NoError(t, err)
		var attempts int
		listener.client.Transport = auditTransport(func(*http.Request) (*http.Response, error) {
			attempts++
			return nil, io.EOF
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(100*time.Millisecond, cancel)
		start := time.Now()
		require.ErrorIs(t, listener.WriteEvent(ctx, AuditEvent{}), context.Canceled)
		require.Equal(t, 100*time.Millisecond, time.Since(start))
		require.Equal(t, 1, attempts)
	})
}

func TestHTTPAuditListenerTotalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener, err := NewHTTPAuditListener("http://receiver.test/audit")
		require.NoError(t, err)
		var attempts int
		listener.client.Transport = auditTransport(func(req *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, io.EOF
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		start := time.Now()
		require.ErrorIs(t, listener.WriteEvent(t.Context(), AuditEvent{}), context.DeadlineExceeded)
		require.Equal(t, 10*time.Second, time.Since(start))
		require.Equal(t, 2, attempts)
	})
}

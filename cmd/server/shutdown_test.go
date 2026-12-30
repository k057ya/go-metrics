package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestServeShutdown(t *testing.T) {
	for _, tt := range []struct {
		name    string
		timeout time.Duration
		stalled bool
	}{
		{name: "finish active request", timeout: 2 * time.Second},
		{name: "close stalled connection", timeout: 50 * time.Millisecond, stalled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stopping := make(chan struct{})
			finished := make(chan struct{})
			server := &http.Server{}
			defer server.Close()
			server.RegisterOnShutdown(func() { close(stopping) })
			server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				cancel() // Сигнал приходит во время обработки запроса.
				select {
				case <-stopping:
				case <-r.Context().Done():
					return
				}
				if tt.stalled {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})

			done := make(chan error, 1)
			go func() { done <- serve(ctx, server, ln, tt.timeout) }()
			client := &http.Client{Timeout: 3 * time.Second}
			resp, err := client.Get("http://" + ln.Addr().String())
			if resp != nil {
				resp.Body.Close()
			}
			if tt.stalled {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, http.StatusNoContent, resp.StatusCode)
			}
			select {
			case err := <-done:
				if tt.stalled {
					require.ErrorIs(t, err, context.DeadlineExceeded)
				} else {
					require.NoError(t, err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("server did not stop")
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("handler did not stop")
			}
		})
	}
}

func TestServeReportsListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())
	require.ErrorIs(t, serve(t.Context(), &http.Server{}, ln, time.Second), net.ErrClosed)
}

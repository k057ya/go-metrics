package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/k057ya/go-metrics/internal/compression"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestGzipIndependentStreams(t *testing.T) {
	var writers compression.WriterCache
	echo := Compress(zap.NewNop().Sugar())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, r.Body); err != nil {
			t.Error(err)
		}
	}))

	for worker := range 4 {
		t.Run(strconv.Itoa(worker), func(t *testing.T) {
			t.Parallel()
			for i := range 10 {
				want := strings.Repeat(t.Name(), i*100+1)
				var buf bytes.Buffer
				zw := writers.Acquire(&buf)
				_, err := io.WriteString(zw, want)
				require.NoError(t, err)
				require.NoError(t, writers.Release(zw))

				req := httptest.NewRequest(http.MethodPost, "/updates", &buf)
				req.Header.Set("Content-Encoding", "gzip")
				req.Header.Set("Accept-Encoding", "gzip")
				rec := httptest.NewRecorder()
				echo.ServeHTTP(rec, req)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))

				zr, err := gzip.NewReader(rec.Body)
				require.NoError(t, err)
				got, err := io.ReadAll(zr)
				require.NoError(t, err)
				require.NoError(t, zr.Close())
				require.Equal(t, want, string(got))
			}
		})
	}
}

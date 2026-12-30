package middleware

import (
	"bufio"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/k057ya/go-metrics/internal/compression"
	"go.uber.org/zap"
)

type compressedWriter struct {
	w  http.ResponseWriter
	zw *gzip.Writer
}

func (c compressedWriter) Header() http.Header {
	return c.w.Header()
}

func (c compressedWriter) Write(bytes []byte) (int, error) {
	return c.zw.Write(bytes)
}

func (c compressedWriter) WriteHeader(statusCode int) {
	c.w.Header().Set("Content-Encoding", "gzip")
	c.w.WriteHeader(statusCode)
}

type compressedReader struct {
	gzip.Reader
	input bufio.Reader
}

func Compress(log *zap.SugaredLogger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return compress(next, log)
	}
}

func compress(next http.Handler, log *zap.SugaredLogger) http.Handler {
	var writers compression.WriterCache
	var idleReader atomic.Pointer[compressedReader]
	compressFn := func(w http.ResponseWriter, r *http.Request) {

		ow := w

		contentType := r.Header.Get("Content-Type")
		if contentType == "application/json" || contentType == "text/html" || contentType == "" {

			// check if client supports gzip
			a := r.Header.Get("Accept-Encoding")
			if strings.Contains(a, "gzip") {
				// replace writer
				cw := &compressedWriter{w, writers.Acquire(w)}
				ow = cw
				defer func() {
					err := writers.Release(cw.zw)
					if err != nil {
						log.Warnw("error closing writer", err)
					}
				}()
			}

			e := r.Header.Get("Content-Encoding")
			if strings.Contains(e, "gzip") {
				cr := idleReader.Swap(nil)
				if cr == nil {
					cr = new(compressedReader)
				}
				cr.input.Reset(r.Body)
				if err := cr.Reset(&cr.input); err != nil {
					log.Warnw("Unable to read body as gzip",
						"error", err,
						"method", r.Method,
						"path", r.URL.Path,
					)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				original := r.Body
				r.Body = struct {
					io.Reader
					io.Closer
				}{cr, original}
				defer func() {
					r.Body = original
					if err := cr.Close(); err != nil {
						log.Warnw("error closing reader", err)
						return
					}
					// Не удерживаем предыдущее тело запроса и его заголовок gzip.
					cr.input.Reset(nil)
					cr.Header = gzip.Header{}
					idleReader.Store(cr)
				}()
			}

		}

		// call request
		next.ServeHTTP(ow, r)
	}

	return http.HandlerFunc(compressFn)
}

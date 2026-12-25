package middleware

import (
	"net/http"
	"time"

	"github.com/k057ya/go-metrics/internal/requestbody"
	"go.uber.org/zap"
)

// ResponseData хранит код ответа и число записанных байтов для журнала.
type ResponseData struct {
	size   int
	status int
}

// LoggableResponseWriter собирает статистику ответа в [ResponseData]
// при записи в исходный [http.ResponseWriter].
type LoggableResponseWriter struct {
	http.ResponseWriter
	ResponseData *ResponseData
	wroteHeader  bool
}

// WriteHeader передаёт код ответа и учитывает в статистике коды вне диапазона 1xx.
func (lw LoggableResponseWriter) WriteHeader(code int) {
	if lw.wroteHeader {
		return
	}

	lw.ResponseWriter.WriteHeader(code)

	if code >= 100 && code < 200 {
		return
	}

	lw.ResponseData.status = code
	lw.wroteHeader = true
}

// Write передаёт тело ответа и прибавляет число записанных байтов к размеру ответа.
func (lw LoggableResponseWriter) Write(data []byte) (int, error) {
	if !lw.wroteHeader {
		lw.WriteHeader(http.StatusOK)
	}
	written, err := lw.ResponseWriter.Write(data)
	lw.ResponseData.size += written
	return written, err
}

// Log записывает в журнал метод, путь, заголовки и тело запроса, время обработки,
// код и размер ответа. При ошибке чтения тела возвращает 400.
func Log(log *zap.SugaredLogger) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			uri := r.URL.Path
			method := r.Method
			rd := &ResponseData{
				status: http.StatusOK,
			}
			body, err := requestbody.Bytes(r)
			if err != nil {
				log.Warnw("cannot read request body", zap.Error(err))
				http.Error(w, "cannot read request body", http.StatusBadRequest)
				return
			}

			// replace writer
			lw := &LoggableResponseWriter{
				ResponseWriter: w,
				ResponseData:   rd,
			}

			// call request
			next.ServeHTTP(lw, r)

			since := time.Since(start)

			log.Infow("REQUEST",
				zap.String("uri", uri),
				zap.String("method", method),
				zap.ByteString("body", body),
				zap.String("time", since.String()),
				zap.Any("headers", r.Header),
			)

			log.Infow("RESPONSE",
				zap.Int("status", rd.status),
				zap.Int("size", rd.size),
			)
		})
	}
}

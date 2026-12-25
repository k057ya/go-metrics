package middleware

import (
	"bytes"
	"net/http"

	"github.com/k057ya/go-metrics/internal/requestbody"
	"github.com/k057ya/go-metrics/internal/service"
	"go.uber.org/zap"
)

// SignedResponseWriter буферизует ответ, чтобы [CheckAndSign] мог вычислить
// подпись тела до отправки заголовков.
type SignedResponseWriter struct {
	http.ResponseWriter
	bodyBuf    bytes.Buffer
	statusCode int
}

// Write добавляет данные в буфер и устанавливает код 200, если код ещё не задан.
func (srw *SignedResponseWriter) Write(data []byte) (int, error) {
	if srw.statusCode == 0 {
		srw.WriteHeader(http.StatusOK)
	}
	return srw.bodyBuf.Write(data)
}

// WriteHeader запоминает первый переданный код ответа.
func (srw *SignedResponseWriter) WriteHeader(statusCode int) {
	if srw.statusCode == 0 {
		srw.statusCode = statusCode
	}
}

// CheckAndSign проверяет подпись запроса, если передан заголовок HashSHA256,
// и подписывает ответы обработчика тем же ключом. Неверная подпись приводит
// к ответу 400. Пустой signatureKey отключает обе операции.
func CheckAndSign(signatureKey string, log *zap.SugaredLogger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		signFn := func(w http.ResponseWriter, r *http.Request) {

			if signatureKey == "" {
				next.ServeHTTP(w, r)
				return
			}

			if signature := r.Header.Get("HashSHA256"); signature != "" {
				//
				// проверить подпись запроса
				//
				body, err := requestbody.Bytes(r)
				if err != nil {
					log.Warnw("error reading request body", err)
					http.Error(w, "cannot read request body", http.StatusBadRequest)
					return
				}
				if !service.CheckSignatureBase64(body, signatureKey, signature) {
					http.Error(w, "invalid signature", http.StatusBadRequest)
					return
				}
			}

			// Вызываем обработчик независимо от наличия подписи в запросе.
			// Буферизуем ответ, чтобы подписать его до отправки заголовков.
			srw := &SignedResponseWriter{ResponseWriter: w}
			next.ServeHTTP(srw, r)
			w.Header().Set("HashSHA256", service.GenSignatureBase64(srw.bodyBuf.Bytes(), signatureKey))
			if srw.statusCode == 0 {
				srw.statusCode = http.StatusOK
			}
			w.WriteHeader(srw.statusCode)
			_, err := w.Write(srw.bodyBuf.Bytes())
			if err != nil {
				log.Warnw("error writing response", err)
			}
		}

		return http.HandlerFunc(signFn)
	}
}

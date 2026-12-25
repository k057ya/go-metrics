package middleware

import (
	"net"
	"net/http"

	app_context "github.com/k057ya/go-metrics/internal/context"
)

// WithClientIP извлекает IP-адрес из RemoteAddr и добавляет его в контекст
// запроса. При ошибке разбора передаёт исходный запрос без изменений.
func WithClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if ip, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
			ctx := app_context.WithClientIP(req.Context(), ip)
			req = req.WithContext(ctx)
		}

		next.ServeHTTP(w, req)
	})
}

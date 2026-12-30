// Package requestcontext передаёт IP-адрес клиента через контекст запроса для аудита.
package requestcontext

import "context"

type clientIPKey struct{}

// WithClientIP возвращает производный контекст с IP-адресом клиента.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// ClientIP возвращает IP-адрес клиента и признак его наличия в контексте.
func ClientIP(ctx context.Context) (string, bool) {
	ip, ok := ctx.Value(clientIPKey{}).(string)
	return ip, ok
}

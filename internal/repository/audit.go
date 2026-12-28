package repository

import (
	"context"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/requestcontext"
	"go.uber.org/zap"
)

// Listener принимает события аудита. Реализация должна поддерживать
// одновременную запись нескольких событий.
type Listener interface {
	// WriteEvent передаёт событие получателю аудита.
	WriteEvent(e AuditEvent) error
}

// AuditEvent содержит время успешного обновления, имена метрик и IP-адрес клиента.
type AuditEvent struct {
	Time    int64    `json:"ts"`
	Updated []string `json:"metrics"`
	IP      string   `json:"ip_address"`
}

// AuditableStorage оборачивает [Storage] и асинхронно уведомляет подписчиков
// об успешных обновлениях. Без IP клиента метрики сохраняются без отправки
// события. Если задан Log, в него попадают предупреждения и ошибки подписчиков.
type AuditableStorage struct {
	listeners []Listener
	Storage
	Log *zap.SugaredLogger
}

// Ping делегирует проверку соединения базовому хранилищу.
func (s *AuditableStorage) Ping(ctx context.Context) error {
	return PingDB(ctx, s.Storage)
}

// BatchUpdate формирует одно событие, если обновлена хотя бы одна метрика.
func (s *AuditableStorage) BatchUpdate(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error) {
	updated, err := s.Storage.BatchUpdate(ctx, mlist)
	if err == nil && len(updated) > 0 {
		s.notify(ctx, updated)
	}
	return updated, err
}

// Update записывает метрику и при успехе уведомляет подписчиков.
func (s *AuditableStorage) Update(ctx context.Context, key string, metrics model.Metrics) (model.Metrics, error) {
	m, err := s.Storage.Update(ctx, key, metrics)
	if err == nil {
		s.notify(ctx, []model.Metrics{m})
	}
	return m, err
}

// AddListener регистрирует получателя событий до начала обработки запросов.
func (s *AuditableStorage) AddListener(l Listener) {
	s.listeners = append(s.listeners, l)
}

func (s *AuditableStorage) notify(ctx context.Context, updated []model.Metrics) {
	if len(s.listeners) == 0 {
		return
	}
	ip, ok := requestcontext.ClientIP(ctx)
	if !ok || ip == "" {
		if s.Log != nil {
			s.Log.Warn("skipping audit event: client IP is missing")
		}
		return
	}

	e := AuditEvent{
		Time:    time.Now().Unix(),
		IP:      ip,
		Updated: make([]string, len(updated)),
	}
	for i, m := range updated {
		e.Updated[i] = m.ID
	}

	for _, l := range s.listeners {
		go func() {
			if err := l.WriteEvent(e); err != nil && s.Log != nil {
				s.Log.Warnw("unable to write audit event", "error", err)
			}
		}()
	}
}

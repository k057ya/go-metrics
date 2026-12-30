package repository

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/requestcontext"
	"go.uber.org/zap"
)

const auditQueueSize = 128

// Listener последовательно получает события своей очереди. Подписчик
// не должен изменять событие, так как его получают и другие подписчики.
type Listener interface {
	// WriteEvent передаёт событие получателю и учитывает отмену ctx.
	WriteEvent(ctx context.Context, e AuditEvent) error
}

// AuditEvent содержит время успешного обновления, имена метрик и IP-адрес клиента.
type AuditEvent struct {
	Time    int64    `json:"ts"`
	Updated []string `json:"metrics"`
	IP      string   `json:"ip_address"`
}

type auditSubscription struct {
	name   string
	queue  chan AuditEvent
	done   chan struct{}
	cancel context.CancelFunc
}

// AuditableStorage асинхронно уведомляет подписчиков об успешных обновлениях.
// Без IP клиента событие пропускается. Если очередь подписчика заполнена,
// новое событие пропускается только для него. Пропуски и ошибки попадают в Log.
// Перед закрытием подписчиков вызовите [AuditableStorage.Shutdown].
type AuditableStorage struct {
	Storage
	Log *zap.SugaredLogger

	mu        sync.RWMutex
	listeners []auditSubscription
	closed    bool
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

// AddListener создаёт для получателя очередь и запускает одну горутину доставки.
// После начала [AuditableStorage.Shutdown] новые подписчики не регистрируются.
func (s *AuditableStorage) AddListener(l Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}

	// Доставка продолжается после завершения HTTP-запроса, изменившего метрики.
	ctx, cancel := context.WithCancel(context.Background())
	sub := auditSubscription{
		name:   fmt.Sprintf("%T", l),
		queue:  make(chan AuditEvent, auditQueueSize),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	s.listeners = append(s.listeners, sub)
	go func() {
		defer close(sub.done)
		defer cancel()
		for event := range sub.queue {
			if ctx.Err() != nil {
				return
			}
			if err := l.WriteEvent(ctx, event); err != nil && s.Log != nil {
				s.Log.Warnw("unable to write audit event", "listener", sub.name, "error", err)
			}
		}
	}()
}

// Shutdown прекращает приём новых событий и ждёт опустошения очередей.
// При отмене ctx прерывает доставку и возвращает ошибку контекста.
func (s *AuditableStorage) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	listeners := s.listeners
	if !s.closed {
		s.closed = true
		for _, sub := range listeners {
			close(sub.queue)
		}
	}
	s.mu.Unlock()

	for _, sub := range listeners {
		select {
		case <-sub.done:
		case <-ctx.Done():
			for _, pending := range listeners {
				pending.cancel()
			}
			return ctx.Err()
		}
	}
	return nil
}

func (s *AuditableStorage) notify(ctx context.Context, updated []model.Metrics) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || len(s.listeners) == 0 {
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

	for _, sub := range s.listeners {
		select {
		case sub.queue <- e:
		default:
			if s.Log != nil {
				s.Log.Warnw("audit queue full, dropping event", "listener", sub.name)
			}
		}
	}
}

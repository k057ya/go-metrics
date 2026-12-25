package repository

import (
	"context"
	"time"

	app_context "github.com/k057ya/go-metrics/internal/context"
	"github.com/k057ya/go-metrics/internal/model"
	"go.uber.org/zap"
)

type Listener interface {
	WriteEvent(e AuditEvent) error
}

type AuditEvent struct {
	Time    time.Time `json:"ts"`
	Updated []string  `json:"metrics"`
	IP      string    `json:"ip_address"`
}

type AuditableStorage struct {
	listeners []Listener
	Storage
	Log *zap.SugaredLogger
}

func (s *AuditableStorage) BatchUpdate(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error) {
	updated, err := s.Storage.BatchUpdate(ctx, mlist)
	if err != nil {
		return updated, err
	}

	ip, _ := app_context.ClientIP(ctx)
	s.notify(updated, ip)

	return updated, err
}

func (s *AuditableStorage) Update(ctx context.Context, key string, metrics model.Metrics) (model.Metrics, error) {
	m, err := s.Storage.Update(ctx, key, metrics)
	if err != nil {
		return m, err
	}

	ip, _ := app_context.ClientIP(ctx)
	s.notify([]model.Metrics{m}, ip)

	return m, err
}

func (s *AuditableStorage) AddListener(l Listener) {
	s.listeners = append(s.listeners, l)
}

func (s *AuditableStorage) notify(updated []model.Metrics, ip string) {

	if len(s.listeners) < 1 {
		return
	}

	e := AuditEvent{
		Time: time.Now(),
		IP:   ip,
		Updated: func() []string {
			ids := make([]string, len(updated))
			for i, m := range updated {
				ids[i] = m.ID
			}
			return ids
		}(),
	}

	for _, l := range s.listeners {
		go func() {
			err := l.WriteEvent(e)
			if err != nil {
				s.Log.Warnw("unable to write audit event", "error", err)
			}
		}()
	}
}

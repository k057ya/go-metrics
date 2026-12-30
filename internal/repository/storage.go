// Package repository предоставляет хранилища метрик в памяти и PostgreSQL
// и поддерживает аудит успешных обновлений.
package repository

import (
	"context"

	"github.com/k057ya/go-metrics/internal/model"
)

// Storage объединяет операции чтения и записи метрик.
type Storage interface {
	StorageReader
	StorageWriter
	StorageLister
}

// StorageReader позволяет найти одну метрику по имени.
type StorageReader interface {
	// Get возвращает метрику по имени. Если ключа нет, возвращает *[NotFoundError].
	Get(ctx context.Context, key string) (model.Metrics, error)
}

// StorageWriter позволяет создавать и обновлять метрики без смены их типа.
type StorageWriter interface {
	// Update суммирует приращения counter или заменяет значение gauge
	// и возвращает сохранённую метрику. Ключ должен совпадать с metrics.ID.
	Update(ctx context.Context, key string, metrics model.Metrics) (model.Metrics, error)

	// BatchUpdate пропускает метрики, не прошедшие проверку, и возвращает результаты обновлений.
	BatchUpdate(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error)
}

// StorageLister позволяет получить все метрики для отображения на главной странице.
type StorageLister interface {
	// List возвращает все сохранённые метрики в произвольном порядке.
	List(ctx context.Context) ([]model.Metrics, error)
}

// StorageDBPinger позволяет обработчику GET /ping проверить доступность базы данных.
type StorageDBPinger interface {
	// Ping возвращает ошибку, если соединение с базой данных установить не удалось.
	Ping(ctx context.Context) error
}

// PingDB проверяет соединение с БД или возвращает [ErrDBNotConfigured],
// если хранилище не реализует [StorageDBPinger].
func PingDB(ctx context.Context, storage Storage) error {
	pinger, ok := storage.(StorageDBPinger)
	if !ok {
		return ErrDBNotConfigured
	}
	return pinger.Ping(ctx)
}

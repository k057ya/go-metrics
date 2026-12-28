// Package handler обрабатывает HTTP-запросы к серверу метрик.
package handler

import (
	"errors"
	"net/http"

	"github.com/k057ya/go-metrics/internal/repository"
)

// PingDB проверяет соединение с базой данных по запросу GET /ping.
// Возвращает 200 при успешной проверке и 500, если база недоступна
// или базовое хранилище не реализует [repository.StorageDBPinger].
func PingDB(resp http.ResponseWriter, req *http.Request, storage repository.Storage) {
	err := repository.PingDB(req.Context(), storage)
	switch {
	case err == nil:
		resp.WriteHeader(http.StatusOK)
	case errors.Is(err, repository.ErrDBNotConfigured):
		http.Error(resp, repository.ErrDBNotConfigured.Error(), http.StatusInternalServerError)
	default:
		http.Error(resp, "database is unavailable", http.StatusInternalServerError)
	}
}

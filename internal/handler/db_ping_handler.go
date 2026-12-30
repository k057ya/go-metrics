package handler

import (
	"net/http"

	"github.com/k057ya/go-metrics/internal/repository"
)

func PingDB(resp http.ResponseWriter, req *http.Request, storage repository.Storage) {

	if audited, ok := storage.(*repository.AuditableStorage); ok {
		storage = audited.Storage
	}

	pinger, ok := storage.(repository.StorageDBPinger)

	if !ok  {
		http.Error(resp, "database storage is not configured",
			http.StatusInternalServerError)
		return
	}

	if err := pinger.Ping(req.Context()); err != nil {
		http.Error(resp, "database is unavailable",
			http.StatusInternalServerError)
		return
	}

	resp.WriteHeader(http.StatusOK)
}

package handler

import (
	"encoding/json"
	"net/http"

	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/repository"
	"github.com/k057ya/go-metrics/internal/requestbody"
	"go.uber.org/zap"
)

// UpdateBatchHandler обрабатывает POST /updates/ с массивом метрик в формате JSON.
// В ответе возвращает сохранённые значения или null, если обновлений нет.
// При ошибке чтения, разбора или сохранения пакета возвращает 400.
func UpdateBatchHandler(resp http.ResponseWriter, req *http.Request, storage repository.StorageWriter, log *zap.SugaredLogger) {

	var mlist []model.Metrics

	body, err := requestbody.Bytes(req)
	if err != nil {
		log.Warnw("error reading request body", err)
		http.Error(resp, err.Error(), http.StatusBadRequest)
		return
	}
	// десериализуем JSON в mlist
	if err = json.Unmarshal(body, &mlist); err != nil {
		log.Warnw("unable to unmarshal variable", err)
		http.Error(resp, err.Error(), http.StatusBadRequest)
		return
	}

	// Сохранить метрики в хранилище
	affected, err := storage.BatchUpdate(req.Context(), mlist)
	if err != nil {
		log.Warnw("unable to save batch", err)
		http.Error(resp, err.Error(), http.StatusBadRequest)
		return
	}
	// готовим вывод
	obj, err := json.Marshal(affected)
	if err != nil {
		log.Warnw("unable to marshal response", err)
		http.Error(resp, err.Error(), http.StatusInternalServerError)
		return
	}
	resp.Header().Set("Content-Type", "application/json")
	resp.WriteHeader(http.StatusOK)
	_, err = resp.Write(obj)
	if err != nil {
		log.Warnw("unable to write response", err)
		return
	}

}

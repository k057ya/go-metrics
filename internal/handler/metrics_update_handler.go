package handler

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/repository"
	"github.com/k057ya/go-metrics/internal/requestbody"
	"go.uber.org/zap"
)

// UpdateMetricsHandler обновляет одну метрику и возвращает её новое значение в JSON.
// Для counter сервер прибавляет delta к текущему значению, для gauge сохраняет новое value.
//
// POST /update/{type}/{metric}/{value} принимает параметры из URL при Content-Type
// text/plain или без этого заголовка. POST /update/ с Content-Type application/json
// принимает объект [model.Metrics] в теле запроса.
func UpdateMetricsHandler(resp http.ResponseWriter, req *http.Request, storage repository.StorageWriter, log *zap.SugaredLogger) {

	var metric model.Metrics

	// Проверить метод запроса
	if req.Method != http.MethodPost {
		http.Error(resp, "method is not supported by server", http.StatusMethodNotAllowed)
		return
	}

	// Проверить корректность заголовков
	contentType := req.Header.Get("Content-Type")
	switch contentType {
	case "text/plain", "":
		// Извлечь значения из сегментов URL
		urlValue := chi.URLParam(req, "value")

		metric = model.Metrics{
			ID:    chi.URLParam(req, "metric"),
			MType: chi.URLParam(req, "type"),
		}

		err := metric.Parse(urlValue)
		if err != nil {
			log.Warnw("unable to parse value", err)
			http.Error(resp, err.Error(), http.StatusBadRequest)
			return
		}
		if err := metric.Validate(); err != nil {
			log.Warnw("variable value not valid", err)
			http.Error(resp, err.Error(), http.StatusBadRequest)
			return
		}

	case "application/json":
		body, err := requestbody.Bytes(req)
		if err != nil {
			log.Warnw("error reading request body", err)
			http.Error(resp, err.Error(), http.StatusBadRequest)
			return
		}
		// десериализуем JSON в Metric
		if err = json.Unmarshal(body, &metric); err != nil {
			log.Warnw("unable to unmarshal variable", err)
			http.Error(resp, err.Error(), http.StatusBadRequest)
			return
		}

	default:
		http.Error(resp, "invalid content-type", http.StatusUnsupportedMediaType)
		return
	}

	// Сохранить метрику в хранилище
	savedMetric, err := storage.Update(req.Context(), metric.ID, metric)
	if err != nil {
		log.Warnw("error updating variable", err)
		http.Error(resp, err.Error(), http.StatusBadRequest)
		return
	}
	// готовим вывод
	obj, err := json.Marshal(savedMetric)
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

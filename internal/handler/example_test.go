package handler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/k057ya/go-metrics/internal/handler"
	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/repository"
	"go.uber.org/zap"
)

func exampleStorage(initial ...model.Metrics) (*repository.MemStorage, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	storage, err := repository.NewMemStorage(ctx, "", false, time.Hour, zap.NewNop().Sugar())
	if err != nil {
		cancel()
		panic(err)
	}
	for _, metric := range initial {
		if _, err := storage.Update(ctx, metric.ID, metric); err != nil {
			cancel()
			panic(err)
		}
	}
	return storage, cancel
}

func ExampleUpdateMetricsHandler_url() {
	storage, stop := exampleStorage()
	defer stop()

	router := chi.NewRouter()
	router.Post("/update/{type}/{metric}/{value}", func(w http.ResponseWriter, r *http.Request) {
		handler.UpdateMetricsHandler(w, r, storage, zap.NewNop().Sugar())
	})

	// Каждое обновление увеличивает счётчик на указанную величину.
	for _, path := range []string{"/update/counter/PollCount/2", "/update/counter/PollCount/3"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Content-Type", "text/plain")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		fmt.Println(resp.Code, resp.Body.String())
	}
	// Output:
	// 200 {"id":"PollCount","type":"counter","delta":2}
	// 200 {"id":"PollCount","type":"counter","delta":5}
}

func ExampleUpdateMetricsHandler_json() {
	storage, stop := exampleStorage()
	defer stop()

	body := strings.NewReader(`{"id":"Alloc","type":"gauge","value":12.5}`)
	req := httptest.NewRequest(http.MethodPost, "/update/", body)
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	handler.UpdateMetricsHandler(resp, req, storage, zap.NewNop().Sugar())

	fmt.Println(resp.Code, resp.Body.String())
	// Output:
	// 200 {"id":"Alloc","type":"gauge","value":12.5}
}

func ExamplePrintMetricHandler_url() {
	storage, stop := exampleStorage(model.Metrics{
		ID: "Alloc", MType: model.MetricsTypeGauge, Value: new(12.5),
	})
	defer stop()

	router := chi.NewRouter()
	router.Get("/value/{type}/{metric}", func(w http.ResponseWriter, r *http.Request) {
		handler.PrintMetricHandler(w, r, storage, zap.NewNop().Sugar())
	})

	for _, path := range []string{"/value/gauge/Alloc", "/value/gauge/Unknown"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		fmt.Println(resp.Code, resp.Body.String())
	}
	// Output:
	// 200 12.5
	// 404 Metric not found
}

func ExamplePrintMetricHandler_json() {
	storage, stop := exampleStorage(model.Metrics{
		ID: "PollCount", MType: model.MetricsTypeCounter, Delta: new(int64(5)),
	})
	defer stop()

	body := strings.NewReader(`{"id":"PollCount","type":"counter"}`)
	req := httptest.NewRequest(http.MethodPost, "/value/", body)
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	handler.PrintMetricHandler(resp, req, storage, zap.NewNop().Sugar())

	fmt.Println(resp.Code, resp.Body.String())
	// Output:
	// 200 {"id":"PollCount","type":"counter","delta":5}
}

func ExampleUpdateBatchHandler() {
	storage, stop := exampleStorage()
	defer stop()

	body := strings.NewReader(`[
		{"id":"PollCount","type":"counter","delta":2},
		{"id":"Alloc","type":"gauge","value":12.5}
	]`)
	req := httptest.NewRequest(http.MethodPost, "/updates/", body)
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	handler.UpdateBatchHandler(resp, req, storage, zap.NewNop().Sugar())

	fmt.Println(resp.Code, resp.Body.String())
	// Output:
	// 200 [{"id":"PollCount","type":"counter","delta":2},{"id":"Alloc","type":"gauge","value":12.5}]
}

func ExampleListAllMetrics() {
	storage, stop := exampleStorage(model.Metrics{
		ID: "Alloc", MType: model.MetricsTypeGauge, Value: new(12.5),
	})
	defer stop()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp := httptest.NewRecorder()
	handler.ListAllMetrics(resp, req, storage, zap.NewNop().Sugar())

	fmt.Println(resp.Code, resp.Header().Get("Content-Type"))
	fmt.Println(resp.Body.String())
	// Output:
	// 200 text/html; charset=utf-8
	// <h1>Metrics List</h1><ul>
	// <li><a href="/value/gauge/Alloc"><b>Alloc</b></a>: <pre>12.5</pre></li></ul>
}

// Подменяем только проверку соединения, чтобы пример работал без PostgreSQL.
type availableDB struct{ repository.Storage }

func (availableDB) Ping(context.Context) error { return nil }

func ExamplePingDB() {
	storage, stop := exampleStorage()
	defer stop()

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	resp := httptest.NewRecorder()
	handler.PingDB(resp, req, availableDB{storage})
	fmt.Println(resp.Code)

	// У хранилища в памяти нет подключения к базе данных.
	resp = httptest.NewRecorder()
	handler.PingDB(resp, req, storage)
	fmt.Print(resp.Code, " ", resp.Body.String())
	// Output:
	// 200
	// 500 database storage is not configured
}

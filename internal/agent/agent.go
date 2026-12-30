// Package agent собирает метрики среды выполнения Go и операционной системы
// и отправляет их на сервер пакетами.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/k057ya/go-metrics/internal/compression"
	"github.com/k057ya/go-metrics/internal/config"
	"github.com/k057ya/go-metrics/internal/errorshandler"
	"github.com/k057ya/go-metrics/internal/model"
	"github.com/k057ya/go-metrics/internal/service"
	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/mem"
	"go.uber.org/zap"
)

// HTTPClient отправляет метрики в формате JSON со сжатием gzip.
type HTTPClient struct {
	*resty.Client
}

// NewHTTPClient создаёт клиент с базовым адресом baseURL и таймаутом 10 секунд.
// Если signatureKey задан, клиент подписывает тело до сжатия и передаёт
// подпись в заголовке HashSHA256.
func NewHTTPClient(baseURL string, signatureKey string) HTTPClient {
	c := HTTPClient{resty.New().
		SetTimeout(10*time.Second).
		SetHeader("Content-Type", "application/json").
		SetHeader("Accept-Encoding", "gzip").
		SetBaseURL(baseURL)}

	if signatureKey != "" {
		c.signRequestsWithKey(signatureKey)
	}

	c.useGzip()

	return c
}

func (c *HTTPClient) signRequestsWithKey(key string) {
	c.OnBeforeRequest(func(_ *resty.Client, request *resty.Request) error {
		body, ok := request.Body.([]byte)
		if !ok {
			return fmt.Errorf("expected []byte body, got %T", request.Body)
		}
		request.SetHeader("HashSHA256", service.GenSignatureBase64(body, key))
		return nil
	})
}

func (c *HTTPClient) useGzip() {
	var writers compression.WriterCache
	c.OnBeforeRequest(func(_ *resty.Client, request *resty.Request) error {
		body, ok := request.Body.([]byte)
		if !ok {
			return fmt.Errorf("expected []byte body, got %T", request.Body)
		}
		var compressed bytes.Buffer
		gzw := writers.Acquire(&compressed)
		_, writeErr := gzw.Write(body)
		closeErr := writers.Release(gzw)
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}

		request.
			SetHeader("Accept-Encoding", "gzip").
			SetHeader("Content-Encoding", "gzip").
			SetBody(compressed.Bytes())

		return nil
	})
}

// Request отправляет JSON методом POST с фоновым контекстом.
// Для отмены запроса используйте [HTTPClient.RequestContext].
func (c *HTTPClient) Request(url string, body []byte) (*resty.Response, error) {
	return c.RequestContext(context.Background(), url, body)
}

// RequestContext отправляет JSON методом POST и при временной сетевой ошибке
// повторяет запрос до трёх раз. Отмена ctx прерывает запрос или ожидание повтора.
// Код HTTP-ответа проверяет вызывающая сторона.
func (c *HTTPClient) RequestContext(ctx context.Context, url string, body []byte) (*resty.Response, error) {

	var response *resty.Response
	err := errorshandler.WithRetry(
		ctx,
		func() error {
			var requestError error
			response, requestError = c.R().
				SetContext(ctx).
				SetBody(body).
				SetHeader("Content-Type", "application/json").
				Post(url)
			return requestError
		},
		[]errorshandler.Classifier{errorshandler.NewNetworkErrorClassifier()},
		[]time.Duration{
			1 * time.Second,
			3 * time.Second,
			5 * time.Second,
		}, 3)

	return response, err
}

// Agent задаёт клиент, интервалы сбора и отправки метрик и число
// параллельных отправителей для [Run].
type Agent struct {
	Client         HTTPClient
	Log            *zap.SugaredLogger
	PollInterval   time.Duration
	ReportInterval time.Duration
	PollCount      int64
	WorkerCount    int
}

// Metric хранит результат измерения в строковом виде до преобразования
// в [model.Metrics] для отправки на сервер.
type Metric struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// New создаёт агента для отправки метрик на clientAddress.
// Пустой clientKey отключает подпись запросов, а nil вместо log — журналирование.
func New(
	clientAddress string,
	clientKey string,
	log *zap.SugaredLogger,
	pollInterval time.Duration,
	reportInterval time.Duration,
	workers int,
) Agent {

	if log == nil {
		// no logger passed
		log = zap.NewNop().Sugar()
	}

	return Agent{
		Client: NewHTTPClient(
			clientAddress,
			clientKey,
		),
		Log:            log,
		PollInterval:   pollInterval,
		ReportInterval: reportInterval,
		WorkerCount:    workers,
	}
}

// Run собирает и отправляет метрики до отмены ctx. После отмены агент
// даёт отправителям пять секунд на завершение накопленных запросов.
// Если время истекло, Run отменяет запросы, дожидается остановки отправителей
// и возвращает ошибку, оборачивающую [context.DeadlineExceeded].
func Run(ctx context.Context, agent Agent) error {

	if agent.ReportInterval <= 0 || agent.PollInterval <= 0 || agent.ReportInterval < agent.PollInterval {

		agent.Log.Warnw("invalid polling / reporting intervals",
			zap.Duration("ReportInterval", agent.ReportInterval),
			zap.Duration("PollInterval", agent.PollInterval),
		)
		agent.PollInterval = config.DefaultPollInterval.Interval
		agent.ReportInterval = config.DefaultReportInterval.Interval
	}

	// отдельный контекст для отправки
	sendCtx, cancelSend := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelSend()

	// собирать метрики
	mchan := agent.collector(ctx)

	// готовые к отправке батчи
	bchan := make(chan []Metric)
	go agent.batcher(mchan, bchan)

	// отправлять метрики
	var wg sync.WaitGroup
	if agent.WorkerCount <= 0 {
		agent.WorkerCount = config.DefaultWorkerCount
	}

	for id := range agent.WorkerCount {
		wg.Go(func() { agent.worker(sendCtx, id, bchan, agent.Log.Named("agent-worker-"+strconv.Itoa(id))) })
	}
	workersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(workersDone)
	}()

	<-ctx.Done()

	// пробуем доотправить накопленное
	shutdownTimeout := 5 * time.Second
	timer := time.NewTimer(shutdownTimeout)
	defer timer.Stop()

	select {
	case <-workersDone:
		return nil

	// по истечению таймаута убиваем все запросы
	// и ждем завершения воркеров
	// и возвращаем ошибку
	case <-timer.C:
		cancelSend()

		<-workersDone

		return fmt.Errorf(
			"workers were not finished in timeout %s: %w",
			shutdownTimeout,
			context.DeadlineExceeded,
		)
	}
}

func (agent Agent) collector(ctx context.Context) chan Metric {
	mchan := make(chan Metric)
	var wg sync.WaitGroup

	collect := func(fetch func() []Metric) {
		defer wg.Done()
		for {
			if ctx.Err() != nil {
				return
			}

			for _, metric := range fetch() {
				select {
				case <-ctx.Done():
					return
				case mchan <- metric:
				}
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(agent.PollInterval):
			}
		}
	}

	wg.Add(2)
	go collect(agent.fetchMetrics)
	go collect(agent.fetchPsUtilMetrics)

	go func() {
		wg.Wait()
		defer close(mchan)
	}()

	return mchan
}

func (agent Agent) batcher(mchan <-chan Metric, bchan chan<- []Metric) {
	defer close(bchan)
	ticker := time.NewTicker(agent.ReportInterval)
	defer ticker.Stop()

	var batch []Metric

	var push = func() {
		if len(batch) != 0 {
			bchan <- batch
		}
	}

	for {
		select {
		case <-ticker.C:
			push()
			batch = nil

		case m, ok := <-mchan:
			if !ok {
				push()
				return
			}
			batch = append(batch, m)
		}
	}
}

func (agent Agent) worker(ctx context.Context, id int, batches <-chan []Metric, log *zap.SugaredLogger) {
	for batch := range batches {
		if _, err := sendBatch(ctx, batch, agent.Client, log); err != nil && ctx.Err() == nil {
			agent.Log.Warnw(
				"Error sending batch",
				zap.Int("worker", id),
				zap.Any("batch size", len(batch)),
				zap.Error(err),
			)
		}
	}
}

func sendMetric(metric Metric, client HTTPClient) error {

	m := model.Metrics{
		ID:    metric.ID,
		MType: metric.Type,
	}
	err := m.Parse(metric.Value)
	if err != nil {
		return fmt.Errorf("cannot parse metric")
	}
	mjson, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("error marshalling metric")
	}
	response, err := client.Request(`/update`, mjson)

	if err != nil {
		return err
	}

	if response.StatusCode() < http.StatusOK || response.StatusCode() >= http.StatusMultipleChoices {
		return fmt.Errorf("server returned status: %s", response.Status())
	}

	return nil
}

func sendBatch(ctx context.Context, mlist []Metric, client HTTPClient, log *zap.SugaredLogger) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	metrics := make([]model.Metrics, 0, len(mlist))
	for _, m := range mlist {
		metric := model.Metrics{
			ID:    m.ID,
			MType: m.Type,
		}
		err := metric.Parse(m.Value)
		if err != nil {
			log.Warnw(
				"cannot parse metric",
				zap.Any("metric", m),
				zap.Error(err),
			)
			continue
		}
		metrics = append(metrics, metric)
	}

	if len(metrics) == 0 {
		return 0, nil
	}

	mjson, err := json.Marshal(metrics)
	if err != nil {
		return 0, err
	}
	response, err := client.RequestContext(ctx, `/updates`, mjson)

	if err != nil {
		return 0, err
	}

	if response.StatusCode() < http.StatusOK || response.StatusCode() >= http.StatusMultipleChoices {
		return 0, fmt.Errorf("server returned status: %s", response.Status())
	}

	return int64(len(metrics)), nil
}

func gauge(id string, value float64) Metric {
	return Metric{
		ID:    id,
		Type:  "gauge",
		Value: strconv.FormatFloat(value, 'f', -1, 64),
	}
}

func counter(id string, value int64) Metric {
	return Metric{
		ID:    id,
		Type:  "counter",
		Value: strconv.FormatInt(value, 10),
	}
}

func (agent Agent) fetchMetrics() []Metric {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)

	return []Metric{
		gauge("Alloc", float64(stats.Alloc)),
		gauge("BuckHashSys", float64(stats.BuckHashSys)),
		gauge("Frees", float64(stats.Frees)),
		gauge("GCCPUFraction", stats.GCCPUFraction),
		gauge("GCSys", float64(stats.GCSys)),
		gauge("HeapAlloc", float64(stats.HeapAlloc)),
		gauge("HeapIdle", float64(stats.HeapIdle)),
		gauge("HeapInuse", float64(stats.HeapInuse)),
		gauge("HeapObjects", float64(stats.HeapObjects)),
		gauge("HeapReleased", float64(stats.HeapReleased)),
		gauge("HeapSys", float64(stats.HeapSys)),
		gauge("LastGC", float64(stats.LastGC)),
		gauge("Lookups", float64(stats.Lookups)),
		gauge("MCacheInuse", float64(stats.MCacheInuse)),
		gauge("MCacheSys", float64(stats.MCacheSys)),
		gauge("MSpanInuse", float64(stats.MSpanInuse)),
		gauge("MSpanSys", float64(stats.MSpanSys)),
		gauge("Mallocs", float64(stats.Mallocs)),
		gauge("NextGC", float64(stats.NextGC)),
		gauge("NumForcedGC", float64(stats.NumForcedGC)),
		gauge("NumGC", float64(stats.NumGC)),
		gauge("OtherSys", float64(stats.OtherSys)),
		gauge("PauseTotalNs", float64(stats.PauseTotalNs)),
		gauge("StackInuse", float64(stats.StackInuse)),
		gauge("StackSys", float64(stats.StackSys)),
		gauge("Sys", float64(stats.Sys)),
		gauge("TotalAlloc", float64(stats.TotalAlloc)),
		counter("PollCount", 1),
		gauge("RandomValue", rand.Float64()),
	}
}

func (agent Agent) fetchPsUtilMetrics() []Metric {

	var metrics []Metric

	memStats, err := mem.VirtualMemory()
	if err != nil {
		agent.Log.Warnw("error getting memory info", err)
	} else {
		metrics = []Metric{
			gauge("TotalMemory", float64(memStats.Total)),
			gauge("FreeMemory", float64(memStats.Available)),
		}
	}

	cpuStats, err := cpu.Percent(0, true)
	if err != nil {
		agent.Log.Warnw("error getting cpu info", err)
	} else {
		for i, usage := range cpuStats {
			metrics = append(metrics, gauge(fmt.Sprintf("CPUutilization%d", i+1), usage))
		}
	}
	return metrics
}

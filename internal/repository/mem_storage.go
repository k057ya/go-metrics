package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/k057ya/go-metrics/internal/model"
	"go.uber.org/zap"
)

// MemStorage хранит метрики в памяти и сохраняет их в файл в формате JSON.
// Для инициализации используйте [NewMemStorage].
type MemStorage struct {
	dataMu         sync.Mutex
	data           map[string]model.Metrics
	dirty          bool
	backupFilePath string
	syncBackup     bool
	backupMu       sync.Mutex
	stopBackup     context.CancelFunc
	backupWG       sync.WaitGroup
	log            *zap.SugaredLogger
}

// List возвращает все метрики в произвольном порядке.
func (storage *MemStorage) List(ctx context.Context) ([]model.Metrics, error) {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()

	return storage.list(ctx), nil
}

func (storage *MemStorage) list(_ context.Context) []model.Metrics {
	metrics := make([]model.Metrics, 0, len(storage.data))
	for _, v := range storage.data {
		metrics = append(metrics, v)
	}
	return metrics
}

// Get возвращает метрику по имени или ошибку типа [NotFoundError].
func (storage *MemStorage) Get(ctx context.Context, key string) (model.Metrics, error) {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()

	return storage.get(ctx, key)
}

func (storage *MemStorage) get(_ context.Context, key string) (model.Metrics, error) {
	metric, ok := storage.data[key]
	var err error
	if !ok {
		err = newNotFoundError(fmt.Errorf("key not found: %s", key))
	}
	return metric, err
}

// Update суммирует приращения counter или заменяет значение gauge.
// При синхронном сохранении ошибка записи файла не отменяет изменение в памяти.
func (storage *MemStorage) Update(ctx context.Context, key string, metrics model.Metrics) (model.Metrics, error) {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()

	updated, err := storage.updateLocked(key, metrics)
	if err != nil {
		return updated, err
	}
	return updated, storage.backupAfterUpdateLocked(ctx)
}

// updateLocked изменяет одну метрику в памяти. Вызывающий код держит dataMu
// и отвечает за сохранение результата всей операции.
func (storage *MemStorage) updateLocked(key string, metrics model.Metrics) (model.Metrics, error) {
	if savedMetric, ok := storage.data[key]; ok {

		if savedMetric.MType != metrics.MType {
			return metrics, fmt.Errorf("metric type change is not supported: %s", savedMetric.MType)
		}

		if metrics.MType == model.MetricsTypeCounter {
			if metrics.Delta == nil || savedMetric.Delta == nil {
				return metrics, errors.New("counter delta is not specified")
			}

			delta := *metrics.Delta + *savedMetric.Delta
			metrics.Delta = &delta
		}
	}

	storage.data[metrics.ID] = metrics
	return metrics, nil
}

func (storage *MemStorage) backupAfterUpdateLocked(ctx context.Context) error {
	if !storage.syncBackup {
		storage.dirty = true
		return nil
	}
	err := storage.Backup(storage.list(ctx))
	if err != nil {
		storage.log.Errorw("unable to backup storage", "error", err)
	}
	return err
}

// BatchUpdate применяет пакет под одной блокировкой, пропуская ошибочные метрики.
// При синхронном сохранении файл записывается один раз на весь пакет.
// Ошибка записи возвращается вместе с уже применёнными изменениями.
func (storage *MemStorage) BatchUpdate(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error) {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()

	var updated []model.Metrics
	for _, m := range mlist {
		if err := m.Validate(); err != nil {
			continue
		}
		m, err := storage.updateLocked(m.ID, m)
		if err != nil {
			storage.log.Warnw("error updating storage", "id", m.ID, "error", err)
			continue
		}
		if updated == nil {
			updated = make([]model.Metrics, 0, len(mlist))
		}
		updated = append(updated, m)
	}
	if len(updated) == 0 {
		return nil, nil
	}
	return updated, storage.backupAfterUpdateLocked(ctx)
}

// Delete удаляет метрику из памяти и возвращает true, если ключ теперь отсутствует.
func (storage *MemStorage) Delete(key string) bool {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()
	if _, exists := storage.data[key]; exists {
		delete(storage.data, key)
		storage.dirty = true
	}
	return true
}

// Clear удаляет все метрики из памяти и возвращает true, если хранилище пусто.
func (storage *MemStorage) Clear() bool {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()
	if len(storage.data) > 0 {
		storage.data = make(map[string]model.Metrics)
		storage.dirty = true
	}
	return true
}

// Backup перезаписывает файл резервной копии переданным набором метрик.
func (storage *MemStorage) Backup(data []model.Metrics) (err error) {
	storage.backupMu.Lock()
	defer storage.backupMu.Unlock()
	bak, err := storage.openBackupFile(os.O_RDWR | os.O_CREATE)
	if err != nil {
		storage.log.Errorw("error opening backup file", err)
		return err
	}
	defer func() { err = errors.Join(err, bak.Close()) }()

	list, err := json.Marshal(data)
	if err != nil {
		return err
	}
	err = bak.Truncate(0)
	if err != nil {
		return err
	}
	_, err = bak.Seek(0, 0)
	if err != nil {
		return err
	}
	_, err = bak.Write(list)
	if err != nil {
		return err
	}
	return nil
}

// Restore заменяет содержимое хранилища метриками из резервной копии.
// Пустой файл оставляет данные в памяти без изменений.
func (storage *MemStorage) Restore() error {
	storage.dataMu.Lock()
	defer storage.dataMu.Unlock()
	storage.backupMu.Lock()
	defer storage.backupMu.Unlock()

	bak, err := storage.openBackupFile(os.O_RDONLY | os.O_CREATE)
	if err != nil {
		storage.log.Errorw("error opening backup file", err)
		return err
	}

	defer func() {
		err = errors.Join(err, bak.Close())
		if err != nil {
			storage.log.Errorw("error closing backup file", err)
		}
	}()

	if _, err := bak.Seek(0, 0); err != nil {
		return err
	}
	data, err := io.ReadAll(bak)
	if err != nil {
		return err
	}
	// разрешить пустые файлы
	if len(data) == 0 {
		return nil
	}

	var metrics []model.Metrics

	if err := json.Unmarshal(data, &metrics); err != nil {
		return err
	}

	restored := make(map[string]model.Metrics, len(metrics))
	for _, metric := range metrics {
		restored[metric.ID] = metric
	}

	storage.data = restored
	storage.dirty = false
	return nil
}

func (storage *MemStorage) openBackupFile(mask int) (*os.File, error) {
	var (
		err  error
		file *os.File
	)
	file, err = os.OpenFile(storage.backupFilePath, mask, 0666)
	if err != nil {
		tmp, tmpErr := os.CreateTemp("", "go-metrics-storage-*")
		if tmpErr != nil {
			return nil, fmt.Errorf("cannot open storage: %w; cannot create temp file: %w",
				err, tmpErr)
		}

		tmpPath, tmpErr := filepath.Abs(tmp.Name())
		if tmpErr != nil {
			tmp.Close()
			return nil, fmt.Errorf("cannot get temp file path: %w", tmpErr)
		}

		storage.log.Warnw("Error opening storage file. Falling back to temp file", err, "tmp path", tmpPath)

		// дальше работаем с временным файлом
		file = tmp
		storage.backupFilePath = tmpPath
	}
	return file, nil
}

// NewMemStorage создаёт хранилище и загружает метрики из backupFilePath, если restore равен true.
// Нулевой backupInterval включает сохранение после каждой одиночной записи или пакета.
// При положительном интервале резервные копии создаются периодически до отмены ctx.
// Если файл открыть не удалось, хранилище пытается создать временный файл.
// После завершения запросов вызовите [MemStorage.Close].
func NewMemStorage(ctx context.Context, backupFilePath string, restore bool, backupInterval time.Duration, log *zap.SugaredLogger) (*MemStorage, error) {

	syncBackup := backupInterval == 0

	storage := &MemStorage{
		data:           make(map[string]model.Metrics),
		backupFilePath: backupFilePath,
		syncBackup:     syncBackup,
		log:            log,
	}
	if restore {
		err := storage.Restore()
		if err != nil {
			return nil, fmt.Errorf("restore storage: %w", err)
		}
	}

	if !syncBackup {
		ctx, cancel := context.WithCancel(ctx)
		storage.stopBackup = cancel
		storage.backupWG.Go(func() {
			timer := time.NewTimer(backupInterval)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				if err := storage.saveSnapshot(ctx, false); err != nil {
					storage.log.Errorw("unable to backup storage", "error", err)
				}
				timer.Reset(backupInterval)
			}
		})
	}

	return storage, nil
}

func (storage *MemStorage) saveSnapshot(ctx context.Context, final bool) error {
	storage.dataMu.Lock()
	if final && !storage.dirty {
		storage.dataMu.Unlock()
		return nil
	}
	data := storage.list(ctx)
	// Новые записи во время сохранения снова выставят dirty.
	storage.dirty = false
	storage.dataMu.Unlock()

	if err := storage.Backup(data); err != nil {
		storage.dataMu.Lock()
		storage.dirty = true
		storage.dataMu.Unlock()
		return err
	}
	return nil
}

// Close останавливает периодическое сохранение, дожидается текущей записи
// и сохраняет оставшиеся изменения, если задан путь к файлу.
func (storage *MemStorage) Close() error {
	if storage.stopBackup == nil {
		return nil
	}
	storage.stopBackup()
	storage.backupWG.Wait()
	if storage.backupFilePath == "" {
		return nil
	}
	return storage.saveSnapshot(context.Background(), true)
}

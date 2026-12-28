package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/k057ya/go-metrics/internal/errorshandler"
	"github.com/k057ya/go-metrics/internal/model"
	"go.uber.org/zap"
)

// DBStorage хранит метрики в PostgreSQL и повторяет запросы при временных ошибках.
type DBStorage struct {
	connection *sql.DB
	log        *zap.SugaredLogger
}

// List возвращает все метрики из базы данных без сортировки.
func (storage *DBStorage) List(ctx context.Context) ([]model.Metrics, error) {
	return storage.list(ctx)
}

func (storage *DBStorage) list(ctx context.Context) ([]model.Metrics, error) {
	var metrics []model.Metrics

	err := errorshandler.WithRetry(ctx, func() error {
		rows, err := storage.connection.QueryContext(ctx, "SELECT id, \"type\", delta, \"value\" FROM metrics")
		if err != nil {
			return err
		}
		defer rows.Close()

		var attemptMetrics []model.Metrics
		for rows.Next() {
			var m model.Metrics
			if err := rows.Scan(&m.ID, &m.MType, &m.Delta, &m.Value); err != nil {
				return err
			}
			attemptMetrics = append(attemptMetrics, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		metrics = attemptMetrics
		return nil
	}, []errorshandler.Classifier{
		errorshandler.NewPostgresErrorClassifier(),
		errorshandler.NewNetworkErrorClassifier(),
	}, []time.Duration{
		1 * time.Second,
		3 * time.Second,
		5 * time.Second,
	}, 3)
	if err != nil {
		return nil, err
	}
	return metrics, nil
}

// Get ищет метрику по имени и возвращает ошибку типа [NotFoundError], если записи нет.
func (storage *DBStorage) Get(ctx context.Context, key string) (model.Metrics, error) {
	return storage.get(ctx, key)
}

func (storage *DBStorage) get(ctx context.Context, key string) (model.Metrics, error) {
	var m model.Metrics
	err := errorshandler.WithRetry(ctx, func() error {
		row := storage.connection.QueryRowContext(
			ctx,
			"SELECT id, \"type\", delta, value from metrics WHERE id=$1 LIMIT 1",
			key,
		)
		var attemptMetric model.Metrics
		if err := row.Scan(&attemptMetric.ID, &attemptMetric.MType, &attemptMetric.Delta, &attemptMetric.Value); err != nil {
			return err
		}
		m = attemptMetric
		return nil
	}, []errorshandler.Classifier{
		errorshandler.NewPostgresErrorClassifier(),
		errorshandler.NewNetworkErrorClassifier(),
	}, []time.Duration{
		time.Second,
		3 * time.Second,
		5 * time.Second,
	}, 3)

	if errors.Is(err, sql.ErrNoRows) {
		err = newNotFoundError(err)
	}

	return m, err
}

// Update создаёт или обновляет метрику по m.ID и возвращает результат записи.
// Для существующей метрики тип должен совпадать с сохранённым.
func (storage *DBStorage) Update(ctx context.Context, _ string, m model.Metrics) (model.Metrics, error) {

	var (
		updated   model.Metrics
		validated []model.Metrics
	)
	if err := m.Validate(); err != nil {
		return updated, err
	}
	validated = append(validated, m)

	upserted, err := storage.upsert(ctx, validated)
	if err != nil || len(upserted) != 1 {
		return updated, err
	}

	updated = upserted[0]
	return updated, nil
}

// BatchUpdate пропускает метрики, не прошедшие проверку [model.Metrics.Validate],
// и записывает остальные в одной транзакции в порядке поступления.
func (storage *DBStorage) BatchUpdate(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error) {

	var validated []model.Metrics

	for _, m := range mlist {
		if err := m.Validate(); err != nil {
			continue
		}
		validated = append(validated, m)
	}

	return storage.upsert(ctx, validated)
}

func (storage *DBStorage) upsert(ctx context.Context, mlist []model.Metrics) ([]model.Metrics, error) {

	var (
		updated []model.Metrics
		err     error
	)

	err = errorshandler.WithRetry(
		ctx,
		func() error {

			var (
				tx             *sql.Tx
				stmt           *sql.Stmt
				attemptUpdated []model.Metrics
			)

			tx, err = storage.connection.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()

			stmt, err = tx.PrepareContext(
				ctx,
				"INSERT INTO metrics (id, \"type\", delta, \"value\", updated_at) "+
					"VALUES ($1, $2, $3, $4, NOW()) "+
					"ON CONFLICT(id) "+
					"DO UPDATE SET "+
					"delta = COALESCE(metrics.delta, 0) + EXCLUDED.delta, "+
					"value = EXCLUDED.value, "+
					"updated_at = EXCLUDED.updated_at "+
					"WHERE metrics.type = EXCLUDED.type "+
					"RETURNING id, type, delta, value",
			)
			if err != nil {
				return err
			}
			defer stmt.Close()

			for _, m := range mlist {

				var metric model.Metrics

				err := stmt.
					QueryRowContext(ctx, m.ID, m.MType, m.Delta, m.Value).
					Scan(&metric.ID, &metric.MType, &metric.Delta, &metric.Value)

				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf(
						"metric %q: type change is not supported", m.ID,
					)
				}
				if err != nil {
					return fmt.Errorf("upsert error: %q %w", m.ID, err)
				}

				attemptUpdated = append(attemptUpdated, metric)
			}

			err = tx.Commit()
			if err != nil {
				return &errorshandler.CommitError{Err: err}
			}
			updated = attemptUpdated

			return nil
		},
		[]errorshandler.Classifier{
			errorshandler.NewPostgresErrorClassifier(),
			errorshandler.NewNetworkErrorClassifier(),
		},
		[]time.Duration{
			1 * time.Second,
			3 * time.Second,
			5 * time.Second,
		},
		3,
	)
	if err != nil {
		return nil, err
	}

	return updated, nil
}

// Ping проверяет доступность PostgreSQL с учётом срока действия ctx.
func (storage *DBStorage) Ping(ctx context.Context) error {
	return storage.connection.PingContext(ctx)
}

// Close закрывает пул соединений с PostgreSQL.
func (storage *DBStorage) Close() error {
	return storage.connection.Close()
}

// Migrate применяет к db новые миграции из каталога migrations
// относительно текущего рабочего каталога.
func (storage *DBStorage) Migrate(db *sql.DB) error {
	driver, err := postgres.WithInstance(db, &postgres.Config{})
	if err != nil {
		return err
	}
	m, err := migrate.NewWithDatabaseInstance(
		"file://migrations",
		"postgres",
		driver,
	)
	if err != nil {
		return err
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

// NewDBStorage открывает соединение через драйвер pgx, проверяет его
// и применяет миграции. После работы вызовите [DBStorage.Close].
func NewDBStorage(dsn string, log *zap.SugaredLogger) (*DBStorage, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	var storage = &DBStorage{
		connection: db,
		log:        log,
	}
	if err := storage.Migrate(db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return storage, nil
}

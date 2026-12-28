// Command server принимает HTTP-запросы на запись и чтение метрик.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/caarlos0/env/v11"
	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/k057ya/go-metrics/internal/config"
	"github.com/k057ya/go-metrics/internal/handler"
	"github.com/k057ya/go-metrics/internal/logger"
	"github.com/k057ya/go-metrics/internal/middleware"
	"github.com/k057ya/go-metrics/internal/repository"
	"go.uber.org/zap"
)

// EnvConfig содержит параметры сервера, прочитанные из переменных окружения.
type EnvConfig struct {
	Address       string `env:"ADDRESS"`
	StoreInterval string `env:"STORE_INTERVAL"`
	StoragePath   string `env:"FILE_STORAGE_PATH"`
	Restore       bool   `env:"RESTORE"`
	DatabaseDsn   string `env:"DATABASE_DSN"`
	SignatureKey  string `env:"KEY"`
	AuditFile     string `env:"AUDIT_FILE"`
	AuditURL      string `env:"AUDIT_URL"`
}

func main() {
	// Init logger
	log, err := logger.New("info")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot initialize logger:", err)
		os.Exit(1)
	}

	// Prepare config
	parseFlags(log.Named("server_config"))
	if err := parseEnv(log.Named("server_config")); err != nil {
		log.Warnw("Unable to parse ENV-vars, falling back to flag values", zap.Error(err))
	}

	if err := run(log, *config.Audit); err != nil {
		log.Errorw("Server failed", zap.Error(err))
		_ = log.Sync()
		os.Exit(1)
	}
	_ = log.Sync()
}

func run(log *zap.SugaredLogger, audit config.AuditConfig) (runErr error) {
	var audited *repository.AuditableStorage
	if audit.File != "" || audit.URL != "" {
		audited = &repository.AuditableStorage{Log: log.Named("audit")}
		if audit.URL != "" {
			listener, err := repository.NewHTTPAuditListener(audit.URL)
			if err != nil {
				return err
			}
			audited.AddListener(listener)
		}
		if audit.File != "" {
			listener, err := repository.NewFileAuditListener(audit.File)
			if err != nil {
				return err
			}
			defer func() {
				runErr = errors.Join(runErr, listener.Close())
			}()
			audited.AddListener(listener)
		}
	}

	storage, err := getStorage(log)
	if err != nil {
		return fmt.Errorf("initialize storage: %w", err)
	}
	if audited != nil {
		audited.Storage = storage
		storage = audited
	}

	// Init router
	router := newRouter(storage, config.SignatureConfig.Key, log)

	// Start server
	log.Infof("Starting server on %s...", config.ServerConfig.String())
	return http.ListenAndServe(config.ServerConfig.String(), router)
}

func newRouter(storage repository.Storage, signatureKey string, log *zap.SugaredLogger) *chi.Mux {
	router := chi.NewRouter()
	// Add Middlewares:
	// - client ip addr
	router.Use(middleware.WithClientIP)
	// - chi middleware to strip trailing slash
	router.Use(chimiddleware.StripSlashes)

	// - gzip compression middleware
	router.Use(middleware.Compress(log.Named("gzip")))
	// При наличии ключа проверяем переданные подписи и подписываем ответы.
	if signatureKey != "" {
		router.Use(middleware.CheckAndSign(signatureKey, log.Named("signer")))
	}

	// - logger middleware for all routes
	router.Use(middleware.Log(log.Named("http")))

	handlerLog := log.Named("handler")

	listController := func(w http.ResponseWriter, req *http.Request) {
		handler.ListAllMetrics(w, req, storage, handlerLog)
	}
	valueController := func(w http.ResponseWriter, req *http.Request) {
		handler.PrintMetricHandler(w, req, storage, handlerLog)
	}
	updateController := func(w http.ResponseWriter, req *http.Request) {
		handler.UpdateMetricsHandler(w, req, storage, handlerLog)
	}

	pingDBController := func(w http.ResponseWriter, req *http.Request) {
		handler.PingDB(w, req, storage)
	}

	updateBatchController := func(w http.ResponseWriter, req *http.Request) {
		handler.UpdateBatchHandler(w, req, storage, handlerLog)
	}

	// List all metrics
	router.Get("/", listController)

	// Get specific metric value
	router.Route("/value", func(router chi.Router) {
		router.Get("/{type}/{metric}", valueController) // Plain
		router.Post("/", valueController)               // JSON
	})

	// Insert or update metric
	router.Route("/update", func(router chi.Router) {
		router.Post("/{type}/{metric}/{value}", updateController) // Plain
		router.Post("/", updateController)                        // JSON
	})

	router.Post("/updates", updateBatchController)

	// Ping DB-connection
	router.Get("/ping", pingDBController)

	return router
}

func getStorage(log *zap.SugaredLogger) (repository.Storage, error) {
	var (
		storage repository.Storage
		err     error
	)

	// Init DB connection
	if config.DatabaseConfig.Dsn != "" {
		storage, err = repository.NewDBStorage(config.DatabaseConfig.Dsn, log.Named("db_storage"))
		if err != nil {
			log.Named("storage").Warnw("Error setting up database connection", zap.Error(err))
		} else {
			return storage, err
		}
	}

	// Init mem storage
	storage, err = repository.NewMemStorage(
		context.Background(),
		config.StorageConfig.BackupFilePath,
		config.StorageConfig.Restore,
		config.StorageConfig.BackupInterval,
		log.Named("mem_storage"),
	)
	if err != nil {
		log.Named("storage").Warnw("Unable to initialize mem/file storage", zap.Error(err))
		return nil, err
	}

	return storage, nil
}

func parseEnv(log *zap.SugaredLogger) error {
	var cfg EnvConfig
	err := env.Parse(&cfg)
	if err != nil {
		return err
	}
	if cfg.Address != "" {
		if err := config.ServerConfig.Set(cfg.Address); err != nil {
			log.Warnf("cannot set %s from env, falling back to `%s`. Error: %s", "Address", config.ServerConfig.String(), err)
		}
	}
	if cfg.Restore {
		config.StorageConfig.Restore = cfg.Restore
	}
	if cfg.StoragePath != "" {
		config.StorageConfig.BackupFilePath = cfg.StoragePath
	}
	if cfg.StoreInterval != "" {
		if err := config.StorageConfig.SetBackupInterval(cfg.StoreInterval); err != nil {
			log.Warnf("cannot set %s from env, falling back to `%s`. Error: %s", "StoreInterval", config.StorageConfig.BackupInterval.String(), err)
		}
	}
	if cfg.DatabaseDsn != "" {
		if err := config.DatabaseConfig.Set(cfg.DatabaseDsn); err != nil {
			log.Warnf("cannot set %s from env. Error %s", "DatabaseDsn", err)
		}
	}
	if cfg.SignatureKey != "" {
		config.SignatureConfig.Key = cfg.SignatureKey
	}

	if cfg.AuditFile != "" {
		config.Audit.File = cfg.AuditFile
	}

	if cfg.AuditURL != "" {
		config.Audit.URL = cfg.AuditURL
	}

	return nil
}

func parseFlags(log *zap.SugaredLogger) {
	flag.Var(config.ServerConfig, "a", "Server host and port")
	flag.Func("i", "Backup interval in seconds, `0` for sync",
		func(value string) error {
			if err := config.StorageConfig.SetBackupInterval(value); err != nil {
				log.Warnf("invalid interval, using default %s", config.StorageConfig.BackupInterval)
			}
			return nil
		},
	)
	flag.StringVar(&config.StorageConfig.BackupFilePath, "f", "", "Path of a storage file")
	flag.BoolVar(&config.StorageConfig.Restore, "r", false, "`true` if need to restore at startup")
	flag.StringVar(&config.DatabaseConfig.Dsn, "d", "", "Database connection DSN string")
	flag.StringVar(&config.SignatureConfig.Key, "k", "", "Key for signing requests")

	// Audit
	flag.StringVar(&config.Audit.File, "audit-file", "", "File path to write audit events")
	flag.StringVar(&config.Audit.URL, "audit-url", "", "URL to send audit events")

	flag.Parse()
}

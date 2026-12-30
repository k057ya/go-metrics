// Command server принимает HTTP-запросы на запись и чтение метрик.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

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

const shutdownTimeout = 10 * time.Second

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, log, *config.Audit)
	stop()
	if err != nil {
		log.Errorw("Server failed", zap.Error(err))
		_ = log.Sync()
		os.Exit(1)
	}
	_ = log.Sync()
}

func run(ctx context.Context, log *zap.SugaredLogger, audit config.AuditConfig) (runErr error) {
	var listeners []repository.Listener
	if audit.URL != "" {
		listener, err := repository.NewHTTPAuditListener(audit.URL)
		if err != nil {
			return err
		}
		listeners = append(listeners, listener)
	}
	if audit.File != "" {
		listener, err := repository.NewFileAuditListener(audit.File)
		if err != nil {
			return err
		}
		defer func() {
			runErr = errors.Join(runErr, listener.Close())
		}()
		listeners = append(listeners, listener)
	}

	base, err := getStorage(ctx, log)
	if err != nil {
		return fmt.Errorf("initialize storage: %w", err)
	}
	defer func() {
		runErr = errors.Join(runErr, base.Close())
	}()

	var storage repository.Storage = base
	if len(listeners) > 0 {
		audited := &repository.AuditableStorage{Storage: storage, Log: log.Named("audit")}
		for _, listener := range listeners {
			audited.AddListener(listener)
		}
		// Завершаем доставку до закрытия файла аудита.
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			runErr = errors.Join(runErr, audited.Shutdown(ctx))
		}()
		storage = audited
	}

	listener, err := net.Listen("tcp", config.ServerConfig.String())
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           newRouter(storage, config.SignatureConfig.Key, log),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       8 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       15 * time.Second,
	}
	log.Infof("Starting server on %s...", listener.Addr())
	return serve(ctx, server, listener, shutdownTimeout)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration) error {
	var serveErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveErr = server.Serve(listener)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}

	// Даём активным запросам завершиться и при сигнале, и при ошибке приёма соединений.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := server.Shutdown(shutdownCtx)
	if err != nil {
		err = errors.Join(err, server.Close())
	}
	<-done
	if errors.Is(serveErr, http.ErrServerClosed) {
		return err
	}
	return errors.Join(err, serveErr)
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

type serverStorage interface {
	repository.Storage
	io.Closer
}

func getStorage(ctx context.Context, log *zap.SugaredLogger) (serverStorage, error) {
	// Init DB connection
	if config.DatabaseConfig.Dsn != "" {
		storage, err := repository.NewDBStorage(config.DatabaseConfig.Dsn, log.Named("db_storage"))
		if err != nil {
			log.Named("storage").Warnw("Error setting up database connection", zap.Error(err))
		} else {
			return storage, nil
		}
	}

	// Init mem storage
	storage, err := repository.NewMemStorage(
		ctx,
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

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"oksana-vpn-wireguard/internal/api"
	"oksana-vpn-wireguard/internal/config"
	"oksana-vpn-wireguard/internal/installer"
	"oksana-vpn-wireguard/internal/storage"
	"oksana-vpn-wireguard/internal/system"
	"oksana-vpn-wireguard/internal/wireguard"
)

type Application struct {
	server *http.Server
	store  *storage.SQLiteRepository
	logger *slog.Logger
}

func LoadConfig(path string) (*config.Config, error) {
	return config.Load(path)
}

func New(cfg *config.Config, logger *slog.Logger) (*Application, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	runner := system.NewExecRunner(logger)
	detector := system.NewDetector()
	store, err := storage.NewSQLiteRepository(cfg.Paths.SQLitePath)
	if err != nil {
		return nil, fmt.Errorf("create sqlite repository: %w", err)
	}

	wgService := wireguard.NewService(cfg, store, runner, logger)
	installerService := installer.NewService(cfg, store, runner, detector, wgService, logger)

	handler := api.NewHandler(cfg, installerService, wgService, logger)

	server := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           handler.Router(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	return &Application{
		server: server,
		store:  store,
		logger: logger,
	}, nil
}

func (a *Application) Run(ctx context.Context) error {
	errCh := make(chan error, 1)

	go func() {
		a.logger.Info("http server starting", "listen", a.server.Addr)
		err := a.server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		a.logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil {
			return err
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := a.server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown http server: %w", err)
	}

	if err := a.store.Close(); err != nil {
		return fmt.Errorf("close repository: %w", err)
	}

	return nil
}

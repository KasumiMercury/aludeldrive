package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/admin"
	"github.com/KasumiMercury/aludeldrive/server/internal/change"
	"github.com/KasumiMercury/aludeldrive/server/internal/config"
	"github.com/KasumiMercury/aludeldrive/server/internal/server"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/sqlite"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aludel:", err)
		os.Exit(1)
	}
}

const usage = "usage: aludel serve|migrate|admin users [-config path]"

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "migrate":
		return migrate(args[1:])
	case "admin":
		if len(args) < 2 || args[1] != "users" {
			return errors.New(usage)
		}

		return adminUsers(args[2:])
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

func loadConfig(name string, args []string) (config.Config, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)

	configPath := fs.String("config", "", "path to aludel.yaml")
	if err := fs.Parse(args); err != nil {
		return config.Config{}, err
	}

	if fs.NArg() > 0 {
		return config.Config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	return config.Load(*configPath)
}

func databasePath(cfg config.Config) (string, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return "", fmt.Errorf("create data directory: %w", err)
	}

	return filepath.Join(cfg.DataDir, "aludel.db"), nil
}

func socketPath(cfg config.Config) string {
	return filepath.Join(cfg.DataDir, "aludel.sock")
}

func migrate(args []string) error {
	cfg, err := loadConfig("migrate", args)
	if err != nil {
		return err
	}

	path, err := databasePath(cfg)
	if err != nil {
		return err
	}

	schema, err := sqlite.Migrate(path)
	if err != nil {
		return err
	}

	slog.Info("schema is up to date", "schema", schema)

	return nil
}

func adminUsers(args []string) error {
	cfg, err := loadConfig("admin users", args)
	if err != nil {
		return err
	}

	users, err := admin.Users(context.Background(), socketPath(cfg))
	if err != nil {
		return err
	}

	for _, u := range users {
		_, _ = fmt.Fprintf(os.Stdout, "%s %q\n", u.ID, u.Name)

		for _, i := range u.Identities {
			_, _ = fmt.Fprintf(os.Stdout, "  %s %q (subject %q)\n", i.ProviderID, i.Display, i.Subject)
		}
	}

	return nil
}

func serve(args []string) (err error) {
	cfg, err := loadConfig("serve", args)
	if err != nil {
		return err
	}

	path, err := databasePath(cfg)
	if err != nil {
		return err
	}

	st, err := sqlite.Open(path)
	if err != nil {
		return err
	}

	defer func() { err = errors.Join(err, st.Close()) }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	adminListener, err := admin.Listen(ctx, socketPath(cfg))
	if err != nil {
		return err
	}

	applier := change.New(st, cfg.DataDir)
	if err := applier.Recover(ctx); err != nil {
		return errors.Join(err, adminListener.Close())
	}

	adminSrv := &http.Server{Handler: admin.NewHandler(st), ReadHeaderTimeout: 10 * time.Second}
	defer func() { _ = adminSrv.Close() }()

	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           server.NewHandler(version, st, applier),
		Protocols:         &protocols,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errc := make(chan error, 2)

	go func() {
		errc <- adminSrv.Serve(adminListener)
	}()

	go func() {
		slog.Info("listening", "addr", cfg.Listen, "tls", cfg.TLS.Enabled(), "version", version)

		if cfg.TLS.Enabled() {
			errc <- srv.ListenAndServeTLS(cfg.TLS.CertFile, cfg.TLS.KeyFile)
		} else {
			errc <- srv.ListenAndServe()
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return srv.Shutdown(shutdownCtx)
}

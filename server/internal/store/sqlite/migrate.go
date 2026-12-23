package sqlite

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Migrate(path string) (version uint, err error) {
	err = withMigrator(path, func(m *migrate.Migrate, _ uint) error {
		if err := up(m); err != nil {
			return err
		}

		version, _, err = m.Version()

		return err
	})

	return version, err
}

func prepareSchema(path string) error {
	return withMigrator(path, func(m *migrate.Migrate, latest uint) error {
		current, dirty, err := m.Version()

		switch {
		case errors.Is(err, migrate.ErrNilVersion):
			return up(m)
		case err != nil:
			return fmt.Errorf("read schema version: %w", err)
		case dirty:
			return fmt.Errorf("schema version %d was left half applied; restore the database from a backup", current)
		case current < latest:
			return fmt.Errorf("schema version %d is older than %d; run \"aludel migrate\"", current, latest)
		case current > latest:
			return fmt.Errorf("schema version %d is newer than %d; update aludel", current, latest)
		}

		return nil
	})
}

func up(m *migrate.Migrate) error {
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}

	return nil
}

func withMigrator(path string, fn func(m *migrate.Migrate, latest uint) error) (err error) {
	src, err := iofs.New(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	latest, err := latestVersion(src)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	conn, err := openDB(path)
	if err != nil {
		return err
	}

	drv, err := migratesqlite.WithInstance(conn, &migratesqlite.Config{MigrationsTable: "", DatabaseName: "", NoTxWrap: false})
	if err != nil {
		return errors.Join(fmt.Errorf("prepare migrations: %w", err), conn.Close())
	}

	m, err := migrate.NewWithInstance("iofs", src, "sqlite", drv)
	if err != nil {
		return errors.Join(fmt.Errorf("prepare migrations: %w", err), conn.Close())
	}

	defer func() {
		srcErr, dbErr := m.Close()
		err = errors.Join(err, srcErr, dbErr)
	}()

	return fn(m, latest)
}

func latestVersion(src source.Driver) (uint, error) {
	version, err := src.First()
	if err != nil {
		return 0, err
	}

	for {
		next, err := src.Next(version)
		if errors.Is(err, fs.ErrNotExist) {
			return version, nil
		}

		if err != nil {
			return 0, err
		}

		version = next
	}
}

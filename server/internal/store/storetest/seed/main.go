package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	_ "modernc.org/sqlite"

	"github.com/KasumiMercury/aludeldrive/server/internal/store/storetest"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: seed <database>")
	}

	conn, err := sql.Open("sqlite", os.Args[1])
	if err != nil {
		return err
	}

	defer func() { _ = conn.Close() }()

	a, err := storetest.Seed(context.Background(), conn, time.Now().Add(time.Hour))
	if err != nil {
		return err
	}

	_, err = fmt.Fprintln(os.Stdout, a.Token, a.UserID, a.DeviceID)

	return err
}

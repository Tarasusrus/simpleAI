// Command finance-report exports the journal view without running the bot or migrations.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"simpleAI/internal/analytics"
	"simpleAI/internal/budget"
	"simpleAI/internal/txedit"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, "default_transaction_read_only=on")
	if err != nil {
		return errors.New("неверные параметры подключения")
	}
	defer pool.Close()
	report, err := analytics.Build(ctx, txedit.NewService(budget.NewStore(pool), nil), analytics.Today(), true)
	if err != nil {
		return errors.New("не удалось прочитать журнал")
	}
	if err = json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return errors.New("не удалось сформировать отчёт")
	}
	return nil
}

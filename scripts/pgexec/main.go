// Command pgexec runs SQL statements against PANEL_DATABASE_URL, one per
// argument. The PostgreSQL smoke test uses it so it needs no psql client.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, os.Getenv("PANEL_DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgexec: connect:", err)
		os.Exit(1)
	}
	defer conn.Close(ctx)
	for _, statement := range os.Args[1:] {
		if _, err := conn.Exec(ctx, statement); err != nil {
			fmt.Fprintf(os.Stderr, "pgexec: %v\n", err)
			os.Exit(1)
		}
	}
}

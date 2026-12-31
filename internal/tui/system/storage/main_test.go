package storage

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

func TestMain(m *testing.M) { harness.Main(m, write) }

// writes names the variable that tells the program of this package which database to write to.
const writes = "STORAGE_TEST_DATABASE"

// write is another process in the middle of a change: it holds the write lock of a database until its standard input closes.
func write() error {
	db, err := sql.Open("sqlite", os.Getenv(writes))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	fmt.Println("holding")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_, err = db.Exec("ROLLBACK")
	return err
}

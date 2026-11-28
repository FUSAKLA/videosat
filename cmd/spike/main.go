// Spike: verifies modernc.org/sqlite on the target platform (e.g. Raspberry Pi 3, ARMv7).
// Creates a table, writes, reads and does VACUUM INTO. Usage: spike [directory].
package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "SPIKE SELHAL:", err)
		os.Exit(1)
	}
	fmt.Println("SPIKE OK")
}

func run() error {
	dir := os.TempDir()
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	dir, err := os.MkdirTemp(dir, "videosat-spike-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "spike.db")+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if _, err := db.Exec(`INSERT INTO t(name) VALUES (?)`, "Zvířátka"); err != nil {
		return fmt.Errorf("insert: %w", err)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM t WHERE id = 1`).Scan(&name); err != nil || name != "Zvířátka" {
		return fmt.Errorf("select: %q %w", name, err)
	}
	if _, err := db.Exec(`VACUUM INTO ?`, filepath.Join(dir, "copy.db")); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	fmt.Println("sqlite zapis/cteni/VACUUM INTO funguje, vysledek:", name)
	return nil
}

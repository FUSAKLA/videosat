package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/exchange"
)

// readPassphrase reads the passphrase from a file ("-" is the standard input); only the first line counts. A file keeps the
// passphrase out of the shell history and of the list of processes.
func readPassphrase(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("the passphrase file is empty")
	}
	return line, nil
}

// exportCmd: videosat export [-o file] [--passphrase-file file]
func exportCmd(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	out := fs.String("o", "", "the file to write (the standard output when empty)")
	passFile := fs.String("passphrase-file", "", "encrypt the links to the sources with the passphrase in this file (- = standard input)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pass, err := readPassphrase(*passFile)
	if err != nil {
		return err
	}
	return withStore(false, func(ctx context.Context, _ *config.Config, st *db.Store) error {
		all, err := st.LoadAll(ctx)
		if err != nil {
			return err
		}
		w := io.Writer(os.Stdout)
		if *out != "" {
			f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return err
			}
			defer f.Close()
			w = f
		}
		if err := exchange.Export(w, all, exchange.ExportOptions{Passphrase: pass}); err != nil {
			return err
		}
		if *out != "" {
			fmt.Fprintf(os.Stderr, "exported %d titles to %s\n", len(all), *out)
		}
		return nil
	})
}

// importCmd: videosat import <file> [--passphrase-file file] [--dry-run] [--prefer mine|theirs]
func importCmd(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	passFile := fs.String("passphrase-file", "", "the passphrase of the encrypted links (- = standard input)")
	dry := fs.Bool("dry-run", false, "only show what would happen")
	prefer := fs.String("prefer", "mine", "who wins where both have a different value: mine (the catalog) or theirs (the file)")
	// the file may stand before or after the flags
	var file string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		file, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if file == "" && fs.NArg() == 1 {
		file = fs.Arg(0)
	}
	if file == "" || *prefer != "mine" && *prefer != "theirs" {
		return errors.New("usage: videosat import <file> [--passphrase-file <file>] [--dry-run] [--prefer mine|theirs]")
	}
	pass, err := readPassphrase(*passFile)
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	parsed, err := exchange.Parse(f)
	if err != nil {
		return err
	}
	if pass != "" || !*dry {
		if err := parsed.Decrypt(pass); err != nil {
			return err
		}
	}
	return withStore(false, func(ctx context.Context, _ *config.Config, st *db.Store) error {
		all, err := st.LoadAll(ctx)
		if err != nil {
			return err
		}
		p := exchange.BuildPlan(parsed, all)
		c := p.Counts()
		fmt.Printf("%d titles in the file: %d new, %d unchanged, %d to fill in, %d in conflict, %d locked, %d invalid\n",
			len(p.Items), c[exchange.StatusNew], c[exchange.StatusSame], c[exchange.StatusFill], c[exchange.StatusConflict], c[exchange.StatusLocked], c[exchange.StatusInvalid])
		choices := map[int]exchange.Choice{}
		for _, it := range p.Items {
			switch it.Status {
			case exchange.StatusInvalid:
				fmt.Printf("  invalid: %s: %s\n", it.Title.Name, it.Problem)
			case exchange.StatusConflict:
				fmt.Printf("  conflict: %s\n", it.Title.Name)
				for _, ch := range it.Changes {
					if ch.Conflict {
						fmt.Printf("      %s: %q (catalog) / %q (file)\n", where(ch), clip(ch.Old), clip(ch.New))
					}
				}
			}
			if *prefer == "theirs" {
				choices[it.Index] = exchange.Theirs
			}
		}
		if *dry {
			return nil
		}
		res, err := p.Apply(ctx, st, choices)
		if err != nil {
			return fmt.Errorf("nothing was imported: %w", err)
		}
		fmt.Printf("imported: %d added, %d changed, %d skipped, %d episodes added\n", res.Created, res.Updated, res.Skipped, res.Episodes)
		fmt.Println("a running server shows the changes after a restart; the images are made by Aktualizovat in the administration (Tituly)")
		return nil
	})
}

func where(c exchange.Change) string {
	switch {
	case c.Episode > 0:
		return fmt.Sprintf("season %d, episode %d, %s", c.Season, c.Episode, c.Field)
	case c.Season > 0:
		return fmt.Sprintf("season %d, %s", c.Season, c.Field)
	}
	return c.Field
}

func clip(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

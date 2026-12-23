package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/IPTVOS/iptvos/panel/internal/backup"
)

// backupRestore puts a backup of the panel back on this server (the
// installer's --restore, `iptvos restore`):
//
//	iptv-core backup-restore -in <file> [-env-out <file>] [-data-dir <dir>]
//
// DATABASE_URL names an empty database and a login that may create the
// schema (the database superuser); pg_restore is taken from PG_BIN_DIR
// (else PATH). The passphrase comes from IPTVOS_BACKUP_PASSPHRASE or
// -passphrase-file. The settings the backup carries (backup.SettingKeys) are
// written to -env-out as KEY=VALUE lines for the host to merge into .env.
// Exit code 3: wrong passphrase (or a damaged file).
func backupRestore(args []string) int {
	fs := flag.NewFlagSet("backup-restore", flag.ContinueOnError)
	in := fs.String("in", "", "the backup file")
	envOut := fs.String("env-out", "", "write the backup's settings here (KEY=VALUE)")
	dataDir := fs.String("data-dir", "", "DATA_DIR: where the backup's files go")
	passFile := fs.String("passphrase-file", "", "read the passphrase from this file (else IPTVOS_BACKUP_PASSPHRASE)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || os.Getenv("DATABASE_URL") == "" {
		fmt.Fprintln(os.Stderr, "usage: DATABASE_URL=… iptv-core backup-restore -in <file> [-env-out <file>] [-data-dir <dir>]")
		return 2
	}
	pass := os.Getenv("IPTVOS_BACKUP_PASSPHRASE")
	if *passFile != "" {
		b, err := os.ReadFile(*passFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "backup-restore:", err)
			return 2
		}
		pass = strings.TrimRight(string(b), "\r\n")
	}
	if pass == "" {
		fmt.Fprintln(os.Stderr, "backup-restore: no passphrase (IPTVOS_BACKUP_PASSPHRASE or -passphrase-file)")
		return 2
	}
	f, err := os.Open(*in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "backup-restore:", err)
		return 1
	}
	defer f.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	man, err := backup.Restore(ctx, f, []byte(pass), backup.RestoreOptions{
		DatabaseURL: os.Getenv("DATABASE_URL"), PgBinDir: os.Getenv("PG_BIN_DIR"), SettingsOut: *envOut, DataDir: *dataDir,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "backup-restore:", err)
		if errors.Is(err, backup.ErrPassphrase) {
			return 3
		}
		return 1
	}
	fmt.Fprintf(os.Stderr, "restored the backup of %s made by IPTV OS %s\n", man.Created.Format("2006-01-02 15:04 UTC"), man.Version)
	return 0
}

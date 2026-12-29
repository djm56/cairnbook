package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/server"
)

// defaultServeAddr is what cairnbook serve listens on when --addr is not given: loopback, on
// 8788, the port of the server example in DESIGN.md §2.1. Any other address needs TLS or
// --behind-proxy, and at least one API key (D20, DESIGN §8).
const defaultServeAddr = "127.0.0.1:8788"

// runServe is the sub-command `cairnbook serve` (DESIGN.md §5.2, §5.3; D20). It reads the
// flags and hands them to server.Run, which holds the bind rules, the store and the
// listener. This package names none of them, so the reach guard keeps the client side of
// the binary free of a database and a listener.
//
// Exit codes: 0 when the server stops on a signal, 1 when it fails to start or stop, 2
// for a usage error. `--help` prints to stdout and exits 0.
func runServe(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("cairnbook serve", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	addr := fl.String("addr", defaultServeAddr, "host:port to listen on; loopback by default")
	db := fl.String("db", "", "the SQLite file the server keeps its data in (required)")
	certFile := fl.String("tls-cert", "", "PEM certificate file; give it with --tls-key")
	keyFile := fl.String("tls-key", "", "PEM private key file; give it with --tls-cert")
	behindProxy := fl.Bool("behind-proxy", false, "a proxy in front terminates TLS, so a non-loopback --addr needs no certificate")
	backupDir := fl.String("backup-dir", "", "the folder that holds the backup copies (cairnbook-<UTC stamp>.db); /readyz and the dashboard warn when the newest is too old. The server only reads it. Empty: the backup is not monitored")
	backupMaxAge := fl.Duration("backup-max-age", server.DefaultBackupMaxAge, "how old the newest backup copy may be before it counts as too old, such as 36h; used only with --backup-dir")
	diskMinFree := fl.String("disk-min-free", "1GiB", "the free space on the database's disk under which /readyz fails, such as 1GiB or 512MiB; 0 turns the check off")
	secretKeyFile := fl.String("secret-key-file", "", "the file that holds the key the add-ons' provider keys are encrypted with: 64 hex characters (openssl rand -hex 32), mode 0600 or 0400, owned by the service user. The server refuses to start when group or others can read it. Empty: the systemd credential cairnbook-secret-key in $CREDENTIALS_DIRECTORY is used if there is one, and otherwise no provider key can be stored")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(stdout)
			fmt.Fprintln(stdout, "Usage: cairnbook serve --db <file> [flags]")
			fl.PrintDefaults()
			return 0
		}
		fmt.Fprintf(stderr, "cairnbook serve: %v; run cairnbook serve --help for the flags\n", err)
		return 2
	}
	if fl.NArg() > 0 {
		fmt.Fprintf(stderr, "cairnbook serve: takes flags only, got %q\n", fl.Args())
		return 2
	}
	if *db == "" {
		fmt.Fprintln(stderr, "cairnbook serve: needs --db <file>: the SQLite file the server keeps its data in")
		return 2
	}
	if (*certFile == "") != (*keyFile == "") {
		fmt.Fprintln(stderr, "cairnbook serve: --tls-cert and --tls-key go together: give both, or neither")
		return 2
	}

	if *backupMaxAge <= 0 {
		fmt.Fprintln(stderr, "cairnbook serve: --backup-max-age must be a positive time, such as 36h")
		return 2
	}
	minFree, err := server.ParseByteSize(*diskMinFree)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook serve: --disk-min-free: %v\n", err)
		return 2
	}

	err = server.Run(context.Background(), server.Options{
		Addr:         *addr,
		DB:           *db,
		TLSCert:      *certFile,
		TLSKey:       *keyFile,
		BehindProxy:  *behindProxy,
		Log:          stderr,
		BackupDir:    *backupDir,
		BackupMaxAge: *backupMaxAge,
		DiskMinFree:  minFree,
		Version:      version,
		// The one Cairnbook environment variable serve reads: "off" disables every add-on, for recovery
		// (PLAN D49).
		AddonsEnv:     os.Getenv(addons.EnvAddons),
		SecretKeyFile: *secretKeyFile,
		// Set by systemd for a unit with LoadCredential=, not by Cairnbook: where the credential
		// cairnbook-secret-key is when --secret-key-file is not given (PLAN M6.8 item 3).
		CredentialsDir: os.Getenv("CREDENTIALS_DIRECTORY"),
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/review"
	"github.com/djm56/cairnbook/internal/secretbox"
	"github.com/djm56/cairnbook/internal/store"
)

// Options is what cairnbook serve starts with. Addr and DB are required. TLSCert and TLSKey
// are both set or both empty. BehindProxy says a proxy in front of the server terminates
// TLS, which the bind rule accepts in place of certificate files (D20).
type Options struct {
	Addr        string    // host:port to listen on
	DB          string    // the SQLite file the server opens; it is created when absent
	TLSCert     string    // PEM certificate file, or empty for no TLS
	TLSKey      string    // PEM key file, or empty for no TLS
	BehindProxy bool      // a proxy in front terminates TLS
	Log         io.Writer // where log lines go; nil means stderr

	// BackupDir is the folder the readiness check reads to find the newest backup copy. Empty leaves
	// the backup unmonitored (state not_configured). The server only reads it.
	BackupDir string
	// BackupMaxAge is how old the newest copy may be before readiness fails. Zero means
	// DefaultBackupMaxAge; a negative value is refused.
	BackupMaxAge time.Duration
	// DiskMinFree is the free space, in bytes, under which readiness fails. Zero means no floor.
	DiskMinFree uint64
	// Version is the build's version string, shown on Admin > System.
	Version string
	// AddonsEnv is the value of CAIRNBOOK_ADDONS as the command read it. "off" forces every add-on off,
	// for recovery; any other non-empty value is logged at start and changes nothing.
	AddonsEnv string

	// SecretKeyFile is the file that holds the encryption key the add-ons' provider keys are sealed with
	// (--secret-key-file): 64 hex characters, readable only by the service user. When it is empty,
	// CredentialsDir is tried. A file that group or others can read, or that holds no key, stops the server
	// from starting; one that does not exist does not (see loadSecretBox).
	SecretKeyFile string
	// CredentialsDir is the value of CREDENTIALS_DIRECTORY, which systemd sets for a unit with
	// LoadCredential=. The credential cairnbook-secret-key in it is the encryption key when SecretKeyFile
	// is empty.
	CredentialsDir string
}

// Run serves the API until ctx is done or a SIGINT or SIGTERM arrives, then shuts down
// within shutdownTimeout. It refuses what the bind rules forbid before it opens the
// database, and a non-loopback bind with no active key before it listens. Its log lines
// never carry a header, a body, or a key.
func Run(ctx context.Context, o Options) error {
	if o.Log == nil {
		o.Log = os.Stderr
	}
	if err := checkOptions(o); err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(o.Addr)
	if err != nil {
		return fmt.Errorf("cairnbook serve: --addr %q: %w", o.Addr, err)
	}
	ips, err := ResolveHost(ctx, host)
	if err != nil {
		return fmt.Errorf("cairnbook serve: --addr %q: %w", o.Addr, err)
	}
	loopback := Loopback(ips)
	tlsOn := o.TLSCert != ""
	if err := RequireTransport(loopback, tlsOn, o.BehindProxy); err != nil {
		return fmt.Errorf("cairnbook serve: --addr %s: %w", o.Addr, err)
	}
	var tlsCfg *tls.Config
	if tlsOn {
		if tlsCfg, err = LoadTLS(o.TLSCert, o.TLSKey); err != nil {
			return fmt.Errorf("cairnbook serve: %w", err)
		}
	}

	// The encryption key of the provider keys is read before the database is opened, so a key file with the
	// wrong mode stops the server before it changes anything.
	box, boxWarning, err := loadSecretBox(o.SecretKeyFile, o.CredentialsDir)
	if err != nil {
		return fmt.Errorf("cairnbook serve: %w", err)
	}

	st, err := openDatabase(o.DB, true)
	if err != nil {
		return fmt.Errorf("cairnbook serve: %w", err)
	}
	defer st.Close()
	keys, err := activeKeys(ctx, st)
	if err != nil {
		return fmt.Errorf("cairnbook serve: count the API keys: %w", err)
	}
	if err := RequireKeys(loopback, keys); err != nil {
		return fmt.Errorf("cairnbook serve: --addr %s: %w", o.Addr, err)
	}
	if loopback && keys == 0 {
		fmt.Fprintln(o.Log, NoKeysLine)
	}
	if line := CleartextLine(loopback, tlsOn, o.BehindProxy); line != "" {
		fmt.Fprintln(o.Log, line)
	}

	// A loopback host that resolved is listened on at the address that was checked, so
	// the bind is the one the rule saw. Any other host is listened on as given.
	listenAddr := o.Addr
	if loopback {
		listenAddr = net.JoinHostPort(ips[0].String(), port)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("cairnbook serve: listen on %s: %w", listenAddr, err)
	}

	logger := newLogger(o.Log)
	logger.Info("listening", "addr", ln.Addr().String(), "db", o.DB,
		"tls", tlsOn, "behind_proxy", o.BehindProxy, "active_keys", keys, "backup_dir", o.BackupDir)
	if boxWarning != "" {
		logger.Warn(boxWarning)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Once the stop has begun, the signal handling is released, so a second Ctrl-C during
	// the drain ends the process at once instead of being swallowed until Run returns.
	go func() {
		<-ctx.Done()
		stop()
	}()
	transport := Transport{TLS: tlsOn, BehindProxy: o.BehindProxy, Loopback: loopback}
	maxAge := o.BackupMaxAge
	if maxAge == 0 {
		maxAge = DefaultBackupMaxAge
	}
	ready := NewReadiness(st, ReadinessConfig{
		DB: o.DB, BackupDir: o.BackupDir, BackupMaxAge: maxAge, DiskMinFree: o.DiskMinFree, Version: o.Version, Logger: logger,
	})
	setup := addonSetup(o.AddonsEnv, logger)
	setup.SecretBox = box
	// The build version goes into the User-Agent of the AI review's provider requests.
	review.SetClientVersion(o.Version)
	h, stopSignIn := productionHandler(st, logger, transport, ready, setup)
	// Deferred after st.Close, so it runs first: the sign-in timer's last write and the scheduler's record
	// of a canceled run need the store.
	defer stopSignIn()
	if err := Serve(ctx, ln, h, tlsCfg, logger); err != nil {
		return fmt.Errorf("cairnbook serve: %w", err)
	}
	logger.Info("stopped")
	return nil
}

// addonSetup is the add-ons Run starts the handler with: the registry compiled into this build, and
// ForcedOff when env, the value of CAIRNBOOK_ADDONS, is "off". Any other non-empty value changes nothing
// and is logged, so a typo such as "of" is seen at start instead of silently leaving add-ons on.
func addonSetup(env string, logger *slog.Logger) AddonSetup {
	if env != "" && !addons.ForcedOff(env) {
		logger.Warn(addons.EnvAddons + " is set to a value other than off: it is ignored")
	}
	return AddonSetup{Registry: addons.Builtin(), ForcedOff: addons.ForcedOff(env)}
}

// loadSecretBox reads the encryption key of the add-ons' provider keys (internal/secretbox.Load). Nothing
// configured is the ordinary case and gives no box and no warning. A key file or credential that is named and
// does not exist gives no box and a warning for the log: this is a restore onto a host without the key, and the
// server must start, with every add-on that holds a provider key held off until the key is put back. Any other
// fault, such as a file that group or others can read or one that holds no key, is an error, and the server
// does not start. Neither the warning nor the error holds a path or any text of the file.
func loadSecretBox(keyFile, credentialsDir string) (*secretbox.Box, string, error) {
	box, err := secretbox.Load(keyFile, credentialsDir)
	switch {
	case err == nil:
		return box, "", nil
	case errors.Is(err, secretbox.ErrNotConfigured):
		return nil, "", nil
	case errors.Is(err, secretbox.ErrKeyFileMissing):
		return nil, err.Error() + ": a provider key cannot be stored or used, and an add-on that holds one stays off, until the file is put back", nil
	}
	return nil, "", fmt.Errorf("the encryption key of the provider keys: %w", err)
}

// checkOptions refuses the option values that are wrong whatever the bind is. The
// command checks the same things with its own messages; Run checks them too, so a
// caller of Run cannot skip them.
func checkOptions(o Options) error {
	if o.Addr == "" {
		return errors.New("cairnbook serve: --addr is required")
	}
	if err := checkDBPath(o.DB); err != nil {
		return fmt.Errorf("cairnbook serve: %w", err)
	}
	if (o.TLSCert == "") != (o.TLSKey == "") {
		return errors.New("cairnbook serve: --tls-cert and --tls-key go together: give both, or neither")
	}
	if o.BackupMaxAge < 0 {
		return errors.New("cairnbook serve: --backup-max-age must be a positive time, such as 36h")
	}
	return nil
}

// activeKeys counts the API keys that are not revoked.
func activeKeys(ctx context.Context, st *store.Store) (int, error) {
	n := 0
	err := st.WithReadTx(ctx, func(q store.Querier) error {
		keys, err := store.ListAPIKeys(ctx, q)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if k.RevokedAt == nil {
				n++
			}
		}
		return nil
	})
	return n, err
}

// LoadTLS reads a PEM certificate and key and returns the TLS settings of the server,
// at TLS 1.2 or later (D20). Its error names the failure, not the key's contents.
func LoadTLS(certFile, keyFile string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load the TLS certificate: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, nil
}

// newLogger returns the server's logger, writing text lines to w. The time of each line is in
// UTC, as cairnbook export and cairnbook key list print theirs, so a reader lines the log up with them
// without converting (#137).
func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{ReplaceAttr: utcTime}))
}

// utcTime is the ReplaceAttr that puts a log line's time in UTC. Other attributes are left as
// they are.
func utcTime(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
		return slog.Time(a.Key, a.Value.Time().UTC())
	}
	return a
}

// Serve serves h on ln until ctx is done, then shuts down. In-flight calls get
// shutdownTimeout to finish; any still running after it are closed. tlsCfg, when set,
// wraps ln in TLS at no less than TLS 1.2. The timeouts and the header cap are those of
// DESIGN §5.3. The server's own log lines go to logger.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, tlsCfg *tls.Config, logger *slog.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	if tlsCfg != nil {
		cfg := tlsCfg.Clone()
		if cfg.MinVersion < tls.VersionTLS12 {
			cfg.MinVersion = tls.VersionTLS12
		}
		ln = tls.NewListener(ln, cfg)
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

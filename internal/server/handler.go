package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/api"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/reviewrun"
	"github.com/djm56/cairnbook/internal/secretbox"
	"github.com/djm56/cairnbook/internal/store"
	"github.com/djm56/cairnbook/internal/ui"
)

// The limits and timeouts of the listener (DESIGN §5.3, D20). They are fixed rather than
// flags, so every server runs with the same bounds.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 64 << 10
	// bodyAllowance is added to the handler's body cap for the whole server. The
	// handler's own 413 is the answer a client sees for a body just over 1 MiB, and this
	// outer cap stops a body that is far larger before it is read at all.
	bodyAllowance = 64 << 10
	// shutdownTimeout bounds how long in-flight calls may run after a stop signal.
	shutdownTimeout = 10 * time.Second
)

// Transport is how the server is reached. The web UI needs it for its cookie's Secure
// flag, the https scheme of a form's Origin, and HSTS (DESIGN §5.5). Run sets it from the
// flags and the listen address.
type Transport struct {
	TLS         bool // the server serves TLS itself (--tls-cert and --tls-key)
	BehindProxy bool // a proxy in front terminates TLS (--behind-proxy)
	Loopback    bool // the listen address is a loopback address
}

// productionHandler is the handler a served server runs, and the stop function Run calls
// after the listener has drained. It is the only handler a served server uses. Password sign-in
// is ON (M6.6 phase C): the sign-in page holds the password form (POST /ui/signin) and the key
// form on its own route (POST /ui/signin/key, DESIGN §5.6.4), both behind the sign-in CSRF check
// and the shared per-address throttle, the key form goes through core.KeySignIn, and the password
// change page is wired. The handler holds the calls under /v1, the liveness probe at /healthz, the
// web UI under /ui, and the body cap over all of them. The causes of failures and the failures of
// last_used_at go to logger. The key-only handlers the tests use (Handler, NewHandler) are in
// handler_test.go: they have none of those sign-in protections and are not in the production build.
//
// ready is the readiness checks: they answer /readyz, feed the dashboard's warnings and the Admin
// > System page. Nil leaves all three out, which only the tests build. ad is the add-ons of this
// build and whether CAIRNBOOK_ADDONS=off forces them off.
func productionHandler(st *store.Store, logger *slog.Logger, tr Transport, ready *Readiness, ad AddonSetup) (http.Handler, func()) {
	return buildHandler(st, logger, tr, true, ready, ad)
}

// AddonSetup is the add-ons a server starts with (PLAN D49): the registry of those compiled into the
// build, and whether CAIRNBOOK_ADDONS=off forces every one off. The zero value is a build with no
// add-on, which is what the tests that are not about add-ons pass.
type AddonSetup struct {
	Registry  *addons.Registry
	ForcedOff bool
	// SecretBox seals and opens the provider keys of the add-ons. Nil is a server with no encryption key
	// loaded: no key can be stored, and a stored one is reported as needing the key (PLAN M6.8 item 3).
	SecretBox *secretbox.Box
}

// buildHandler builds the server's handler, and with passwordSignIn set it wires the accounts: the UI gets
// core's PasswordSignIn (which carries the key route's throttle reservation) and PasswordChanger,
// the sign-in dummy hash is made now (DESIGN §5.6.2: made once, at server start), and the timer
// that writes each minute's suppressed-failures summary is started. The returned function stops
// that timer and writes the summary of the minute in progress, and stops the job scheduler that
// passwordSignIn also starts (scheduler.go); it is a no-op without passwordSignIn. Nothing is prepared or started when it is off, so the key-only handler of the
// tests (NewHandler, in handler_test.go) does no start-up hashing. A failure to make the dummy hash is logged and not fatal: the
// first sign-in makes it itself, and fails if entropy is still unavailable. ready is passed on to
// handler. ad is given to the core before it serves, and with passwordSignIn the keys of the addons
// table that this build does not register are logged, one line each (never fatal).
func buildHandler(st *store.Store, logger *slog.Logger, tr Transport, passwordSignIn bool, ready *Readiness, ad AddonSetup) (http.Handler, func()) {
	local := core.NewLocal(st)
	local.SetAddons(ad.Registry, ad.ForcedOff)
	local.SetSecretBox(ad.SecretBox)
	var accounts core.PasswordSignIn
	var changer core.PasswordChanger
	var keys core.OwnKeys
	var admin core.AdminAccounts
	// The AI review's "Test connection". It stays a nil interface (no button on the card) unless the add-on is
	// built in and the password sign-in, which the admin pages need, is on.
	var tester addons.ConnectionTester
	stop := func() {}
	if passwordSignIn {
		accounts, changer, keys, admin = local, local, local, local
		logAddonStart(context.Background(), local, logger, ad.ForcedOff)
		if err := local.PrepareSignIn(); err != nil {
			logger.Error("the sign-in dummy hash was not made at start", "cause", redact(err.Error()))
		}
		s, err := local.StartSignIn(func(err error) {
			logger.Error("the sign-in failure summary was not written", "cause", redact(err.Error()))
		})
		if err != nil {
			logger.Error("the sign-in summary timer did not start", "cause", redact(err.Error()))
		} else {
			stop = s
		}
		// The AI review's job is bound before the scheduler starts: the declaration in internal/addons holds no
		// Run, since the run needs core, which that package cannot import (reviewrun.Runner.Bind). A registry
		// that does not hold the add-on, as a test's may not, has nothing to bind.
		if _, ok := ad.Registry.Get(addons.AIReviewKey); ok {
			if err := (&reviewrun.Runner{Core: local, Log: logger}).Bind(ad.Registry); err != nil {
				logger.Error("the AI review's job was not bound: it will not run", "cause", redact(err.Error()))
			}
			tester = &reviewrun.Tester{Core: local, Log: logger}
		}
		// The job scheduler runs for the life of the server and starts the job of an add-on that declares one
		// only while the add-on is active (the AI review is the one add-on with a job). Its stop runs with the
		// sign-in timer's.
		stopSched := NewScheduler(st, local, ad.Registry, logger, SchedulerConfig{}).Start(context.Background())
		stopSignIn := stop
		stop = func() {
			stopSched()
			stopSignIn()
		}
	}
	return handlerWithTester(api.NewStoreLookup(st), NewSessionStore(st), local, accounts, changer, keys, admin, tester, logger, tr, ready), stop
}

// logAddonStart reports the add-on state at start: a line when CAIRNBOOK_ADDONS=off forces every add-on
// off, and a line for each row of the addons table that no add-on of this build registers. Such a row is
// ignored (it may belong to an add-on removed from this build, or one not yet added), so a failure to read
// it is logged and the server starts all the same. A warning follows for each add-on whose stored provider key
// cannot be opened (needs_key); it names the add-on and nothing of any key.
func logAddonStart(ctx context.Context, local *core.Local, logger *slog.Logger, forcedOff bool) {
	if forcedOff {
		logger.Warn("every add-on is forced off by " + addons.EnvAddons + "=off: none runs, and Admin > Add-ons cannot change them")
	}
	// The two checks are independent: a failure of the first is logged and the second still runs, because
	// the needs_key warning is the only sign of that state when no encryption key is configured.
	unknown, err := local.AddonUnknownKeys(ctx)
	if err != nil {
		logger.Error("the add-ons table was not read at start", "cause", redact(err.Error()))
	}
	for _, key := range unknown {
		logger.Warn("a row of the addons table names an add-on this build does not have: ignored", "addon", key)
	}
	// Whatever the configuration, a stored provider key that cannot be opened is said once at start: with no
	// encryption key at all there is no route or page yet that would show it. The line names the add-on only.
	held, err := local.AddonKeysNeedingKey(ctx)
	if err != nil {
		logger.Error("the provider keys were not checked at start", "cause", redact(err.Error()))
		return
	}
	for _, key := range held {
		logger.Warn("the stored provider key of an add-on cannot be opened, so the add-on is held off until the key is set again or the encryption key is put back", "addon", key)
	}
}

// handler builds the server's handler over a key lookup, a session store and a Service.
// buildHandler passes the store's; a test passes its own to reach a failure the store
// cannot give. accounts is the password sign-in the UI offers, or nil for the key form only;
// changer is the password change call of the account page, keys its own-key calls, and admin the
// calls of the /ui/admin pages, all nil with it. ready is the readiness checks, or nil for a server
// with no /readyz, no dashboard warning and no System page.
func handler(lookup auth.Lookup, sessions auth.SessionStore, svc core.Service, accounts core.PasswordSignIn, changer core.PasswordChanger, keys core.OwnKeys, admin core.AdminAccounts, logger *slog.Logger, tr Transport, ready *Readiness) http.Handler {
	return handlerWithTester(lookup, sessions, svc, accounts, changer, keys, admin, nil, logger, tr, ready)
}

// handlerWithTester is handler with the AI review's connection tester, which buildHandler passes. Nil is a UI
// with no "Test connection" button.
func handlerWithTester(lookup auth.Lookup, sessions auth.SessionStore, svc core.Service, accounts core.PasswordSignIn, changer core.PasswordChanger, keys core.OwnKeys, admin core.AdminAccounts, tester addons.ConnectionTester, logger *slog.Logger, tr Transport, ready *Readiness) http.Handler {
	resolver := auth.NewResolver(lookup, func(err error) {
		// A failed last_used_at write does not refuse the call that used the key, but it
		// is logged, never dropped (DESIGN §5.3).
		logger.Error("last_used_at was not written", "cause", redact(err.Error()))
	})
	calls := api.Handler(svc, api.KeyCaller(resolver), failureHook(logger))
	sess := auth.NewSessions(sessions, resolver, nil, func(err error) {
		// A session failure that refuses nothing (a last_seen_at write, a cleanup) is logged
		// with the same redaction as every other cause.
		logger.Error("web UI session failure", "cause", redact(err.Error()))
	})
	// HSTS is scoped to the host name, not the port, so a trusted certificate here would
	// hold every other service on this host to https. Loopback is therefore excluded.
	hsts := tr.TLS && !tr.Loopback
	cfg := ui.Config{
		Sessions:    sess,
		Service:     svc,
		Secure:      tr.TLS || tr.BehindProxy,
		HSTS:        hsts,
		Accounts:    accounts,
		Passwords:   changer,
		Keys:        keys,
		Admin:       admin,
		AddonTester: tester,
		BehindProxy: tr.BehindProxy,
		Logger:      logger,
		Redact:      redact,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz)
	// Set only when there is one: a nil *Readiness in the interface would not be a nil Health.
	if ready != nil {
		cfg.Health = ready
		mux.HandleFunc("/readyz", readyz(ready))
	}
	web := ui.New(cfg)
	// /ui and /ui/ both go to the UI, so the redirect from /ui carries its headers and
	// the mux does not answer it itself.
	mux.Handle("/ui", web)
	mux.Handle("/ui/", web)
	mux.Handle("/", calls)
	// The mux answers an unclean path such as //ui/x with its own redirect, before it routes
	// anything, so CoverPaths sets the UI's headers outside the mux for that answer too.
	return http.MaxBytesHandler(ui.CoverPaths(hsts, mux), api.MaxBodyBytes+bodyAllowance)
}

// failureHook logs the cause of each internal failure (CONTRACT §1.2, DESIGN §5.4,
// issue #112). It logs the method, the route path and the cause, redacted. The path is
// quoted and cut to the UI's log cap (ui.LogValue, #160), so a path with a line break or
// a long length cannot forge or grow the line. It takes no header and no body, so the
// Authorization header, and the key in it, cannot reach the log through this hook.
func failureHook(logger *slog.Logger) api.FailureHook {
	return func(r *http.Request, err error) {
		logger.Error("internal failure", "method", r.Method, "path", ui.LogValue(r.URL.Path), "cause", redact(err.Error()))
	}
}

// healthz answers the liveness probe. It is GET only and needs no key. Its body is a
// fixed string that reveals no version and no configuration.
func healthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{\"status\":\"ok\"}\n")
}

// keyPattern matches an API key in text: either prefix, the one issued now or the one from
// before the rename, and the base64url characters after it. The prefix is captured, so a key
// marked as removed keeps the form it had. The count is not fixed at 43, so a key cut short,
// or one with characters added, is still removed: a fragment of a key in a cause is still a
// key in the log.
var keyPattern = regexp.MustCompile(`(` + regexp.QuoteMeta(auth.KeyPrefix) + `|` + regexp.QuoteMeta(auth.LegacyKeyPrefix) + `)[A-Za-z0-9_-]+`)

// bearerPattern matches a bearer credential in text, in case one reaches a cause.
var bearerPattern = regexp.MustCompile(`(?i)bearer\s+\S+`)

// redact removes any API key, and any bearer credential, from text before it is
// logged. The hooks take no header, so this is a second guard: a cause whose text
// carries a key is still written without it.
func redact(text string) string {
	text = keyPattern.ReplaceAllString(text, "${1}<redacted>")
	return bearerPattern.ReplaceAllString(text, "Bearer <redacted>")
}

// Package ui is the web UI of cairnbook serve: pages rendered on the server, under /ui/
// (docs/DESIGN.md §5.5, decisions D23 to D26). Every page works with no script, and the
// look is Carbon 3 (docs/WEB-UI-DESIGN.md, D39): two embedded stylesheets, tokens.css and
// app.css, with the fonts and pictures they name. Sign-in, the session rules and their lifetimes are in
// internal/auth; this package holds the routes, the forms, the headers and the pages.
//
// The package imports no store and no server (the reach guard holds it to that). It reaches
// the session table through auth.Sessions, which the server builds over the store, and the
// pages through core.Service, which the server passes in.
package ui

import (
	"bytes"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// Config is what the UI is built over.
type Config struct {
	// Sessions makes, checks and ends the sessions of the browsers.
	Sessions *auth.Sessions
	// Service is the core the pages read through, in process (DESIGN §5.5). It is required:
	// New panics without it, since no page can answer without one.
	Service core.Service
	// Secure is set when the server serves TLS itself or runs behind a proxy that
	// terminates it (DESIGN §5.5). It sets the cookie's Secure flag, its __Secure- name,
	// and the https scheme a form's Origin must carry.
	Secure bool
	// HSTS is set when the server serves TLS on a non-loopback address. The server
	// sends Strict-Transport-Security only then (DESIGN §5.5, DEPLOY.md).
	HSTS bool
	// Accounts is the password sign-in call, with the key route's throttle reservation (DESIGN
	// §5.6.4, §5.6.6). With it, POST /ui/signin is the password form, the key form is POST
	// /ui/signin/key, and the sign-in page holds both with the sign-in CSRF value. Nil means the
	// server has no password sign-in, which only the tests build: POST /ui/signin takes the key
	// form, there is no key route, and the sign-in page sets no sign-in cookie and has no throttle.
	// The server passes its core when that core implements the call. Accounts needs Passwords:
	// New panics with the one and not the other.
	Accounts core.PasswordSignIn
	// Passwords is the password change call of the account page (DESIGN §5.6.8). Nil leaves
	// /ui/account/password unrouted, which is a 404. It is required when Accounts is set, since
	// a one-time password's sign-in is sent to that page.
	Passwords core.PasswordChanger
	// Keys is the own-key calls of the account page (DESIGN §5.6.3, §5.6.8): list, make and revoke
	// the signed-in user's own keys. Nil leaves /ui/account and its key routes unrouted, which is a
	// 404. The server passes its core with Passwords.
	Keys core.OwnKeys
	// Admin is the admin calls of the /ui/admin pages (DESIGN §5.6.8, §5.6.12): users, every key,
	// and the audit trail. Nil leaves /ui/admin unrouted, which is a 404, and shows no Admin item
	// in the header. The server passes its core with Passwords.
	Admin core.AdminAccounts
	// AddonTester is the AI review's "Test connection" call (PLAN M6.8 item 10). Nil draws no button on the
	// card and answers a POST to the route with a refusal that makes no call. The server passes one when the
	// add-on is built in.
	AddonTester addons.ConnectionTester
	// Health is the server's readiness source (DESIGN §10.1). With it the dashboard warns of a failed
	// check, and, with Admin, /ui/admin/system is routed. Nil draws no warning and leaves the System
	// page unrouted, which is a 404.
	Health Health
	// BehindProxy is set when the server runs with --behind-proxy. The client address is then
	// the last X-Forwarded-For entry, not the connection's (DESIGN §5.6.6).
	BehindProxy bool
	// Logger receives the server's log lines about the UI: refused forms, and failures
	// the browser sees only as "internal error". Nil discards them.
	Logger *slog.Logger
	// Redact removes any key from a cause before it is logged. Nil keeps the cause as it
	// is, which is correct only when no cause can carry a key.
	Redact func(string) string
}

// Paths the UI answers, as DESIGN §5.5 lists them.
const (
	pathRoot    = "/ui/"
	pathSignin  = "/ui/signin"
	pathSignout = "/ui/signout"
	pathStatic  = "/ui/static/{file...}"
)

// The read pages' paths (DESIGN §5.5, Routes). Each is GET only; a POST to one is 405 from
// the mux, except where an action route shares the path, as the settings page does.
const (
	pathTasks        = "/ui/tasks"
	pathTask         = "/ui/p/{project}/tasks/{task}"
	pathLearnings    = "/ui/learnings"
	pathLearning     = "/ui/learnings/{id}"
	pathProjLearning = "/ui/p/{project}/learnings"
	pathDirectives   = "/ui/directives"
	pathDirective    = "/ui/directives/{code}"
	pathProjects     = "/ui/projects"
	pathSettings     = "/ui/projects/{project}/settings"
	pathSearch       = "/ui/search"
)

// The action paths (DESIGN §5.5, Routes). Each POST is wrapped in form, which checks the
// session, the origin, the role, the body and the CSRF value before the action runs. The
// ratify form is a GET for an operator only.
const (
	pathRatify   = "/ui/directives/new"
	pathDecide   = "/ui/learnings/{id}/decide"
	pathRetire   = "/ui/directives/{code}/retire"
	pathReaffirm = "/ui/directives/{code}/reaffirm"
	pathDecline  = "/ui/directives/proposals/{id}/decline"
)

// The body caps (DESIGN §5.5): a sign-in form is 4 KiB, any other form 64 KiB.
const (
	signinBodyCap = 4 << 10
	formBodyCap   = 64 << 10
)

// ui is the UI over one Config. It holds no request state, so its handlers are safe for
// concurrent use.
type ui struct {
	cfg Config
	log *slog.Logger
}

// New returns the UI's handler: every route under /ui/, wrapped in the security headers.
// The server mounts it at both /ui and /ui/, so the redirect from /ui carries the headers
// too. A path the UI does not list is 404, and a wrong method is 405 with Allow.
func New(cfg Config) http.Handler {
	return newUI(cfg).handler()
}

// newUI builds the UI over cfg, with a discarding logger when none is given. It panics
// when cfg has no Service: a page cannot answer without one, so a server built without it
// is a fault at start, not at the first request. It panics too when cfg has Accounts and no
// Passwords: a one-time password's sign-in is sent to the password change page, which exists only
// with Passwords, so that config would end in a 404 for the user it just signed in.
func newUI(cfg Config) *ui {
	if cfg.Service == nil {
		panic("ui: Config.Service is nil: the pages need core.Service")
	}
	if cfg.Accounts != nil && cfg.Passwords == nil {
		panic("ui: Config.Accounts is set and Config.Passwords is nil: a forced password change would have no page")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &ui{cfg: cfg, log: logger}
}

// route is one entry of the route table: the method it answers, its path pattern, and its
// handler. The mux answers another method on the same path with 405.
type route struct {
	method, pattern string
	handler         http.HandlerFunc
}

// routes is the route table of DESIGN §5.5. handler registers exactly these routes and no
// others, so a test that reads the table knows every route the mux answers.
func (u *ui) routes() []route {
	table := []route{
		{http.MethodGet, "/ui", redirectToRoot},
		{http.MethodGet, "/ui/{$}", u.page(u.dashboard)},
		{http.MethodGet, pathTasks, u.page(u.tasks)},
		{http.MethodGet, pathTask, u.page(u.task)},
		{http.MethodGet, pathLearnings, u.page(u.learnings)},
		{http.MethodGet, pathLearning, u.page(u.learning)},
		{http.MethodGet, pathProjLearning, u.page(u.projectLearnings)},
		{http.MethodGet, pathDirectives, u.page(u.directives)},
		{http.MethodGet, pathDirective, u.page(u.directive)},
		{http.MethodGet, pathProjects, u.page(u.projects)},
		{http.MethodGet, pathSettings, u.page(u.projectSettings)},
		{http.MethodGet, pathSearch, u.page(u.search)},
		{http.MethodGet, pathPrices, u.page(u.prices)},
		{http.MethodGet, pathPrefs, u.page(u.prefs)},
		{http.MethodPost, pathPrefs, u.formAnyRole(u.prefsSave)},
		{http.MethodGet, pathRatify, u.operatorPage(u.ratifyForm)},
		{http.MethodPost, pathDecide, u.form(u.learningDecide)},
		{http.MethodPost, pathDirectives, u.form(u.directiveRatify)},
		{http.MethodPost, pathRetire, u.form(u.directiveRetire)},
		{http.MethodPost, pathReaffirm, u.form(u.directiveReaffirm)},
		{http.MethodPost, pathDecline, u.form(u.proposalDecline)},
		{http.MethodPost, pathSettings, u.form(u.projectSettingsSet)},
		{http.MethodPost, pathPrices, u.form(u.pricesSet)},
		{http.MethodGet, pathSignin, u.signinPage},
		{http.MethodPost, pathSignin, u.signinPost},
		{http.MethodGet, pathSignout, u.signout},
		{http.MethodGet, pathStatic, serveStatic},
	}
	if u.cfg.Accounts != nil {
		table = append(table, route{http.MethodPost, pathSigninKey, u.keySigninPost})
	}
	if u.cfg.Passwords != nil {
		table = append(table,
			route{http.MethodGet, pathAccountPassword, u.accountPasswordPage},
			route{http.MethodPost, pathAccountPassword, u.accountForm(u.passwordChange)},
		)
	}
	if u.cfg.Keys != nil {
		table = append(table,
			route{http.MethodGet, pathAccount, u.page(u.accountPageGet)},
			route{http.MethodPost, pathAccountKeys, u.ownKeyForm(u.ownKeyCreate)},
			route{http.MethodPost, pathAccountKeyRevoke, u.ownKeyForm(u.ownKeyRevoke)},
		)
	}
	if u.cfg.Admin != nil {
		table = append(table,
			route{http.MethodGet, pathAdminUsers, u.adminPage(u.adminUsers)},
			route{http.MethodGet, pathAdminUserNew, u.adminPage(u.adminUserNewGet)},
			route{http.MethodGet, pathAdminUser, u.adminPage(u.adminUserGet)},
			route{http.MethodPost, pathAdminUsers, u.adminForm(u.adminUserCreate)},
			route{http.MethodPost, pathAdminUserRole, u.adminForm(u.adminUserRole)},
			route{http.MethodPost, pathAdminUserDisable, u.adminForm(u.adminUserDisable)},
			route{http.MethodPost, pathAdminUserEnable, u.adminForm(u.adminUserEnable)},
			route{http.MethodPost, pathAdminUserReset, u.adminForm(u.adminUserReset)},
			route{http.MethodGet, pathAdminKeys, u.adminPage(u.adminKeysGet)},
			route{http.MethodPost, pathAdminKeyRevoke, u.adminForm(u.adminKeyRevoke)},
			route{http.MethodPost, pathAdminKeyReassign, u.adminForm(u.adminKeyReassign)},
			route{http.MethodGet, pathAdminEvents, u.adminPage(u.adminEvents)},
			route{http.MethodGet, pathAdminRedact, u.adminPage(u.adminRedactGet)},
			route{http.MethodPost, pathAdminRedactFind, u.adminForm(u.adminRedactFind)},
			route{http.MethodPost, pathAdminRedactApply, u.adminForm(u.adminRedactApply)},
			route{http.MethodPost, pathAdminRedactCheckpoint, u.adminForm(u.adminRedactCheckpoint)},
			route{http.MethodGet, pathAdminProjects, u.adminPage(u.adminProjects)},
			route{http.MethodPost, pathAdminProjectArchive, u.adminForm(u.adminProjectArchive)},
			route{http.MethodPost, pathAdminProjectUnarchive, u.adminForm(u.adminProjectUnarchive)},
			route{http.MethodGet, pathAdminAddons, u.adminPage(u.adminAddons)},
			route{http.MethodPost, pathAdminAddonEnable, u.adminForm(u.adminAddonEnable)},
			route{http.MethodPost, pathAdminAddonDisable, u.adminForm(u.adminAddonDisable)},
			route{http.MethodPost, pathAdminAddonSettings, u.adminForm(u.adminAddonSettings)},
			route{http.MethodPost, pathAdminAddonKeySet, u.adminForm(u.adminAddonKeySet)},
			route{http.MethodPost, pathAdminAddonKeyClear, u.adminForm(u.adminAddonKeyClear)},
			route{http.MethodPost, pathAdminAddonResume, u.adminForm(u.adminAddonResume)},
			route{http.MethodGet, pathAdminReviewRuns, u.adminPage(u.adminReviewRuns)},
			route{http.MethodPost, pathAdminAddonTest, u.adminForm(u.adminAddonTest)},
		)
		// The System page needs the server's readiness checks, so it is routed with them. It is written
		// out here, like the other admin routes, so the route walks of the tests (item 81) reach it.
		if u.cfg.Health != nil {
			table = append(table,
				route{http.MethodGet, pathAdminSystem, u.adminPage(u.adminSystem)},
			)
		}
	}
	return table
}

// handler builds the mux from the route table, wrapped in the security headers.
func (u *ui) handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range u.routes() {
		mux.HandleFunc(r.method+" "+r.pattern, r.handler)
	}
	return secureHeaders(u.cfg.HSTS, mux)
}

// redirectToRoot sends /ui to the dashboard, with its trailing slash. It is a permanent
// redirect, as the mux gives for a path that needs cleaning.
func redirectToRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, pathRoot, http.StatusMovedPermanently)
}

// internal answers a failure whose cause the browser must not see. The page says
// "internal error", and the cause goes to the log, redacted.
func (u *ui) internal(w http.ResponseWriter, r *http.Request, err error) {
	u.log.Error("internal failure", "method", r.Method, "path", LogValue(r.URL.Path), "cause", u.redacted(err))
	u.fail(w, http.StatusInternalServerError, "internal error")
}

// redacted returns the text of err as it may be logged: with any key removed, when the
// config gives a Redact function (Config.Redact).
func (u *ui) redacted(err error) string {
	cause := err.Error()
	if u.cfg.Redact != nil {
		cause = u.cfg.Redact(cause)
	}
	return cause
}

// fail answers status with the error page, showing msg as text. msg is always one of the
// fixed messages of DESIGN §5.5, never a stored value.
func (u *ui) fail(w http.ResponseWriter, status int, msg string) {
	u.render(w, status, "error", view{Title: http.StatusText(status), Message: msg})
}

// render writes the named page with status. The page is built in a buffer first, so a
// template that fails is seen before any byte of it is sent, and the answer is a bare 500.
func (u *ui) render(w http.ResponseWriter, status int, name string, v view) {
	t, ok := pages[name]
	v.Section = sections[name]
	v.Gate = name == "signin"
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", v); err != nil {
		u.log.Error("render failed", "page", name, "cause", u.redacted(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// view is the data every page is rendered with. Nav is the header of a signed-in page, and
// nil on the sign-in page, where no session exists. Page is the page's own data. Every
// stored value in it is text to the template.
type view struct {
	Title   string
	Message string
	// Notice is the message of a form that failed, shown above the page it re-rendered.
	Notice string
	Nav    *navView
	// Section is the nav item the page belongs to, set by render from the page's name. The
	// layout marks that item aria-current="page", which draws the blaze.
	Section string
	// Gate is true on the sign-in page, which has no header: the haze picture and the
	// form share the screen.
	Gate bool
	// Refresh is the auto-refresh interval in seconds, "15", "30" or "60", drawn as the body's
	// data-refresh attribute (#324). It is set only by the dashboard, the tasks list and the task
	// page, and only when the browser's cookie asks for it; "" draws no attribute.
	Refresh string
	// Archived marks a page of one archived project (its tasks, learnings and settings): the layout
	// shows a note under the header, since the project is left out of the project lists and the menu.
	Archived bool
	Page     any
}

// sections maps each page to the nav item it sits under. A page not listed marks none.
var sections = map[string]string{
	"dashboard":  "dashboard",
	"tasks":      "tasks",
	"task":       "tasks",
	"learnings":  "learnings",
	"learning":   "learnings",
	"directives": "directives",
	"directive":  "directives",
	"ratify":     "directives",
	"projects":   "projects",
	"project":    "projects",
	"search":     "search",
	"settings":   "settings",
	"prices":     "prices",
	// The account page and the password change page both sit under the Account item.
	"account":          "account",
	"account_password": "account",
	// The admin pages all sit under the Admin item.
	"admin_users":       "admin",
	"admin_user_new":    "admin",
	"admin_user":        "admin",
	"admin_keys":        "admin",
	"admin_events":      "admin",
	"admin_redact":      "admin",
	"admin_projects":    "admin",
	"admin_addons":      "admin",
	"admin_system":      "admin",
	"admin_review_runs": "admin",
}

// pages holds one parsed template set per page. Each set is the layout and one page, so
// the "title" and "body" blocks of one page cannot clash with another's.
var pages = map[string]*template.Template{
	"signin":            parsePage("signin"),
	"dashboard":         parsePage("dashboard"),
	"tasks":             parsePage("tasks"),
	"task":              parsePage("task"),
	"learnings":         parsePage("learnings"),
	"learning":          parsePage("learning"),
	"directives":        parsePage("directives"),
	"directive":         parsePage("directive"),
	"ratify":            parsePage("ratify"),
	"projects":          parsePage("projects"),
	"project":           parsePage("project"),
	"search":            parsePage("search"),
	"settings":          parsePage("settings"),
	"prices":            parsePage("prices"),
	"error":             parsePage("error"),
	"account_password":  parsePage("account_password"),
	"account":           parsePage("account"),
	"admin_users":       parsePage("admin_users"),
	"admin_user_new":    parsePage("admin_user_new"),
	"admin_user":        parsePage("admin_user"),
	"admin_keys":        parsePage("admin_keys"),
	"admin_events":      parsePage("admin_events"),
	"admin_redact":      parsePage("admin_redact"),
	"admin_projects":    parsePage("admin_projects"),
	"admin_addons":      parsePage("admin_addons"),
	"admin_system":      parsePage("admin_system"),
	"admin_review_runs": parsePage("admin_review_runs"),
}

// parsePage parses the layout and the named page. A template that does not parse is a
// build fault, so it stops the program at start rather than at the first request.
func parsePage(name string) *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/layout.html", "templates/"+name+".html"))
}

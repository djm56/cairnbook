package ui

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// secretOTP is the one-time password the fake core hands back. Only the answer to the POST that made
// it may hold it, and the log never may.
const secretOTP = "ABCDE-FGHJK-MNPQR-STUVW"

// fakeAdmin is the admin calls the UI is given in these tests. It records each request with the
// caller, and answers with the lists, the results and the errors a test sets.
type fakeAdmin struct {
	users     []core.UserSummary
	usersErr  error
	keys      []core.KeyInfo
	keysErr   error
	events    *core.AccountEventPage
	eventsErr error
	created   *core.UserCreated
	reset     *core.PasswordResetResult

	// err is the error every action call answers with, set by a test for one case.
	err error

	creates   []core.UserCreateRequest
	roles     []core.UserRoleSetRequest
	disables  []core.UserDisableRequest
	enables   []core.UserEnableRequest
	resets    []core.UserPasswordResetRequest
	revokes   []core.KeyRevokeAnyRequest
	reassigns []core.KeyReassignRequest
	eventReqs []core.AccountEventListRequest
	reads     int
	callers   []core.Caller

	// The redact and project calls: what each answers, and what it was asked.
	found       *core.RedactFindResult
	findErr     error
	applied     *core.RedactApplyResult
	applyErr    error
	checkpoint  string
	projects    []core.AdminProject
	finds       []core.RedactFindRequest
	applies     []core.RedactApplyRequest
	checkpoints int
	archives    []core.ProjectArchiveRequest
	unarchives  []core.ProjectArchiveRequest

	// The add-on calls: what the list answers, and what each change was asked.
	addonList    *core.AddonListResult
	addonSets    []core.AddonSetRequest
	addonSetting []core.AddonSettingsRequest
	addonKeys    []core.AddonKeySetRequest
	addonClears  []core.AddonKeyClearRequest
	// The paused-job calls: what the list answers (and its error), and each resume asked.
	pausedJobs  []core.PausedJob
	pausedErr   error
	pausedReads int
	jobResumes  []core.AddonJobResumeRequest

	// The AI review's run history: what the call answers (an empty first page when none is set), its error, and
	// each page asked for.
	reviewRuns    *core.ReviewRunPage
	reviewRunsErr error
	reviewRunReqs []core.ReviewRunListRequest
}

// calls is how many calls of any kind reached the fake.
func (f *fakeAdmin) calls() int {
	return f.reads + len(f.creates) + len(f.roles) + len(f.disables) + len(f.enables) + len(f.resets) +
		len(f.revokes) + len(f.reassigns) + len(f.eventReqs) + len(f.finds) + len(f.applies) + f.checkpoints +
		len(f.archives) + len(f.unarchives) + len(f.addonSets) + len(f.addonSetting) + len(f.addonKeys) + len(f.addonClears) +
		f.pausedReads + len(f.jobResumes) + len(f.reviewRunReqs)
}

// writes is how many calls that change something reached the fake.
func (f *fakeAdmin) writes() int {
	return len(f.creates) + len(f.roles) + len(f.disables) + len(f.enables) + len(f.resets) + len(f.revokes) + len(f.reassigns) +
		len(f.applies) + len(f.archives) + len(f.unarchives) + len(f.addonSets) + len(f.addonSetting) + len(f.addonKeys) +
		len(f.addonClears) + len(f.jobResumes)
}

// AddonKeySet records req and answers as set. It answers no key information: the real core's answer has
// only a state and the last four characters, and the UI reads neither.
func (f *fakeAdmin) AddonKeySet(ctx context.Context, req core.AddonKeySetRequest) (core.AddonKeyInfo, error) {
	f.addonKeys = append(f.addonKeys, req)
	f.note(ctx)
	return core.AddonKeyInfo{}, f.err
}

// AddonKeyClear records req and answers as set.
func (f *fakeAdmin) AddonKeyClear(ctx context.Context, req core.AddonKeyClearRequest) error {
	f.addonClears = append(f.addonClears, req)
	f.note(ctx)
	return f.err
}

// AddonJobsPaused answers as set: no paused job when none is set.
func (f *fakeAdmin) AddonJobsPaused(ctx context.Context) ([]core.PausedJob, error) {
	f.pausedReads++
	f.note(ctx)
	return f.pausedJobs, f.pausedErr
}

// AddonJobResume records req and answers as set.
func (f *fakeAdmin) AddonJobResume(ctx context.Context, req core.AddonJobResumeRequest) error {
	f.jobResumes = append(f.jobResumes, req)
	f.note(ctx)
	return f.err
}

// ReviewRunList records req and answers as set: an empty first page when none is set.
func (f *fakeAdmin) ReviewRunList(ctx context.Context, req core.ReviewRunListRequest) (*core.ReviewRunPage, error) {
	f.reviewRunReqs = append(f.reviewRunReqs, req)
	f.note(ctx)
	if f.reviewRuns == nil && f.reviewRunsErr == nil {
		return &core.ReviewRunPage{Page: max(req.Page, 1), PerPage: core.ReviewRunsPerPage}, nil
	}
	return f.reviewRuns, f.reviewRunsErr
}

// AddonList answers as set: an empty list when none is set, which is a build with no add-on.
func (f *fakeAdmin) AddonList(ctx context.Context) (*core.AddonListResult, error) {
	f.reads++
	f.note(ctx)
	if f.addonList == nil {
		return &core.AddonListResult{}, nil
	}
	return f.addonList, nil
}

// AddonSet records req and answers as set.
func (f *fakeAdmin) AddonSet(ctx context.Context, req core.AddonSetRequest) error {
	f.addonSets = append(f.addonSets, req)
	f.note(ctx)
	return f.err
}

// AddonSettingsSet records req and answers as set.
func (f *fakeAdmin) AddonSettingsSet(ctx context.Context, req core.AddonSettingsRequest) error {
	f.addonSetting = append(f.addonSetting, req)
	f.note(ctx)
	return f.err
}

// RedactFind records req and answers as set.
func (f *fakeAdmin) RedactFind(ctx context.Context, req core.RedactFindRequest) (*core.RedactFindResult, error) {
	f.finds = append(f.finds, req)
	f.note(ctx)
	if f.found == nil && f.findErr == nil {
		return &core.RedactFindResult{}, nil
	}
	return f.found, f.findErr
}

// RedactApply records req and answers as set.
func (f *fakeAdmin) RedactApply(ctx context.Context, req core.RedactApplyRequest) (*core.RedactApplyResult, error) {
	f.applies = append(f.applies, req)
	f.note(ctx)
	if f.applied == nil && f.applyErr == nil {
		return &core.RedactApplyResult{Changed: len(req.Targets), Checkpoint: core.CheckpointComplete}, nil
	}
	return f.applied, f.applyErr
}

// RedactCheckpoint answers as set.
func (f *fakeAdmin) RedactCheckpoint(ctx context.Context) (string, error) {
	f.checkpoints++
	f.note(ctx)
	if f.checkpoint == "" {
		return core.CheckpointComplete, f.err
	}
	return f.checkpoint, f.err
}

// ProjectAdminList answers as set.
func (f *fakeAdmin) ProjectAdminList(ctx context.Context) ([]core.AdminProject, error) {
	f.reads++
	f.note(ctx)
	return f.projects, nil
}

// ProjectArchive records req and answers as set.
func (f *fakeAdmin) ProjectArchive(ctx context.Context, req core.ProjectArchiveRequest) error {
	f.archives = append(f.archives, req)
	f.note(ctx)
	return f.err
}

// ProjectUnarchive records req and answers as set.
func (f *fakeAdmin) ProjectUnarchive(ctx context.Context, req core.ProjectArchiveRequest) error {
	f.unarchives = append(f.unarchives, req)
	f.note(ctx)
	return f.err
}

// note records the caller in ctx.
func (f *fakeAdmin) note(ctx context.Context) {
	c, _ := core.CallerFrom(ctx)
	f.callers = append(f.callers, c)
}

// UserList answers as set.
func (f *fakeAdmin) UserList(ctx context.Context) ([]core.UserSummary, error) {
	f.reads++
	f.note(ctx)
	return f.users, f.usersErr
}

// UserCreate records req and answers as set.
func (f *fakeAdmin) UserCreate(ctx context.Context, req core.UserCreateRequest) (*core.UserCreated, error) {
	f.creates = append(f.creates, req)
	f.note(ctx)
	return f.created, f.err
}

// UserDisable records req and answers as set.
func (f *fakeAdmin) UserDisable(ctx context.Context, req core.UserDisableRequest) (*core.UserChanged, error) {
	f.disables = append(f.disables, req)
	f.note(ctx)
	return &core.UserChanged{}, f.err
}

// UserEnable records req and answers as set.
func (f *fakeAdmin) UserEnable(ctx context.Context, req core.UserEnableRequest) error {
	f.enables = append(f.enables, req)
	f.note(ctx)
	return f.err
}

// UserRoleSet records req and answers as set.
func (f *fakeAdmin) UserRoleSet(ctx context.Context, req core.UserRoleSetRequest) (*core.UserChanged, error) {
	f.roles = append(f.roles, req)
	f.note(ctx)
	return &core.UserChanged{}, f.err
}

// UserPasswordReset records req and answers as set.
func (f *fakeAdmin) UserPasswordReset(ctx context.Context, req core.UserPasswordResetRequest) (*core.PasswordResetResult, error) {
	f.resets = append(f.resets, req)
	f.note(ctx)
	return f.reset, f.err
}

// KeyListAll answers as set.
func (f *fakeAdmin) KeyListAll(ctx context.Context) ([]core.KeyInfo, error) {
	f.reads++
	f.note(ctx)
	return f.keys, f.keysErr
}

// KeyRevokeAny records req and answers as set.
func (f *fakeAdmin) KeyRevokeAny(ctx context.Context, req core.KeyRevokeAnyRequest) error {
	f.revokes = append(f.revokes, req)
	f.note(ctx)
	return f.err
}

// KeyReassign records req and answers as set.
func (f *fakeAdmin) KeyReassign(ctx context.Context, req core.KeyReassignRequest) error {
	f.reassigns = append(f.reassigns, req)
	f.note(ctx)
	return f.err
}

// AccountEventList records req and answers as set.
func (f *fakeAdmin) AccountEventList(ctx context.Context, req core.AccountEventListRequest) (*core.AccountEventPage, error) {
	f.eventReqs = append(f.eventReqs, req)
	f.note(ctx)
	return f.events, f.eventsErr
}

// adminHarness is the account harness with the admin calls over a fake. The fake holds three users
// (id 1 is the admin who signs in, the first user made by adminSession), two keys and a trail of
// one event.
func adminHarness(t *testing.T) (*harness, *fakeAdmin) {
	t.Helper()
	hr, _, _ := accountHarness(t)
	made := time.Date(2026, 10, 1, 8, 30, 0, 0, time.UTC)
	used := time.Date(2026, 10, 3, 10, 0, 0, 0, time.UTC)
	gone := time.Date(2026, 10, 4, 11, 0, 0, 0, time.UTC)
	locked := hr.clock.t.Add(time.Hour)
	fa := &fakeAdmin{
		users: []core.UserSummary{
			{ID: 1, Username: "boss", Role: "admin", CreatedAt: made},
			{ID: 2, Username: "ana", Role: "operator", CreatedAt: made, CreatedBy: 1, LockedUntil: &locked, Held: true, MustChange: true},
			{ID: 3, Username: "gone", Role: "viewer", CreatedAt: made, Disabled: true},
		},
		keys: []core.KeyInfo{
			{ID: 11, Name: "ana-laptop", Scope: "agent", OwnerID: 2, OwnerUsername: "ana", CreatedAt: made, LastUsedAt: &used},
			{ID: 12, Name: "ana-old", Scope: "viewer", OwnerID: 2, OwnerUsername: "ana", CreatedAt: made, RevokedAt: &gone},
			{ID: 13, Name: "legacy", Scope: "operator", CreatedAt: made},
			{ID: 14, Name: "gone-key", Scope: "viewer", OwnerID: 3, OwnerUsername: "gone", OwnerDisabled: true, CreatedAt: made},
		},
		events: &core.AccountEventPage{
			Page: 1, PerPage: core.AccountEventsPerPage, Total: 1,
			Events: []core.AccountEventInfo{{
				ID: 1, OccurredAt: made, ActorKind: "user", ActorUserID: 1, ActorUsername: "boss", Action: "user.create",
				TargetUserID: 2, TargetUsername: "ana", RemoteAddr: "192.0.2.7", Detail: `{"role":"operator"}`,
			}},
		},
		created: &core.UserCreated{ID: 4, Username: "newbie", Role: "viewer", OneTimePassword: secretOTP, OneTimeExpiresAt: hr.clock.t.Add(24 * time.Hour)},
		reset:   &core.PasswordResetResult{OneTimePassword: secretOTP, ExpiresAt: hr.clock.t.Add(24 * time.Hour), HoldLifted: true, SessionsEnded: 2},
	}
	hr.cfg.Admin = fa
	// A healthy readiness source, so the System route is in the table the route walks read.
	hr.cfg.Health = &fakeHealth{snap: allGood()}
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr, fa
}

// adminSession makes the admin's password session. It is the first user of the harness, so its id
// is the id 1 of the fake's list.
func adminSession(hr *harness) *http.Cookie {
	hr.t.Helper()
	cookie, id := hr.userSession("boss", "admin", false)
	if id != 1 {
		hr.t.Fatalf("the admin session is for user %d, want 1", id)
	}
	return cookie
}

// postAdmin posts form to path with cookie, the same-origin header and a connection address.
func postAdmin(hr *harness, path string, cookie *http.Cookie, form url.Values, hdr map[string]string) *recorder {
	hr.t.Helper()
	return postKeys(hr, path, cookie, form, hdr)
}

// csrfForm is a form with only the right csrf value for cookie, and the given extra fields.
func csrfForm(cookie *http.Cookie, kv ...string) url.Values {
	v := url.Values{"csrf": {csrfFor(cookie)}}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v
}

// adminRoutes returns every /ui/admin route of the real route table.
func adminRoutes(hr *harness) []route {
	var out []route
	for _, r := range hr.u.routes() {
		if strings.HasPrefix(r.pattern, "/ui/admin/") {
			out = append(out, r)
		}
	}
	return out
}

// TestEveryAdminRouteIsForAnAdminSessionOnly is the test DESIGN §5.6.8 and PLAN row D ask for: it
// reads every /ui/admin route from the real route table and checks each against no session, an
// Authorization header, a key session of each scope, an operator's and a viewer's password session,
// a forced-change session and an admin's. No session is the 303 to sign-in, and an Authorization
// header is no session. A key session is 403 session_required, and an operator or a viewer is 403
// admin_only, for a POST at the role step, so even a form with no csrf value gets that answer. Core
// is not called by any of them, and an admin's session is not refused.
func TestEveryAdminRouteIsForAnAdminSessionOnly(t *testing.T) {
	hr, fa := adminHarness(t)
	routes := adminRoutes(hr)
	// The three users pages, the make route, four actions, the keys page and two actions, the trail,
	// the redact page with its find, apply and checkpoint, the projects page with its two actions, the
	// Add-ons page with its on, off, settings, key, key-clear, resume-job and test forms, the System page and the
	// AI review's run history.
	if len(routes) != 29 {
		t.Fatalf("the route table has %d /ui/admin routes, want 29: %+v", len(routes), routes)
	}
	fill := strings.NewReplacer("{id}", "2", "{project}", "demo", "{key}", "demo-addon")
	do := func(r route, cookie *http.Cookie, form url.Values, hdr map[string]string) *recorder {
		path := fill.Replace(r.pattern)
		if r.method == http.MethodGet {
			return hr.do(http.MethodGet, path, "", cookie, hdr)
		}
		return postAdmin(hr, path, cookie, form, hdr)
	}

	// An agent key cannot sign in to the UI (the sign-in refuses it), so a key session is an
	// operator's or a viewer's. A session row that names an agent key anyway is no session at all,
	// which the last loop below checks: the 303, as for a browser with no cookie.
	keyCookies := map[string]*http.Cookie{"operator key": hr.keySession(hr.opID), "viewer key": hr.keySession(hr.viewID)}
	agent := hr.keySession(3)
	admin := adminSession(hr) // first, so that it is user 1
	op, _ := hr.userSession("ops-user", "operator", false)
	view, _ := hr.userSession("view-user", "viewer", false)
	forced, _ := hr.userSession("forced", "admin", true)

	for _, r := range routes {
		label := r.method + " " + r.pattern
		anon := url.Values{"csrf": {"x"}}
		if rec := do(r, nil, anon, nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
			t.Errorf("%s with no session: status %d, location %q; want 303 to sign-in", label, rec.status(), rec.Header().Get("Location"))
		}
		withKey := map[string]string{"Authorization": "Bearer " + hr.opKey}
		if rec := do(r, nil, anon, withKey); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
			t.Errorf("%s with an Authorization header: status %d, location %q; want 303 to sign-in (no session)", label, rec.status(), rec.Header().Get("Location"))
		}
		for name, c := range keyCookies {
			for form, v := range map[string]url.Values{"with csrf": csrfForm(c), "with none": {}} {
				if rec := do(r, c, v, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgSessionRequired) {
					t.Errorf("%s, %s, %s: status %d, want 403 session_required", label, name, form, rec.status())
				}
			}
		}
		for name, c := range map[string]*http.Cookie{"operator": op, "viewer": view} {
			for form, v := range map[string]url.Values{"with csrf": csrfForm(c), "with none": {}} {
				if rec := do(r, c, v, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgAdminOnly) {
					t.Errorf("%s, %s session, %s: status %d, want 403 admin_only", label, name, form, rec.status())
				}
			}
		}
		if rec := do(r, agent, csrfForm(agent), nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathSignin {
			t.Errorf("%s with an agent key's session row: status %d, location %q; want 303 to sign-in", label, rec.status(), rec.Header().Get("Location"))
		}
		if rec := do(r, forced, csrfForm(forced), nil); rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != pathAccountPassword {
			t.Errorf("%s with a forced-change session: status %d, location %q; want 303 to the password page", label, rec.status(), rec.Header().Get("Location"))
		}
	}
	if fa.calls() != 0 {
		t.Fatalf("a refused request reached the admin calls %d times", fa.calls())
	}

	for _, r := range routes {
		rec := do(r, admin, csrfForm(admin, "username", "newbie", "role", "viewer", "confirm", "yes", "owner", "3"), nil)
		if rec.status() == http.StatusForbidden || rec.status() == http.StatusNotFound || rec.status() >= http.StatusInternalServerError {
			t.Errorf("%s %s with an admin session: status %d", r.method, r.pattern, rec.status())
		}
	}
	if fa.calls() == 0 {
		t.Error("an admin's session never reached the admin calls")
	}
}

// TestEveryAdminPostChecksOriginAndCSRF: on every admin POST of the route table, a foreign origin, a
// missing csrf value, a wrong one and the value of another session are 403 with the form message, and
// core is never called. No session is the 303 to sign-in, as everywhere.
func TestEveryAdminPostChecksOriginAndCSRF(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	other, _ := hr.userSession("boss2", "admin", false)
	posts := 0
	for _, r := range adminRoutes(hr) {
		if r.method != http.MethodPost {
			continue
		}
		posts++
		path := strings.NewReplacer("{id}", "2", "{project}", "demo", "{key}", "demo-addon").Replace(r.pattern)
		form := func(c *http.Cookie) url.Values {
			return csrfForm(c, "username", "newbie", "role", "viewer", "confirm", "yes", "owner", "3")
		}
		noField := form(admin)
		noField.Del("csrf")
		wrong := form(admin)
		wrong.Set("csrf", csrfFor(admin)+"x")
		for name, tc := range map[string]struct {
			form url.Values
			hdr  map[string]string
		}{
			"a foreign origin":           {form(admin), map[string]string{"Origin": "http://evil.example"}},
			"an empty origin":            {form(admin), map[string]string{"Origin": ""}},
			"no csrf field":              {noField, nil},
			"a wrong value":              {wrong, nil},
			"the value of another token": {form(other), nil},
		} {
			rec := postAdmin(hr, path, admin, tc.form, tc.hdr)
			if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgFormRefused) {
				t.Errorf("POST %s, %s: status %d, want 403", r.pattern, name, rec.status())
			}
		}
	}
	if posts != 19 {
		t.Fatalf("the route table has %d admin POST routes, want 19", posts)
	}
	if fa.calls() != 0 {
		t.Errorf("a refused form reached the admin calls %d times", fa.calls())
	}
}

// TestAdminItemInTheHeader: the Admin item is in the header of an admin's password session, marked
// current on an admin page, and absent for an operator, a viewer and a key session, and on a UI with no
// admin calls.
func TestAdminItemInTheHeader(t *testing.T) {
	hr, _ := adminHarness(t)
	const item = `<a href="/ui/admin/users">Admin</a>`
	admin := adminSession(hr)
	if body := hr.do(http.MethodGet, pathRoot, "", admin, nil).body.String(); !strings.Contains(body, item) {
		t.Error("an admin's header has no Admin item")
	}
	if body := hr.do(http.MethodGet, pathAdminKeys, "", admin, nil).body.String(); !strings.Contains(body, `<a href="/ui/admin/users" aria-current="page">Admin</a>`) {
		t.Error("the Admin item is not marked current on an admin page")
	}
	op, _ := hr.userSession("o", "operator", false)
	view, _ := hr.userSession("v", "viewer", false)
	for name, c := range map[string]*http.Cookie{"operator": op, "viewer": view, "key session": hr.keySession(hr.opID)} {
		if body := hr.do(http.MethodGet, pathRoot, "", c, nil).body.String(); strings.Contains(body, "/ui/admin/") {
			t.Errorf("the header of a %s shows the Admin item", name)
		}
	}
	bare, _, _ := accountHarness(t)
	c, _ := bare.userSession("boss", "admin", false)
	if body := bare.do(http.MethodGet, pathRoot, "", c, nil).body.String(); strings.Contains(body, "/ui/admin/") {
		t.Error("a UI with no admin calls shows the Admin item")
	}
	if rec := bare.do(http.MethodGet, pathAdminUsers, "", c, nil); rec.status() != http.StatusNotFound {
		t.Errorf("a UI with no admin calls answers /ui/admin/users with %d, want 404", rec.status())
	}
}

// TestAdminPagesShowWhatCoreGives: the users list names every user with its state; a user page has
// the role, disable and reset forms (and the enable form for a disabled user instead of disable); the
// admin's own page has no reset form and says why; the keys page lists every key with its owner and
// states, with revoke and move forms for live keys only, and offers only enabled users as owners,
// never the key's own owner; the audit trail shows a row. Core gets the admin's caller.
func TestAdminPagesShowWhatCoreGives(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	get := func(path string) string {
		t.Helper()
		rec := hr.do(http.MethodGet, path, "", admin, nil)
		if rec.status() != http.StatusOK {
			t.Fatalf("GET %s: status %d: %s", path, rec.status(), rec.body.String())
		}
		return rec.body.String()
	}
	want := func(path, body string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(body, p) {
				t.Errorf("GET %s lacks %q", path, p)
			}
		}
	}
	reject := func(path, body string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if strings.Contains(body, p) {
				t.Errorf("GET %s holds %q", path, p)
			}
		}
	}

	list := get(pathAdminUsers)
	want(pathAdminUsers, list, `href="/ui/admin/users/1"`, `href="/ui/admin/users/2"`, `href="/ui/admin/users/new"`,
		"on hold", `locked until <span class="stamp"><span class="date">2026-11-03</span> 10:00 UTC</span>`, "must set a new password", "disabled", `pill-on">enabled`)

	anaPage := get("/ui/admin/users/2")
	want("user 2", anaPage, `<span class="id">ana</span>`, `action="/ui/admin/users/2/role"`, `action="/ui/admin/users/2/disable"`,
		`action="/ui/admin/users/2/reset"`, `name="confirm" value="yes"`, "by boss",
		`<option value="operator" selected>`)
	reject("user 2", anaPage, "/ui/admin/users/2/enable", "cannot make a one-time password for yourself")

	gonePage := get("/ui/admin/users/3")
	want("user 3", gonePage, `action="/ui/admin/users/3/enable"`, "restores no key")
	reject("user 3", gonePage, "/ui/admin/users/3/disable")

	self := get("/ui/admin/users/1")
	want("user 1", self, "cannot make a one-time password for yourself", `href="/ui/account/password"`, "by the server")
	reject("user 1", self, "/ui/admin/users/1/reset")

	newForm := get(pathAdminUserNew)
	want("new", newForm, `action="/ui/admin/users"`, `name="username"`, `<option value="viewer" selected>`)
	if got := strings.Count(newForm, `<option value=`); got != 3 {
		t.Errorf("the make-a-user form offers %d roles, want 3", got)
	}

	keys := get(pathAdminKeys)
	want("keys", keys, "ana-laptop", "legacy", "no owner", "gone (disabled)", `<span class="date">2026-10-03</span> 10:00 UTC`, "never",
		`revoked <span class="stamp"><span class="date">2026-10-04</span> 11:00 UTC</span>`,
		`action="/ui/admin/keys/11/revoke"`, `action="/ui/admin/keys/11/reassign"`, "does not change its value", "make a new one")
	reject("keys", keys, "/ui/admin/keys/12/revoke", "/ui/admin/keys/12/reassign")
	// Key 11 is ana's (user 2): its select offers boss (1) but not ana (2) and not the disabled user (3).
	sel := regexp.MustCompile(`(?s)<select id="owner-11".*?</select>`).FindString(keys)
	if !strings.Contains(sel, `<option value="1">boss (admin)</option>`) || strings.Contains(sel, `value="2"`) || strings.Contains(sel, `value="3"`) {
		t.Errorf("the owner choices of key 11 are wrong: %s", sel)
	}

	events := get(pathAdminEvents)
	want("events", events, `<td class="id lead when"><span class="stamp"><span class="date">2026-10-01</span> 08:30:00 UTC</span></td>`, "user.create", "boss", "ana", "192.0.2.7", "role: operator", "Page 1 of 1")
	if strings.Contains(events, "&#34;role&#34;") {
		t.Error("the audit trail shows the stored JSON of a detail, not name: value pairs")
	}

	for i, c := range fa.callers {
		if want := (core.Caller{Agent: "boss", Role: core.RoleAdmin, Auth: core.AuthPasswordSession, UserID: 1}); c != want {
			t.Fatalf("call %d: caller = %+v, want %+v", i, c, want)
		}
	}
}

// TestNoAdminPageNeedsScript: every admin page works with JavaScript off (DESIGN §5.6.12). Each form
// is a plain post form with an action and a submit button, no handler attribute is set in any page, and
// the only script a page names is the shared app.js, which every signed-in page loads and none needs.
func TestNoAdminPageNeedsScript(t *testing.T) {
	hr, _ := adminHarness(t)
	admin := adminSession(hr)
	handlers := regexp.MustCompile(`(?i)\son[a-z]+=`)
	forms := regexp.MustCompile(`<form[^>]*>`)
	posted := 0
	for _, path := range []string{pathAdminUsers, pathAdminUserNew, "/ui/admin/users/2", "/ui/admin/users/3", pathAdminKeys, pathAdminEvents} {
		body := hr.do(http.MethodGet, path, "", admin, nil).body.String()
		if n := strings.Count(body, "<script"); n != 1 || !strings.Contains(body, `<script src="/ui/static/app.js" defer></script>`) {
			t.Errorf("%s names %d scripts, want only app.js", path, n)
		}
		if handlers.MatchString(body) || strings.Contains(body, "javascript:") {
			t.Errorf("%s has an event handler or a javascript: address", path)
		}
		for _, f := range forms.FindAllString(body, -1) {
			posted++
			if !strings.Contains(f, `method="post"`) || !strings.Contains(f, `action="/ui/admin/`) {
				t.Errorf("%s: form %s is not a plain post form to an admin route", path, f)
			}
		}
		if strings.Count(body, "<form") != strings.Count(body, `type="submit"`) {
			t.Errorf("%s: a form has no submit button", path)
		}
		if !strings.Contains(body, `<meta name="viewport" content="width=device-width, initial-scale=1">`) {
			t.Errorf("%s has no viewport tag, which the 320 px layout needs", path)
		}
	}
	if posted == 0 {
		t.Error("no admin page held a form")
	}
}

// TestAUserIsMadeAndItsPasswordShownOnce: the POST answers 200 with the one-time password on the page,
// Cache-Control no-store, no redirect and no cookie, and the page says it is shown once and not to reload.
// Core gets the typed name and role and the address, from the admin's caller. A GET of the form, of
// the users and of the new user's page shows no password, and the log never holds it. The form is not
// shown again on the answer, so the one way on is a fresh GET.
func TestAUserIsMadeAndItsPasswordShownOnce(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	rec := postAdmin(hr, pathAdminUsers, admin, csrfForm(admin, "username", "newbie", "role", "viewer"), nil)
	body := rec.body.String()
	if rec.status() != http.StatusOK || rec.Header().Get("Location") != "" || len(rec.cookies()) != 0 {
		t.Fatalf("status %d, location %q, cookies %v; want 200, no redirect, no cookie", rec.status(), rec.Header().Get("Location"), rec.cookies())
	}
	if !strings.Contains(body, secretOTP) || !strings.Contains(body, "shown this once") || !strings.Contains(body, "Do not reload") ||
		!strings.Contains(body, `href="/ui/admin/users/new"`) || strings.Contains(body, `name="username"`) {
		t.Error("the answer does not show the password once, say not to reload, link to a fresh form, and drop the form")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if len(fa.creates) != 1 || fa.creates[0].Username != "newbie" || fa.creates[0].Role != "viewer" || fa.creates[0].RemoteAddr != testAddr {
		t.Fatalf("request = %+v", fa.creates)
	}
	for _, path := range []string{pathAdminUserNew, pathAdminUsers, "/ui/admin/users/2", pathAdminEvents} {
		if got := hr.do(http.MethodGet, path, "", admin, nil); got.status() != http.StatusOK || strings.Contains(got.body.String(), secretOTP) {
			t.Errorf("GET %s: status %d, or it shows the password", path, got.status())
		}
	}
	if strings.Contains(hr.logs.String(), secretOTP) {
		t.Error("the log holds the one-time password")
	}
}

// TestAResetShowsItsPasswordOnceAndRefusesSelf: a reset answers 200 with the password, that it ends
// sessions, that a hold was lifted and that keys are kept; Cache-Control is no-store. A failed read of the
// users after the reset still shows the password, with a link to the list and the failure in the log. An
// admin's own id is 409 with a clear message and core is not called.
func TestAResetShowsItsPasswordOnceAndRefusesSelf(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	rec := postAdmin(hr, "/ui/admin/users/2/reset", admin, csrfForm(admin, "confirm", "yes"), nil)
	body := rec.body.String()
	if rec.status() != http.StatusOK || !strings.Contains(body, secretOTP) || !strings.Contains(body, "shown this once") ||
		!strings.Contains(body, "reset lifted the hold") || !strings.Contains(body, "2 of their sessions ended") || !strings.Contains(body, "keys were not revoked") ||
		!strings.Contains(body, `For <span class="id">ana</span>`) {
		t.Errorf("status %d, or the answer lacks the password, the once-only note or what the reset did", rec.status())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if len(fa.resets) != 1 || fa.resets[0].UserID != 2 || fa.resets[0].RemoteAddr != testAddr {
		t.Fatalf("request = %+v", fa.resets)
	}
	if again := hr.do(http.MethodGet, "/ui/admin/users/2", "", admin, nil); strings.Contains(again.body.String(), secretOTP) {
		t.Error("a second GET of the user's page shows the password")
	}

	fa.usersErr = errors.New("list is on fire")
	// The first read in the handler fails after the reset, so the page still carries the password.
	rec = postAdmin(hr, "/ui/admin/users/2/reset", admin, csrfForm(admin, "confirm", "yes"), nil)
	if rec.status() != http.StatusOK || !strings.Contains(rec.body.String(), secretOTP) || !strings.Contains(rec.body.String(), "could not be read") ||
		!strings.Contains(rec.body.String(), `href="/ui/admin/users/2"`) {
		t.Errorf("a failed list after the reset: status %d, or the page lost the password or the note", rec.status())
	}
	if !strings.Contains(hr.logs.String(), "on fire") || strings.Contains(hr.logs.String(), secretOTP) {
		t.Error("the list failure is not logged, or the log holds the password")
	}
	fa.usersErr = nil

	before := len(fa.resets)
	self := postAdmin(hr, "/ui/admin/users/1/reset", admin, csrfForm(admin), nil)
	if self.status() != http.StatusConflict || !strings.Contains(self.body.String(), "cannot make a one-time password for yourself") || strings.Contains(self.body.String(), secretOTP) {
		t.Errorf("a self reset: status %d, want 409 with the message", self.status())
	}
	if len(fa.resets) != before {
		t.Error("a self reset reached core")
	}
}

// TestAResetNeedsItsConfirmBox: a reset without confirm=yes (no field, or confirm=no) is 400 with the
// confirm message, shows no one-time password and does not reach core; the user's page offers the box.
func TestAResetNeedsItsConfirmBox(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	page := hr.do(http.MethodGet, "/ui/admin/users/2", "", admin, nil).body.String()
	if !strings.Contains(page, `action="/ui/admin/users/2/reset"`) || !strings.Contains(page, "you get a one-time password to pass on") {
		t.Error("the reset form does not carry its confirm label")
	}
	// The disable form on the same page also holds name="confirm" value="yes", so the box is looked for inside
	// the reset <form> alone: without its name or its value ("on") every real reset would be a 400.
	resetForm := regexp.MustCompile(`(?s)<form[^>]*action="/ui/admin/users/2/reset".*?</form>`).FindString(page)
	if !strings.Contains(resetForm, `<input type="checkbox" name="confirm" value="yes">`) {
		t.Errorf("the reset form has no confirm checkbox named confirm with value yes: %s", resetForm)
	}
	for _, form := range []url.Values{csrfForm(admin), csrfForm(admin, "confirm", "no")} {
		rec := postAdmin(hr, "/ui/admin/users/2/reset", admin, form, nil)
		if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgConfirm) || strings.Contains(rec.body.String(), secretOTP) {
			t.Errorf("a reset with %v: status %d, want 400 with the confirm message and no password", form, rec.status())
		}
	}
	if len(fa.resets) != 0 {
		t.Error("an unconfirmed reset reached core")
	}
}

// TestUserActionAnswers maps each answer of the user actions to the page. A good role change, disable and
// enable is a 303 to the user's page with a fixed query that the page reads back as a notice, and a
// reload does not repeat it. Disable and enable without confirm=yes are 400 and not sent to core.
// Invalid is 400 and refused is 409 with core's message, not_found is the 404, an ended session is 403
// session_required, a caller who is no longer an admin is 403 admin_only, and a failure is 500 with the
// cause in the log. A bad id is 404 and not sent to core.
func TestUserActionAnswers(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	actions := map[string]struct {
		path string
		form url.Values
		done string
		sent func() int
	}{
		"role":    {"/ui/admin/users/2/role", csrfForm(admin, "role", "viewer"), "role", func() int { return len(fa.roles) }},
		"disable": {"/ui/admin/users/2/disable", csrfForm(admin, "confirm", "yes"), "disable", func() int { return len(fa.disables) }},
		"enable":  {"/ui/admin/users/3/enable", csrfForm(admin, "confirm", "yes"), "enable", func() int { return len(fa.enables) }},
	}
	for name, a := range actions {
		rec := postAdmin(hr, a.path, admin, a.form, nil)
		wantLoc := strings.TrimSuffix(a.path, "/"+name) + "?done=" + a.done
		if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != wantLoc {
			t.Errorf("%s: status %d, location %q; want 303 to %s", name, rec.status(), rec.Header().Get("Location"), wantLoc)
		}
		page := hr.do(http.MethodGet, wantLoc, "", admin, nil).body.String()
		if !strings.Contains(page, `role="status"`) || !strings.Contains(page, html.EscapeString(userDone["done="+a.done])) {
			t.Errorf("%s: the page does not show its notice", name)
		}
		if a.sent() != 1 {
			t.Errorf("%s: core was called %d times, want 1", name, a.sent())
		}
	}
	if fa.roles[0].UserID != 2 || fa.roles[0].Role != "viewer" || fa.disables[0].UserID != 2 || fa.enables[0].UserID != 3 {
		t.Errorf("requests = %+v %+v %+v", fa.roles, fa.disables, fa.enables)
	}
	// Only the exact queries are read: another query shows no notice.
	if page := hr.do(http.MethodGet, "/ui/admin/users/2?done=role&x=%3Cb%3E", "", admin, nil).body.String(); strings.Contains(page, `role="status"`) {
		t.Error("an unknown query shows a notice")
	}

	// No confirm: 400 and core is not called.
	fa.disables, fa.enables = nil, nil
	for _, path := range []string{"/ui/admin/users/2/disable", "/ui/admin/users/3/enable"} {
		rec := postAdmin(hr, path, admin, csrfForm(admin), nil)
		if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgConfirm) {
			t.Errorf("%s with no confirm: status %d, want 400", path, rec.status())
		}
		rec = postAdmin(hr, path, admin, csrfForm(admin, "confirm", "no"), nil)
		if rec.status() != http.StatusBadRequest {
			t.Errorf("%s with confirm=no: status %d, want 400", path, rec.status())
		}
	}
	if len(fa.disables) != 0 || len(fa.enables) != 0 {
		t.Error("an unconfirmed form reached core")
	}

	// Each core answer, on the role route (the others share the mapping).
	role := func() *recorder {
		return postAdmin(hr, "/ui/admin/users/2/role", admin, csrfForm(admin, "role", "viewer"), nil)
	}
	for _, tc := range []struct {
		err    error
		status int
		text   string
	}{
		{core.Invalid("the role must be admin, operator or viewer"), http.StatusBadRequest, "the role must be admin"},
		{core.Refused("the last enabled admin cannot be disabled or demoted: make another admin first"), http.StatusConflict, "make another admin first"},
		{core.NotFound("there is no such user"), http.StatusNotFound, msgNotFound},
		{core.SessionRequired("the session has ended: sign in again"), http.StatusForbidden, msgSessionRequired},
		{core.AdminOnly("this action is for an admin"), http.StatusForbidden, msgAdminOnly},
		{errors.New("database is on fire"), http.StatusInternalServerError, "internal error"},
	} {
		fa.err = tc.err
		rec := role()
		if rec.status() != tc.status || !strings.Contains(rec.body.String(), tc.text) {
			t.Errorf("%v: status %d, want %d with %q", tc.err, rec.status(), tc.status, tc.text)
		}
		if tc.status == http.StatusInternalServerError && (strings.Contains(rec.body.String(), "on fire") || !strings.Contains(hr.logs.String(), "on fire")) {
			t.Error("the failure's cause is on the page or missing from the log")
		}
	}
	fa.err = nil

	fa.roles = nil
	for _, id := range []string{"abc", "0", "-3", "1.5", "99999999999999999999"} {
		for _, action := range []string{"role", "disable", "enable", "reset"} {
			rec := postAdmin(hr, "/ui/admin/users/"+id+"/"+action, admin, csrfForm(admin, "confirm", "yes", "role", "viewer"), nil)
			if rec.status() != http.StatusNotFound || !strings.Contains(rec.body.String(), msgNotFound) {
				t.Errorf("%s of id %q: status %d, want 404", action, id, rec.status())
			}
		}
		if rec := hr.do(http.MethodGet, "/ui/admin/users/"+id, "", admin, nil); rec.status() != http.StatusNotFound {
			t.Errorf("GET user %q: status %d, want 404", id, rec.status())
		}
	}
	if len(fa.roles) != 0 {
		t.Error("a bad id reached core")
	}
	// A user core does not list is the same 404 as a bad id.
	if rec := hr.do(http.MethodGet, "/ui/admin/users/99", "", admin, nil); rec.status() != http.StatusNotFound {
		t.Errorf("an unknown user: status %d, want 404", rec.status())
	}
}

// TestMakeUserAnswers: invalid is 400 and refused is 409, each with core's message and the typed name
// and role kept, and no password shown; an ended session is 403 session_required; a failure is 500 with the
// cause in the log and not on the page.
func TestMakeUserAnswers(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	post := func() *recorder {
		return postAdmin(hr, pathAdminUsers, admin, csrfForm(admin, "username", "my.user", "role", "operator"), nil)
	}
	fa.created = nil
	for _, tc := range []struct {
		err    error
		status int
		text   string
	}{
		{core.Invalid("the username must be 3 to 32 letters, digits, dots, hyphens or underscores, starting with a letter or digit"), http.StatusBadRequest, "3 to 32 letters"},
		{core.Refused("that name is already in use"), http.StatusConflict, "already in use"},
		{core.SessionRequired("the session has ended: sign in again"), http.StatusForbidden, msgSessionRequired},
		{errors.New("database is on fire"), http.StatusInternalServerError, "internal error"},
	} {
		fa.err = tc.err
		rec := post()
		body := rec.body.String()
		if rec.status() != tc.status || !strings.Contains(body, tc.text) || strings.Contains(body, secretOTP) {
			t.Errorf("%v: status %d, want %d with %q", tc.err, rec.status(), tc.status, tc.text)
		}
		if tc.status == http.StatusBadRequest || tc.status == http.StatusConflict {
			if !strings.Contains(body, `value="my.user"`) || !strings.Contains(body, `<option value="operator" selected>`) {
				t.Errorf("%v: the form did not keep the typed name and role", tc.err)
			}
		}
	}
	if !strings.Contains(hr.logs.String(), "on fire") {
		t.Error("the failure's cause is not in the log")
	}
}

// TestKeyActionAnswers: a good revoke and a good move are 303s to the keys page with a fixed query that
// the page reads back, the move's notice saying that the key's value did not change. A move with no owner,
// or an owner that is not a whole number above zero, is 400 and not sent to core; a refusal is 409 with
// core's message and the page kept; not_found is the 404 for the same page as a bad id; the other kinds are
// as for the users routes.
func TestKeyActionAnswers(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)

	rec := postAdmin(hr, "/ui/admin/keys/11/revoke", admin, csrfForm(admin), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/admin/keys?done=revoked" {
		t.Fatalf("revoke: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	if len(fa.revokes) != 1 || fa.revokes[0].KeyID != 11 || fa.revokes[0].RemoteAddr != testAddr {
		t.Fatalf("revoke request = %+v", fa.revokes)
	}
	rec = postAdmin(hr, "/ui/admin/keys/11/reassign", admin, csrfForm(admin, "owner", "1"), nil)
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/admin/keys?done=moved" {
		t.Fatalf("move: status %d, location %q", rec.status(), rec.Header().Get("Location"))
	}
	if len(fa.reassigns) != 1 || fa.reassigns[0].KeyID != 11 || fa.reassigns[0].NewOwnerID != 1 || fa.reassigns[0].RemoteAddr != testAddr {
		t.Fatalf("move request = %+v", fa.reassigns)
	}
	moved := hr.do(http.MethodGet, "/ui/admin/keys?done=moved", "", admin, nil).body.String()
	if !strings.Contains(moved, "Its value did not change") || !strings.Contains(moved, `role="status"`) {
		t.Error("the page after a move does not say that the key's value did not change")
	}

	fa.reassigns = nil
	for _, owner := range []string{"", "abc", "0", "-1", "2.5"} {
		rec := postAdmin(hr, "/ui/admin/keys/11/reassign", admin, csrfForm(admin, "owner", owner), nil)
		if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgChooseOwner) {
			t.Errorf("owner %q: status %d, want 400", owner, rec.status())
		}
	}
	if len(fa.reassigns) != 0 {
		t.Error("a bad owner reached core")
	}

	fa.err = core.Refused("the new owner's role may not have a key of that scope")
	if rec := postAdmin(hr, "/ui/admin/keys/13/reassign", admin, csrfForm(admin, "owner", "3"), nil); rec.status() != http.StatusConflict ||
		!strings.Contains(rec.body.String(), "may not have a key of that scope") || !strings.Contains(rec.body.String(), `action="/ui/admin/keys/11/revoke"`) {
		t.Errorf("a refused move: status %d, or the message or the page is missing", rec.status())
	}
	fa.err = core.NotFound("there is no active key with that id")
	unknown := postAdmin(hr, "/ui/admin/keys/9999/revoke", admin, csrfForm(admin), nil)
	bad := postAdmin(hr, "/ui/admin/keys/abc/revoke", admin, csrfForm(admin), nil)
	if unknown.status() != http.StatusNotFound || bad.status() != http.StatusNotFound || unknown.body.String() != bad.body.String() {
		t.Errorf("an unknown key: status %d; it must be the same 404 as a bad id", unknown.status())
	}
	fa.err = core.SessionRequired("the session has ended")
	if rec := postAdmin(hr, "/ui/admin/keys/11/revoke", admin, csrfForm(admin), nil); rec.status() != http.StatusForbidden {
		t.Errorf("session ended: status %d, want 403", rec.status())
	}
	fa.err = errors.New("database is on fire")
	if rec := postAdmin(hr, "/ui/admin/keys/11/revoke", admin, csrfForm(admin), nil); rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") {
		t.Errorf("failure: status %d", rec.status())
	}
	fa.err = nil
	fa.keysErr = errors.New("keys are on fire")
	if rec := hr.do(http.MethodGet, pathAdminKeys, "", admin, nil); rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "on fire") {
		t.Errorf("a failed key list: status %d", rec.status())
	}
}

// topLevelElements counts the elements that sit directly in markup: tags opened at depth 0. A void
// element (input, br, img, hr) opens nothing to close, so it counts as one element and leaves the depth
// alone. Text between elements is not counted.
func topLevelElements(markup string) int {
	void := map[string]bool{"input": true, "br": true, "img": true, "hr": true, "meta": true, "link": true}
	depth, n := 0, 0
	for _, m := range regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)[^>]*>`).FindAllStringSubmatch(markup, -1) {
		name := strings.ToLower(m[2])
		switch {
		case m[1] == "/":
			depth--
		case void[name]:
			if depth == 0 {
				n++
			}
		default:
			if depth == 0 {
				n++
			}
			depth++
		}
	}
	return n
}

// TestStackedCellsOfTheAdminPagesAreOneGridItem: below 640 px the CSS makes each .stack td a two-column
// grid (a label, then the content), so a cell holding several siblings (two forms, a row of pills) would
// put the second one in the label column (DESIGN §5.6.12, 320 px). Every td of every table on the admin
// pages has at most one element directly in it; the cells that hold several items wrap them in one
// .cell-items box. The stylesheet has a rule for that box and for the .admin-nav row. No browser was
// driven: this checks the structure the CSS relies on, not a render at 320 px.
func TestStackedCellsOfTheAdminPagesAreOneGridItem(t *testing.T) {
	hr, _ := adminHarness(t)
	admin := adminSession(hr)
	cell := regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	cells, wrapped := 0, 0
	for _, path := range []string{pathAdminUsers, pathAdminKeys, pathAdminEvents} {
		body := hr.do(http.MethodGet, path, "", admin, nil).body.String()
		if !strings.Contains(body, `<table class="stack">`) {
			t.Errorf("%s has no stacked table", path)
		}
		for _, m := range cell.FindAllStringSubmatch(body, -1) {
			cells++
			if n := topLevelElements(m[1]); n > 1 {
				t.Errorf("%s: a stacked cell holds %d sibling elements, want at most 1: %s", path, n, m[1])
			}
			if strings.Contains(m[1], `class="cell-items`) { // also "cell-items forms"
				wrapped++
			}
		}
	}
	if cells == 0 || wrapped == 0 {
		t.Errorf("read %d cells, %d wrapped in .cell-items: the test is not looking at the State cells", cells, wrapped)
	}
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{".admin-nav {", ".cell-items {"} {
		if !strings.Contains(string(css), rule) {
			t.Errorf("app.css has no %q rule", rule)
		}
	}
}

// TestKeyButtonsNameTheirKey: the Revoke and Move buttons of each live key on the keys page carry the key's
// name in their accessible text (a visually hidden span), so a screen reader listing the buttons can tell
// which key each acts on; no button on the page is a bare "Revoke" or "Move".
func TestKeyButtonsNameTheirKey(t *testing.T) {
	hr, _ := adminHarness(t)
	admin := adminSession(hr)
	body := hr.do(http.MethodGet, pathAdminKeys, "", admin, nil).body.String()
	tags := regexp.MustCompile(`<[^>]*>`)
	var names []string
	for _, m := range regexp.MustCompile(`(?s)<button[^>]*>(.*?)</button>`).FindAllStringSubmatch(body, -1) {
		names = append(names, strings.TrimSpace(tags.ReplaceAllString(m[1], "")))
	}
	for _, key := range []string{"ana-laptop", "gone-key"} { // the live keys of the fake
		for _, verb := range []string{"Revoke", "Move"} {
			want := verb + " key " + key
			if !slices.Contains(names, want) {
				t.Errorf("no button named %q among %q", want, names)
			}
		}
	}
	for _, n := range names {
		if n == "Revoke" || n == "Move" {
			t.Errorf("a button is named just %q", n)
		}
	}
}

// TestAuditTrailIsPagedAndEscaped: the trail is read by page number, 20 to a page as core reports, with
// the pager and its links; a page parameter that is not a whole number from 1 up is 400 and not sent to core;
// a page past the end says so and links to page 1; an empty trail says so. The detail of a row is stored
// text and is shown escaped: a script tag in it is text, never markup. The page has no raw detail outside
// the escaped form.
func TestAuditTrailIsPagedAndEscaped(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	evil := `{"x":"<script>alert(1)</script>","y":"\u003cb\u003e"}`
	fa.events = &core.AccountEventPage{
		Page: 2, PerPage: 20, Total: 45,
		Events: []core.AccountEventInfo{{
			ID: 7, OccurredAt: time.Date(2026, 10, 1, 8, 30, 5, 0, time.UTC), ActorKind: "user", ActorUserID: 9, ViaKeyID: 5,
			Action: "key.reassign", TargetUserID: 8, TargetKeyID: 3, Detail: evil,
		}, {
			ID: 6, OccurredAt: time.Date(2026, 10, 1, 8, 29, 0, 0, time.UTC), ActorKind: "server", Action: "keys.claim",
		}, {
			ID: 5, OccurredAt: time.Date(2026, 10, 1, 8, 28, 0, 0, time.UTC), ActorKind: "anonymous", Action: "signin.failure",
		}},
	}
	rec := hr.do(http.MethodGet, pathAdminEvents+"?page=2", "", admin, nil)
	body := rec.body.String()
	if rec.status() != http.StatusOK || len(fa.eventReqs) != 1 || fa.eventReqs[0].Page != 2 {
		t.Fatalf("status %d, requests %+v", rec.status(), fa.eventReqs)
	}
	for _, want := range []string{
		"Page 2 of 3", "45 events", `href="/ui/admin/events"`, `href="/ui/admin/events?page=3"`, "user #9 via key #5", "user #8, key #3",
		`<span class="date">2026-10-01</span> 08:30:05 UTC`, "server", "anonymous", "keys.claim",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<b>") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the stored detail is not shown escaped")
	}
	if strings.Count(body, "<script") != 1 {
		t.Error("the page holds a script other than app.js")
	}

	fa.eventReqs = nil
	for _, p := range []string{"0", "-1", "abc", "1.5", "100001", "99999999999999999999"} {
		if rec := hr.do(http.MethodGet, pathAdminEvents+"?page="+p, "", admin, nil); rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgBadPage) {
			t.Errorf("page %q: status %d, want 400", p, rec.status())
		}
	}
	if len(fa.eventReqs) != 0 {
		t.Error("a bad page number reached core")
	}

	fa.events = &core.AccountEventPage{Page: 9, PerPage: 20, Total: 45, Events: []core.AccountEventInfo{}}
	past := hr.do(http.MethodGet, pathAdminEvents+"?page=9", "", admin, nil).body.String()
	if !strings.Contains(past, "There is no page 9") || !strings.Contains(past, `href="/ui/admin/events"`) {
		t.Error("a page past the end does not say so or link back")
	}
	fa.events = &core.AccountEventPage{Page: 1, PerPage: 20, Total: 0, Events: []core.AccountEventInfo{}}
	if empty := hr.do(http.MethodGet, pathAdminEvents, "", admin, nil).body.String(); !strings.Contains(empty, "No event is recorded yet") {
		t.Error("an empty trail does not say so")
	}
}

// Compile-time check that the fake meets the interface the UI is built over.
var _ core.AdminAccounts = (*fakeAdmin)(nil)

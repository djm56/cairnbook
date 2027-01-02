package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The pages of DESIGN §5.5: the reads of the web UI, each called in process through
// core.Service. A page checks its path parts first, and a project page checks its project
// before any other read (DESIGN §5.5, Choosing a project). No page here writes, and no
// page renders an action form: the forms arrive with the actions.

// msgNotFound is the fixed message of a page's 404. It carries no stored value or core's internal
// text.
const msgNotFound = "Nothing is recorded at this address."

// pageSize is how many rows a list page asks core for: its default, so the page and the
// call agree on the size of a page (CONTRACT §1.3).
const pageSize = 20

// switcherSize is how many project names the header's switcher lists. The switcher is read on
// every signed-in page, so its read is bounded to this many; the full list is the projects page,
// which the switcher links to (#156).
const switcherSize = 10

// taskIDPattern is the form of a task id, task-YYYYMMDD-NN (CONTRACT §1.3). A path part
// that does not match is a missing task, and is not sent to core.
var taskIDPattern = regexp.MustCompile(`^task-[0-9]{8}-[0-9]{2,}$`)

// readerCtx returns the context of a read the signed-in session makes: the caller of callerFor
// (its name, how it signed in, its role), and the project when the read is of one project. The
// role is the one the session check read on this request. Core checks the role again on every
// read.
func readerCtx(r *http.Request, s signedIn, project string) context.Context {
	return core.WithCaller(r.Context(), callerFor(s, project))
}

// navView is the header of a signed-in page: the name and role of the session, and the project
// switcher, which lists the first switcherSize project names from project_list (CONTRACT §8.1).
type navView struct {
	// Name is the username of a password session and the key's name of a key session. Role is the
	// user's role, or the key's scope for a key session (roleLabel).
	Name, Role string
	Projects   []string
	// More is set when the switcher is short of the projects there are. The header then links to
	// the full projects page.
	More bool
	// Operator is set for an operator's key. Only then does a page render an action form.
	Operator bool
	// CSRF is the value each action form carries in its hidden csrf field (DESIGN §5.5).
	CSRF string
	// Admin is set for an admin's password session on a server that has the admin pages. Only then
	// does the header show the Admin item.
	Admin bool
	// Key is set for a key session (any session that is not a password session), so the foot of the
	// nav reads "Key: <name> (<scope> scope)" and not "<name> (<role>)": a key's name alone looks like
	// a person's, and a key session is not an account.
	Key bool
}

// navFor returns the header of a signed-in page. The switcher is read best effort: a failed
// read leaves the list empty and is logged, so the page itself still answers.
func (u *ui) navFor(ctx context.Context, s signedIn) *navView {
	nav := &navView{
		Name: s.Key.Name, Role: roleLabel(s),
		Operator: s.Key.Scope == auth.ScopeOperator, CSRF: csrfToken(s.token),
		Admin: u.cfg.Admin != nil && s.Kind == auth.SessionPassword && s.Role == roleAdmin,
		Key:   s.Kind != auth.SessionPassword,
	}
	names, more, err := u.switcher(ctx)
	if err != nil {
		u.log.Error("project switcher failed", "cause", u.redacted(err))
		return nav
	}
	nav.Projects, nav.More = names, more
	return nav
}

// switcher returns the names of the first switcherSize projects, in name order, and whether
// more projects follow. It is one bounded read, so a page costs the same however many projects
// there are. It creates no project row.
func (u *ui) switcher(ctx context.Context) ([]string, bool, error) {
	page, err := u.cfg.Service.ProjectList(ctx, core.ProjectListRequest{Limit: switcherSize})
	if err != nil {
		return nil, false, err
	}
	names := make([]string, 0, len(page.Projects))
	for _, p := range page.Projects {
		names = append(names, p.Name)
	}
	return names, page.Next != "", nil
}

// project returns the project named name, or core's not_found when it has no row. It is the
// check each project page makes first, and it creates no row (DESIGN §5.5, Choosing a project).
func (u *ui) project(ctx context.Context, name string) (core.Project, error) {
	list, err := u.cfg.Service.ProjectList(ctx, core.ProjectListRequest{Project: name})
	if err != nil {
		return core.Project{}, err
	}
	if len(list.Projects) != 1 {
		return core.Project{}, core.NotFound("project %s not found", name)
	}
	return list.Projects[0], nil
}

// coreError returns the core error that err wraps, or nil when it wraps none. Every answer of the
// UI that shows a core message reads it through here, so the unwrap is written once (#162).
func coreError(err error) *core.Error {
	var ce *core.Error
	if errors.As(err, &ce) {
		return ce
	}
	return nil
}

// pageFail answers a signed-in page with an error page, with the header. It is for the
// failures the page itself finds: a bad path part, a missing project or task.
func (u *ui) pageFail(ctx context.Context, w http.ResponseWriter, s signedIn, status int, msg string) {
	u.render(w, status, "error", view{Title: http.StatusText(status), Message: msg, Nav: u.navFor(ctx, s)})
}

// pageError answers a failed core read on a signed-in page, with the status DESIGN §5.5 gives
// the kind: 404 for not_found, and 400 for invalid, which shows core's own message, since core
// writes that for the caller. A refused kind is 409, with core's message too. Any other kind,
// operator_only included, is internal: the page says so, and the cause goes to the log, redacted.
// operator_only has no page of its own. Both the form and the operator page check the key's scope
// before core is called, and reads are not operator calls, so core never refuses a call of these
// pages for its role.
func (u *ui) pageError(ctx context.Context, w http.ResponseWriter, r *http.Request, s signedIn, err error) {
	ce := coreError(err)
	if ce == nil {
		u.internal(w, r, err)
		return
	}
	switch ce.Kind {
	case core.KindNotFound:
		u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
	case core.KindInvalid:
		u.pageFail(ctx, w, s, http.StatusBadRequest, ce.Message)
	case core.KindRefused:
		u.pageFail(ctx, w, s, http.StatusConflict, ce.Message)
	default:
		u.internal(w, r, err)
	}
}

// pageHref returns the link to the next page of the list at path: the same query, with the
// cursor set to next. It is "" when there is no next page.
func pageHref(r *http.Request, path, next string) string {
	if next == "" {
		return ""
	}
	q := r.URL.Query()
	q.Set("cursor", next)
	return path + "?" + q.Encode()
}

// option is one choice of a filter's select. Selected marks the one the page is showing.
type option struct {
	Value, Label string
	Selected     bool
}

// markArchived labels the option of the archived project current "(archived)", so a filter that shows
// a project the project lists leave out says why it is there. The value stays the plain name.
func markArchived(opts []option, current string, archived bool) []option {
	if !archived {
		return opts
	}
	for i := range opts {
		if opts[i].Value == current {
			opts[i].Label = current + " (archived)"
		}
	}
	return opts
}

// archivedProject reports whether the project named name exists and is archived. A failed read is
// false: the mark is a courtesy and the page does not depend on it.
func (u *ui) archivedProject(ctx context.Context, name string) bool {
	if name == "" {
		return false
	}
	p, err := u.project(ctx, name)
	return err == nil && p.Archived
}

// optionsOf returns one option per value, with current selected. The empty value's label is
// label, so a filter can say what "no filter" means.
func optionsOf(current, label string, values ...string) []option {
	out := make([]option, 0, len(values))
	for _, v := range values {
		l := v
		if v == "" {
			l = label
		}
		out = append(out, option{Value: v, Label: l, Selected: v == current})
	}
	return out
}

// stamp formats a time as the UI shows it: UTC, to the minute.
func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// stampPtr is stamp for an optional time, "" when there is none.
func stampPtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return stamp(*t)
}

// percent returns part as a percentage of whole, rounded to the nearest whole number. It is ""
// when whole is zero, so a page leaves the rate out (DESIGN §5.5, Pages).
func percent(part, whole int) string {
	if whole == 0 {
		return ""
	}
	return strconv.Itoa((part*100+whole/2)/whole) + "%"
}

// onOff is the word a switch shows.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// taskHref is the page of one task, or "" when its project or id is not a valid path part.
func taskHref(project, id string) string {
	if !core.ValidProjectName(project) || !taskIDPattern.MatchString(id) {
		return ""
	}
	return "/ui/p/" + project + "/tasks/" + id
}

// taskHrefAt is the page of one task at the element with id anchor, or "" when the task href is.
func taskHrefAt(project, id, anchor string) string {
	h := taskHref(project, id)
	if h == "" {
		return ""
	}
	return h + "#" + anchor
}

// projectTasksHref is the tasks list filtered to one project, or "" when the name is not valid.
func projectTasksHref(project string) string {
	if !core.ValidProjectName(project) {
		return ""
	}
	return pathTasks + "?project=" + url.QueryEscape(project)
}

// countLinks builds the count links of a task row. pairs are text, anchor pairs: a pair whose
// text is "" (a count of zero) is left out. With no base href (an invalid task path) no count
// links, and the result is empty, so the row shows none.
func countLinks(base string, pairs ...string) []countLink {
	if base == "" {
		return nil
	}
	var out []countLink
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] != "" {
			out = append(out, countLink{Text: pairs[i], Href: base + pairs[i+1]})
		}
	}
	return out
}

// projectLearningsHref is the learnings page of one project, or "" when the name is not valid.
func projectLearningsHref(project string) string {
	if !core.ValidProjectName(project) {
		return ""
	}
	return "/ui/p/" + project + "/learnings"
}

// projectSettingsHref is the settings page of one project, or "" when the name is not valid.
func projectSettingsHref(project string) string {
	if !core.ValidProjectName(project) {
		return ""
	}
	return "/ui/projects/" + project + "/settings"
}

// ---- the dashboard ----

// dashboardPage holds the figures of the dashboard. Each waiting figure carries the link to
// the list that holds its items (DESIGN §5.5, Pages).
type dashboardPage struct {
	RunningCount int
	Running      []taskRow
	RunningHref  string
	Proposed     int
	ProposedHref string
	// ProposedDirectives counts the directive proposals waiting (#306).
	ProposedDirectives     int
	ProposedDirectivesHref string
	Blocked                int
	BlockedHref            string
	Expired                int
	ExpiredHref            string
	Closed                 int
	Done                   int
	DonePct                string
	CriteriaMet            int
	CriteriaTotal          int
	CriteriaPct            string
	HighImpact             int
	Monthly                []monthRow
	// Profile is the six months' elevation chart: tasks closed as done, with a cairn on
	// each month a directive was ratified. Monthly states its figures as text.
	Profile        template.HTML
	AnyRatified    bool
	Active         int
	OldestReview   string
	OldestRatified string
	// Tokens is the card "Tokens, last 30 days". Nil draws no card.
	Tokens *tokensCard
	// Warnings holds one warning for each failed readiness check (health.go). It is empty when every
	// check passes or the server has no Health.
	Warnings []healthWarning
	// WarningsAdmin is set when the viewer is an admin, so the warnings carry their reasons and a link
	// to the System page.
	WarningsAdmin bool
	// PausedJobs is one notice for each paused add-on job (PLAN M6.8 item 2 cut c). It is set for an admin's
	// password session only, and is empty for everyone else and when no job is paused.
	PausedJobs []pausedJobRow
}

// pausedJobRow is one paused job as the dashboard notice shows it: the add-on, the job, when it paused
// and how many runs failed, the stored (redacted) last error, and the link to the add-on's card on the
// Add-ons page, where the job is resumed.
type pausedJobRow struct {
	Addon, Job, PausedAt, LastError, Href string
	Failures                              int
}

// monthRow is one UTC month of the dashboard's history.
type monthRow struct {
	Month      string
	Short      string
	Closed     int
	Done       int
	DonePct    string
	HighImpact int
	Ratified   int
}

// dashboard shows the figures of CONTRACT §8.1 from one snapshot.
func (u *ui) dashboard(w http.ResponseWriter, r *http.Request, s signedIn) {
	ctx := readerCtx(r, s, "")
	d, err := u.cfg.Service.Dashboard(ctx)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	page := dashboardOf(d)
	// The token card is its own read, not part of the dashboard's snapshot (DESIGN §5.5).
	page.Tokens = u.tokenCard(r, s)
	// The warnings come from the server's cached snapshot, so the dashboard costs no read of the disk
	// or the backup folder. Only an admin's password session sees a reason or the System link.
	if u.cfg.Health != nil {
		page.WarningsAdmin = u.cfg.Admin != nil && s.Kind == auth.SessionPassword && s.Role == roleAdmin
		page.Warnings = warningsFor(u.cfg.Health.Snapshot(ctx), page.WarningsAdmin)
	}
	page.PausedJobs = u.pausedJobRows(ctx, s)
	u.render(w, http.StatusOK, "dashboard", view{
		Title: "Dashboard", Nav: u.navFor(ctx, s), Refresh: refreshOf(r), Page: page,
	})
}

// pausedJobRows returns the notices of the paused add-on jobs for an admin's password session, and nil for
// anyone else, so the call to core is not even made for them. A failed read draws no notice: the
// dashboard is still useful without it, and the Add-ons page shows the same state and its own error.
func (u *ui) pausedJobRows(ctx context.Context, s signedIn) []pausedJobRow {
	if u.cfg.Admin == nil || s.Kind != auth.SessionPassword || s.Role != roleAdmin {
		return nil
	}
	paused, err := u.cfg.Admin.AddonJobsPaused(ctx)
	if err != nil {
		return nil
	}
	rows := make([]pausedJobRow, 0, len(paused))
	for _, p := range paused {
		rows = append(rows, pausedJobRow{
			Addon: p.AddonName, Job: p.Job, PausedAt: stamp(p.PausedAt), LastError: p.LastError, Failures: p.Failures,
			Href: pathAdminAddons + "#addon-" + p.AddonKey + "-title",
		})
	}
	return rows
}

// dashboardOf converts the dashboard figures to the page.
func dashboardOf(d *core.Dashboard) dashboardPage {
	p := dashboardPage{
		RunningCount: d.Running.Count, RunningHref: "/ui/tasks?status=active",
		Proposed: d.Waiting.ProposedLearnings, ProposedHref: "/ui/learnings",
		ProposedDirectives: d.Waiting.ProposedDirectives, ProposedDirectivesHref: "/ui/directives#proposed",
		Blocked: d.Waiting.BlockedTasks, BlockedHref: "/ui/tasks?status=blocked",
		Expired: d.Waiting.ExpiredDirectives, ExpiredHref: "/ui/directives",
		Closed: d.Quality.Closed, Done: d.Quality.Done, DonePct: percent(d.Quality.Done, d.Quality.Closed),
		CriteriaMet: d.Quality.CriteriaMet, CriteriaTotal: d.Quality.CriteriaTotal,
		CriteriaPct: percent(d.Quality.CriteriaMet, d.Quality.CriteriaTotal),
		HighImpact:  d.Quality.HighImpactMistakes,
		Active:      d.Directives.Active,
	}
	// The earliest review_by and the age of the directive ratified earliest are two
	// different directives, so each is shown with its own label (CONTRACT §8.1).
	p.OldestReview = d.Directives.OldestReviewBy
	if d.Directives.OldestAgeDays != nil {
		p.OldestRatified = fmt.Sprintf("%d days ago", *d.Directives.OldestAgeDays)
	}
	for _, t := range d.Running.Tasks {
		p.Running = append(p.Running, taskRowOf(t))
	}
	points := make([]chartPoint, 0, len(d.Monthly))
	for _, m := range d.Monthly {
		p.Monthly = append(p.Monthly, monthRow{
			Month: m.Month, Short: shortMonth(m.Month), Closed: m.Closed, Done: m.Done,
			DonePct: percent(m.Done, m.Closed), HighImpact: m.HighImpactMistakes, Ratified: m.DirectivesRatified,
		})
		points = append(points, chartPoint{Value: m.Done, Cairn: m.DirectivesRatified > 0})
		p.AnyRatified = p.AnyRatified || m.DirectivesRatified > 0
	}
	p.Profile = elevation(points)
	return p
}

// ---- the tasks list ----

// taskRow is one line of a task list.
type taskRow struct {
	ID, Project, Title, Status, Priority, UpdatedAt string
	Href                                            string
	// ProjectHref is the tasks list filtered to the row's project, "" when the name is not valid.
	ProjectHref string
	// Counts are the close record's lessons and mistakes for a closed task (#299) and the
	// learnings proposed with the task (#303), each a link into the task page (#318). A count
	// of zero is left out.
	Counts []countLink
}

// countLink is one count ("2 lessons") that links to its section of a page.
type countLink struct {
	Text, Href string
}

// taskRowOf converts a task summary to a row.
func taskRowOf(t core.TaskSummary) taskRow {
	return taskRow{
		ID: t.ID, Project: t.Project, Title: t.Title, Status: string(t.Status),
		Priority: string(t.Priority), UpdatedAt: stamp(t.UpdatedAt),
		Href: taskHref(t.Project, t.ID), ProjectHref: projectTasksHref(t.Project),
	}
}

// tasksPage is the tasks list across projects, with its filters and its numbered pager.
type tasksPage struct {
	Project        string
	ProjectOptions []option
	StatusOptions  []option
	// Query is the search text, as the form shows it: trimmed, and cut to maxQueryRunes.
	Query string
	// Filtered is set when any filter is set, which is when the form offers Clear.
	Filtered bool
	Tasks    []taskRow
	// Pager is nil when no task matches. PastEnd is set when the page asked for is past the last
	// one: the list is empty, and the page shows a link back to page 1 from Pager.
	Pager   *pager
	PastEnd bool
	// Requested is the page number the query asked for.
	Requested int
}

// maxQueryRunes is how many characters of the search text the page uses. It is core's own cap
// (core.MaxTaskQueryLength), so a longer text is cut here and never answered with an error.
const maxQueryRunes = core.MaxTaskQueryLength

// msgBadPage is the fixed message of a page number that is not a whole number from 1 up. It
// never repeats the value.
const msgBadPage = "The page number is not valid."

// truncateRunes returns s cut to at most n characters (runes), never in the middle of one.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// pageNumber reads the page parameter: 1 when it is absent, else a whole number from 1 to
// maxPageNumber. ok is false for anything else.
func pageNumber(v string) (page int, ok bool) {
	if v == "" {
		return 1, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxPageNumber {
		return 0, false
	}
	return n, true
}

// projectNames returns the names of every project, in name order, for a filter's select. It
// reads the list a page at a time, up to maxProjectOptions names, and creates no project row.
func (u *ui) projectNames(ctx context.Context) ([]string, error) {
	var names []string
	cursor := ""
	for len(names) < maxProjectOptions {
		list, err := u.cfg.Service.ProjectList(ctx, core.ProjectListRequest{Limit: core.MaxLimit, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, p := range list.Projects {
			names = append(names, p.Name)
		}
		if list.Next == "" {
			break
		}
		cursor = list.Next
	}
	return names, nil
}

// maxProjectOptions bounds the project select, so a page costs a bounded number of reads however
// many projects there are. A project past it is still reachable by a link or a typed address.
const maxProjectOptions = 500

// tasks lists the tasks of every project, or of the project named in the query, filtered by
// status and by the words of the q search, 20 to a page. The query is project, status
// (repeatable), q and page. The project filter is checked first, as a project page's is.
func (u *ui) tasks(w http.ResponseWriter, r *http.Request, s signedIn) {
	q := r.URL.Query()
	ctx := readerCtx(r, s, "")
	page, ok := pageNumber(q.Get("page"))
	if !ok {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadPage)
		return
	}
	search := truncateRunes(strings.TrimSpace(q.Get("q")), maxQueryRunes)
	offset := (page - 1) * pageSize
	req := core.TaskBrowseRequest{Query: search, Offset: &offset, Limit: pageSize}
	project := q.Get("project")
	archived := false // the filtered project is archived: its tasks still list, marked
	if project != "" {
		if !core.ValidProjectName(project) {
			u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
			return
		}
		p, err := u.project(ctx, project)
		if err != nil {
			u.pageError(ctx, w, r, s, err)
			return
		}
		archived = p.Archived
		req.Project = project
	}
	// status repeats (DESIGN §5.5): every value is a filter. The select shows the first one,
	// since it is the only one the form can set; the others come back only from a typed URL.
	var statuses []core.TaskStatus
	for _, v := range q["status"] {
		if v != "" {
			statuses = append(statuses, core.TaskStatus(v))
		}
	}
	req.Status = statuses
	status := ""
	if len(statuses) > 0 {
		status = string(statuses[0])
	}
	list, err := u.cfg.Service.TaskBrowse(ctx, req)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	names, err := u.projectNames(ctx)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	if project != "" && !slices.Contains(names, project) {
		names = append(names, project) // an archived project, or one past the bound: it has a row, the select still shows it
	}
	// The links of the pager carry the filters as the page read them, not as they were typed.
	links := url.Values{}
	if project != "" {
		links.Set("project", project)
	}
	for _, st := range statuses {
		links.Add("status", string(st))
	}
	if search != "" {
		links.Set("q", search)
	}
	href := pageHrefFunc("/ui/tasks", links)
	out := tasksPage{
		Project:        project,
		ProjectOptions: markArchived(optionsOf(project, "All projects", append([]string{""}, names...)...), project, archived),
		StatusOptions: optionsOf(status, "any status", "", "open", "active", "blocked",
			"done", "failed", "abandoned"),
		Query:     search,
		Filtered:  len(links) > 0,
		Pager:     newPager(page, list.Total, pageSize, "task", "tasks", href),
		Requested: page,
	}
	out.PastEnd = out.Pager != nil && page > out.Pager.Pages
	for _, t := range list.Tasks {
		row := taskRowOf(t)
		var lessons, mistakes int
		if closed(t.Status) {
			if d, err := u.closeRecord(r, s, t.Project, t.ID); err == nil {
				lessons, mistakes = len(d.Lessons), len(d.Mistakes)
			}
		}
		row.Counts = countLinks(row.Href,
			countOf(lessons, "lesson", "lessons"), "#lessons",
			countOf(mistakes, "mistake", "mistakes"), "#mistakes",
			countOf(len(u.taskLearnings(r, s, t.Project, t.ID)), "learning", "learnings"), "#learnings")
		out.Tasks = append(out.Tasks, row)
	}
	u.render(w, http.StatusOK, "tasks", view{Title: "Tasks", Nav: u.navFor(ctx, s), Refresh: refreshOf(r), Archived: archived, Page: out})
}

// ---- one task ----

// stepRow is one step of a task's plan.
type stepRow struct {
	Number   int
	Title    string
	Agent    string
	Status   string
	Attempts int
	Summary  string
	// Glyph names the cairn the trail draws for the step: done (grey) for a step that is
	// over, current (Carbon) for the active one, planned (pale) for one still to come.
	Glyph string
}

// stepGlyph is the cairn of a step's status (docs/WEB-UI-DESIGN.md, Wayfinding).
func stepGlyph(s core.StepStatus) string {
	switch s {
	case core.StepActive:
		return "current"
	case core.StepPending:
		return "planned"
	default:
		return "done"
	}
}

// eventRow is one entry of a task's journal. A review entry carries its verdict and counts,
// or the words that none was recorded (CONTRACT §4, §9 item 39).
type eventRow struct {
	At, Kind, Agent, Step, Text string
	IsReview                    bool
	Verdict, Counts             string
}

// criterionRow is one acceptance criterion, with its result once the task is closed.
type criterionRow struct {
	Ord                         int
	Criterion, Result, Evidence string
}

// fileRow is a key file or a deliverable of a task.
type fileRow struct {
	Path, Note string
}

// lessonRow is one lesson of a close record.
type lessonRow struct {
	Kind, Text, Why, Correction string
}

// mistakeRow is one mistake of a close record.
type mistakeRow struct {
	Agent, Mistake, Impact, Correction, Prevention string
}

// taskPage is one task: the header, the brief, the steps, the journal, the close record and the
// token usage.
type taskPage struct {
	Project, ID, Title, Status, Priority, Owner string
	ProjectHref                                 string
	NextAction, Blockers, OutcomeSummary        string
	Goal, Context, Constraints                  string
	OpenedAt, StartedAt, ClosedAt, UpdatedAt    string
	Criteria                                    []criterionRow
	KeyFiles                                    []fileRow
	Steps                                       []stepRow
	Events                                      []eventRow
	EventsNext                                  string
	HasClose                                    bool
	CloseCounts                                 string
	NoLessonsReason                             string
	Lessons                                     []lessonRow
	Mistakes                                    []mistakeRow
	Deliverables                                []fileRow
	LearningsHref                               string
	// Learnings are the learnings proposed with this task, newest first, and LearningsCount is
	// "4 learnings" for them, or "" for none (#303).
	Learnings      []learningRow
	LearningsCount string
	// Tokens is the usage of the task, by step and by model, for the tokens section.
	Tokens tokensTab
}

// task shows one task of the project named in the path. The project and the id are checked
// first, then the project, then the task.
func (u *ui) task(w http.ResponseWriter, r *http.Request, s signedIn) {
	project, id := r.PathValue("project"), r.PathValue("task")
	ctx := readerCtx(r, s, "")
	if !core.ValidProjectName(project) || !taskIDPattern.MatchString(id) {
		u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
		return
	}
	pctx := readerCtx(r, s, project)
	proj, err := u.project(pctx, project)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	detail, err := u.cfg.Service.TaskGet(pctx, core.TaskGetRequest{ID: id})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	journal, err := u.cfg.Service.TaskGet(pctx, core.TaskGetRequest{
		ID: id, Section: core.SectionEvents, Limit: pageSize, Cursor: r.URL.Query().Get("cursor"),
	})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	out := taskPageOf(detail, journal)
	out.EventsNext = pageHref(r, r.URL.Path, journal.Next)
	out.LearningsHref = projectLearningsHref(project)
	for _, l := range u.taskLearnings(r, s, project, id) {
		row := learningRowOf(l)
		row.Href = learningHref(l)
		out.Learnings = append(out.Learnings, row)
	}
	out.LearningsCount = countOf(len(out.Learnings), "learning", "learnings")
	out.Tokens = u.tokensTab(r, s, project, id)
	u.render(w, http.StatusOK, "task", view{Title: id, Nav: u.navFor(pctx, s), Refresh: refreshOf(r), Archived: proj.Archived, Page: out})
}

// taskPageOf converts a task's detail, and its journal page, to the page.
func taskPageOf(d, journal *core.TaskDetail) taskPage {
	t := d.Task
	p := taskPage{
		Project: t.Project, ProjectHref: projectTasksHref(t.Project), ID: t.ID, Title: t.Title,
		Status:   string(t.Status),
		Priority: string(t.Priority), Owner: t.Owner, NextAction: t.NextAction,
		Blockers: t.Blockers, OutcomeSummary: t.OutcomeSummary,
		Goal: t.Goal, Context: t.Context, Constraints: t.Constraints,
		OpenedAt: stamp(t.OpenedAt), StartedAt: stampPtr(t.StartedAt),
		ClosedAt: stampPtr(t.ClosedAt), UpdatedAt: stamp(t.UpdatedAt),
		HasClose:        t.Status == core.TaskDone || t.Status == core.TaskFailed,
		NoLessonsReason: d.NoLessonsReason,
	}
	for _, c := range d.Criteria {
		p.Criteria = append(p.Criteria, criterionRow{
			Ord: c.Ord, Criterion: c.Criterion, Result: string(c.Result), Evidence: c.Evidence,
		})
	}
	for _, f := range d.KeyFiles {
		p.KeyFiles = append(p.KeyFiles, fileRow{Path: f.Path, Note: f.Note})
	}
	numbers := map[int64]int{}
	for _, s := range d.Steps {
		numbers[s.ID] = s.Number
		p.Steps = append(p.Steps, stepRow{
			Number: s.Number, Title: s.Title, Agent: s.Agent, Status: string(s.Status),
			Attempts: s.Attempts, Summary: s.Summary, Glyph: stepGlyph(s.Status),
		})
	}
	for _, e := range journal.Events {
		row := eventRow{At: stamp(e.OccurredAt), Kind: string(e.Kind), Agent: e.Agent, Text: e.Text}
		if e.StepID != nil {
			if n, ok := numbers[*e.StepID]; ok {
				row.Step = "step " + strconv.Itoa(n)
			}
		}
		if e.Kind == core.EventReview {
			row.IsReview = true
			row.Verdict, row.Counts = reviewOf(e.Data)
		}
		p.Events = append(p.Events, row)
	}
	p.Lessons = lessonRowsOf(d.Lessons)
	if p.HasClose {
		p.CloseCounts = closeCounts(len(d.Lessons), len(d.Mistakes))
	}
	for _, m := range d.Mistakes {
		p.Mistakes = append(p.Mistakes, mistakeRow{
			Agent: m.Agent, Mistake: m.Mistake, Impact: string(m.Impact),
			Correction: m.Correction, Prevention: m.Prevention,
		})
	}
	for _, f := range d.Deliverables {
		p.Deliverables = append(p.Deliverables, fileRow{Path: f.Path, Note: f.Note})
	}
	return p
}

// reviewOf reads a review entry's data: its verdict and counts. An entry with no data was written
// before the verdict was recorded, and reads as no verdict.
func reviewOf(data json.RawMessage) (verdict, counts string) {
	if len(data) == 0 {
		return "no verdict recorded", ""
	}
	var v struct {
		Verdict  string `json:"verdict"`
		Critical int    `json:"critical"`
		Warnings int    `json:"warnings"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "no verdict recorded", ""
	}
	return v.Verdict, fmt.Sprintf("%d critical, %d warnings", v.Critical, v.Warnings)
}

// ---- learnings ----

// learningRow is one learning. Project and its links are set on the cross-project list; the
// task link is set when the learning has a task of a valid project and id. Ratifiable is set
// for an operator on an accepted learning, and Decide is set for an operator on a proposed one.
type learningRow struct {
	ID                                            int64
	Project, ProjectHref                          string
	Kind, Title, Body, Target, Rationale, Example string
	Status, DecidedBy, DecidedAt, DecisionNote    string
	TaskID, TaskHref                              string
	// Category and CategoryHref name the learning's category and the page filtered to it;
	// DeferredUntil is the day a deferral ends, "" when it is not deferred (#305).
	Category, CategoryHref, DeferredUntil string
	// HeldBack is set on a proposed learning whose text looks like a secret: the AI review will
	// not read it (core.HeldBack, PLAN M6.8 item 5). The page marks it; nothing is stored.
	HeldBack bool
	// Suggestion is the newest suggested decision an agent made, if any (#305).
	Suggestion *suggestionView
	// Href is the learning on its project's learnings page, filtered to its status; it is set
	// on the task page's list (#303).
	Href string
	// PageHref is the learning's own page, /ui/learnings/{id} (#320).
	PageHref   string
	Ratifiable bool
	Decide     *decideForm
	// Verbs are the decision links of the learning, in a row: Accept, Reject, Defer and Supersede
	// as they apply. They are set for an operator only (#321).
	Verbs []decideLink
}

// decideLink is one verb of a learning's row of decisions (#321). Without the script it is a plain
// link to the learning's page, with the decision preselected and the return target in the address.
// With app.js a click opens the page's one decision dialog instead, and the script reads what it
// needs from the data attributes the template draws from these fields.
type decideLink struct {
	// Verb is the word on the button, Status the decision it chooses, and Href the page link.
	Verb, Status, Href string
	// ID is the learning, Action the form's action, From the form's from value (the return target,
	// or "learning") and Current the learning's status now.
	ID                    int64
	Action, From, Current string
	// Sources holds the codes of the directives the learning is a source of, space apart.
	Sources string
	// Note and SupersededBy start the dialog's fields when an agent's suggestion is this decision.
	Note, SupersededBy string
}

// decideDialog is what the one decision dialog of a page needs (#321): the csrf value of its form,
// and the day a deferral ends by default and the first day it may end. It is set for an operator
// only, so a viewer's page carries no dialog and no csrf field.
type decideDialog struct {
	CSRF, Until, MinUntil string
}

// newDecideDialog returns the dialog of an operator's page, with the same deferral days as the
// page's decide forms.
func newDecideDialog(csrf string) *decideDialog {
	now := time.Now().UTC()
	return &decideDialog{
		CSRF:     csrf,
		Until:    now.AddDate(0, 0, core.DeferDays).Format("2006-01-02"),
		MinUntil: now.AddDate(0, 0, 1).Format("2006-01-02"),
	}
}

// decideChoices are the verbs of a learning's decisions, in the order they are shown.
var decideChoices = []struct{ Verb, Status string }{
	{"Accept", string(core.LearningAccepted)},
	{"Reject", string(core.LearningRejected)},
	{"Defer", statusDeferred},
	{"Supersede", string(core.LearningSuperseded)},
}

// decideLinksOf returns the decision links of learning l. A proposed learning gets all four verbs.
// A learning that is not proposed is decided again, which has no Defer (only a proposed learning is
// deferred, CONTRACT §9 item 56) and no verb for the status it already has. ret is the return
// target, a path returnTarget accepted, or "" when the link comes from the learning's own page with
// no list to go back to: the form then posts from=learning.
func decideLinksOf(l core.Learning, ret string) []decideLink {
	proposed := l.Status == core.LearningProposed
	from := ret
	if from == "" {
		from = fromLearning
	}
	var sources []string
	for _, c := range l.SourceOf {
		if core.ValidDirectiveCode(c) { // the script splits this on spaces, so only a plain code goes in
			sources = append(sources, c)
		}
	}
	var out []decideLink
	for _, c := range decideChoices {
		if c.Status == statusDeferred && !proposed {
			continue
		}
		if !proposed && c.Status == string(l.Status) {
			continue
		}
		q := url.Values{"decide": {c.Status}}
		if ret != "" {
			q.Set("from", ret)
		}
		link := decideLink{
			Verb: c.Verb, Status: c.Status,
			Href: learningPageHref(l.ID) + "?" + q.Encode() + "#decide",
			ID:   l.ID, Action: decideAction(l.ID, ""), From: from, Current: string(l.Status),
			Sources: strings.Join(sources, " "),
		}
		// An agent's suggestion starts the form only when the operator chooses what it suggested.
		if r := l.Recommendation; proposed && r != nil && decisionOf(r.Verdict) == c.Status {
			link.Note = r.Reason
			if r.SupersededBy != nil {
				link.SupersededBy = strconv.FormatInt(*r.SupersededBy, 10)
			}
		}
		out = append(out, link)
	}
	return out
}

// fromLearning is the value of the decide form's from field on the learning's own page, when there
// is no list to return to.
const fromLearning = "learning"

// returnTarget checks a from value that names where a decision returns to, and gives the path to go
// back to, or "" when the value is not one (#321). It is a fixed kind of local address and nothing
// else: the learnings list, /ui/learnings, or one project's, /ui/p/{project}/learnings, with an
// optional query. It has no scheme, no host, no fragment, no space or control character and no
// backslash, so it can never lead off the site. The query is parsed and written again, so what is
// returned is the one form of it. The value "learning" is not a path and gives "".
func returnTarget(raw string) string {
	if raw == "" || len(raw) > 1024 || raw[0] != '/' {
		return ""
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r == '\\' || r == '#' {
			return ""
		}
	}
	path, query, hasQuery := strings.Cut(raw, "?")
	if path != pathLearnings {
		project, ok := strings.CutPrefix(path, "/ui/p/")
		if !ok {
			return ""
		}
		if project, ok = strings.CutSuffix(project, "/learnings"); !ok || projectLearningsHref(project) != path {
			return ""
		}
	}
	if !hasQuery || query == "" {
		return path
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return ""
	}
	return path + "?" + q.Encode()
}

// preselect starts the decide form d on the decision the address asked for (#321). A value that is
// not a decision this form offers is ignored, never an error. The agent's suggested note starts the
// form only when the choice is what the agent suggested; any other choice starts with no note, so
// the operator writes their own.
func preselect(d *decideForm, decide string) {
	switch decide {
	case string(core.LearningAccepted), string(core.LearningRejected), string(core.LearningSuperseded):
	case statusDeferred:
		if d.NoDefer {
			return
		}
	default:
		return
	}
	if d.Status != decide {
		d.Note, d.SupersededBy, d.Suggested = "", "", false
	}
	d.Status = decide
}

// suggestionView is an agent's suggested decision on a learning, as the page shows it (#305).
// Decision is the operator's decision it maps to: accepted, rejected, deferred or superseded. AIReview is set
// for a suggestion written by the reserved agent ai-review (PLAN M6.8 item 6 cut (f)), and the page then labels
// it. The model that wrote it is not shown: the recommendation row stores no model, and the add-on's model
// setting can change after a run, so a model read from the setting now would not be the one that made it.
type suggestionView struct {
	Verdict, Decision, Agent, At, Reason string
	SupersededBy, SupersededHref         string
	Cites                                []citeLink
	AIReview                             bool
}

// citeLink is one thing a suggestion cites: a directive, a learning or a task. Href is "" when
// the page has nowhere to link it.
type citeLink struct {
	Label, Href string
}

// decideForm is the decide form of one proposed learning. Its values are the defaults, or the
// ones the operator typed when the decision failed (DESIGN §5.5). Project is the page the form
// sits on, which the decision returns to when it fails; it is "" on the all-projects list.
type decideForm struct {
	ID                         int64
	Project                    string
	Status, SupersededBy, Note string
	// Until is the day a deferral ends, and MinUntil the first day it may be (#305).
	Until, MinUntil string
	// Suggested is set when the form starts on an agent's suggested decision (#305).
	Suggested bool
	// Action is where the form posts. It carries the page's filter, so a failed decision shows
	// the same list again; a deferred learning is only on the deferred list (#305).
	Action string
	// CSRF is the value of the form's hidden csrf field (DESIGN §5.5).
	CSRF string
	// FromPage is set on the form of the learning's own page: it posts a hidden from field, so the
	// decision returns to that page, on success and on failure (#320).
	FromPage bool
	// Return is the list the decision returns to, a path returnTarget accepted: the form posts it
	// as its from field, in place of "learning" (#321).
	Return string
	// Redecision is set when the learning is not proposed any more: the note is then required by
	// core as well as by the UI, and the form says why (#320).
	Redecision bool
	// NoDefer leaves the deferred choice and its day out. Only a proposed learning is deferred
	// (CONTRACT §9 item 56), and a form of one that is not proposed is the page's (#320).
	NoDefer bool
	// Sources are the directives the learning is a source of, shown above the fields (#320).
	Sources []directiveLink
}

// directiveLink is a directive's code and the link to it.
type directiveLink struct {
	Code, Href string
}

// learningsPage is a list of learnings, one project's or every project's, with its filters and
// its numbered pager (#320).
type learningsPage struct {
	Project     string
	AllProjects bool
	Operator    bool
	// ProjectOptions is the project filter's choices on the list across projects, and nil on a
	// project's own page, whose project is fixed by its address.
	ProjectOptions []option
	StatusOptions  []option
	KindOptions    []option
	Category       string
	// Filtered is set when any filter is not its default, which is when the form offers Clear. It
	// links to ClearHref, the list with no filter.
	Filtered  bool
	ClearHref string
	Learnings []learningRow
	// Pager is nil when no learning matches. PastEnd is set when the page asked for is past the
	// last one: the list is empty, and the page links back to page 1 from Pager.
	Pager      *pager
	PastEnd    bool
	Requested  int
	FormAction string
	// Dialog is the page's one decision dialog, set for an operator only (#321).
	Dialog *decideDialog
}

// closed reports whether a task of status st has a close record.
func closed(st core.TaskStatus) bool {
	return st == core.TaskDone || st == core.TaskFailed
}

// closeRecord reads the close section of task id in project, as the signed-in key.
func (u *ui) closeRecord(r *http.Request, s signedIn, project, id string) (*core.TaskDetail, error) {
	return u.cfg.Service.TaskGet(readerCtx(r, s, project), core.TaskGetRequest{ID: id, Section: core.SectionClose})
}

// countOf is "1 lesson" or "3 lessons", and "" for none.
func countOf(n int, one, many string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// countLine joins the counts that are not "" with " · ": "1 lesson · 4 learnings" (#303).
func countLine(counts ...string) string {
	var parts []string
	for _, c := range counts {
		if c != "" {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, " · ")
}

// closeCounts is the count line of a close record: "1 lesson · 2 mistakes". A count of zero is
// left out, so a close with neither gives "".
func closeCounts(lessons, mistakes int) string {
	return countLine(countOf(lessons, "lesson", "lessons"), countOf(mistakes, "mistake", "mistakes"))
}

// taskLearnings reads the learnings proposed with task id in project, newest first (#303). A failed
// read gives none: the list is extra to the page, so it never fails it. One page of at most 100 is
// read, which is plenty for one task.
func (u *ui) taskLearnings(r *http.Request, s signedIn, project, id string) []core.Learning {
	list, err := u.cfg.Service.LearningList(readerCtx(r, s, project), core.LearningListRequest{TaskID: id, Limit: 100})
	if err != nil {
		return nil
	}
	return list.Learnings
}

// lessonRowsOf converts a close record's lessons to rows.
func lessonRowsOf(ls []core.Lesson) []lessonRow {
	var rows []lessonRow
	for _, l := range ls {
		rows = append(rows, lessonRow{Kind: string(l.Kind), Text: l.Text, Why: l.Why, Correction: l.Correction})
	}
	return rows
}

// learningHref is learning l on its project's learnings page, filtered to its status, so the
// page lists it: "/ui/p/acme/learnings?status=accepted#l-9".
func learningHref(l core.Learning) string {
	status := string(l.Status)
	if deferred(l, time.Now()) {
		status = statusDeferred
	}
	return projectLearningsHref(l.Project) + "?status=" + url.QueryEscape(status) + "#l-" + strconv.FormatInt(l.ID, 10)
}

// statusDeferred is the learnings page's filter for proposed learnings whose deferral has not
// ended yet. It is a filter, not a stored status: a deferred learning stays proposed (#305).
const statusDeferred = "deferred"

// deferred reports whether l is proposed and deferred past now.
func deferred(l core.Learning, now time.Time) bool {
	return l.Status == core.LearningProposed && l.DeferredUntil != nil && l.DeferredUntil.After(now)
}

// projectLearnings lists one project's learnings. The project is checked first.
func (u *ui) projectLearnings(w http.ResponseWriter, r *http.Request, s signedIn) {
	project := r.PathValue("project")
	if !core.ValidProjectName(project) {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
		return
	}
	u.renderLearnings(w, r, s, project, failed{})
}

// learnings lists the learnings of every project, through learning_list with all_projects.
func (u *ui) learnings(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderLearnings(w, r, s, "", failed{})
}

// renderLearnings answers the learnings page of project, or of every project when project is "".
// A project's page checks the project before any other read, as the page does (DESIGN §5.5). f
// is the failed form to show, if any.
func (u *ui) renderLearnings(w http.ResponseWriter, r *http.Request, s signedIn, project string, f failed) {
	ctx := readerCtx(r, s, project)
	if project != "" {
		if _, err := u.project(ctx, project); err != nil {
			u.pageError(readerCtx(r, s, ""), w, r, s, err)
			return
		}
	}
	u.learningsList(ctx, w, r, s, project == "", project, f)
}

// learningsList answers a learnings page, 20 to a page by number (#320). The query is status,
// kind, category, page and, on the list across projects, project. The status defaults to
// proposed, and "all" lifts the status filter. The kind is one of the three kinds, or every kind.
// The project filter is checked before the list is read, as a project page's is; a project with
// no row is 404 and no row is created. The page does not read a cursor.
func (u *ui) learningsList(ctx context.Context, w http.ResponseWriter, r *http.Request, s signedIn, all bool, project string, f failed) {
	q := r.URL.Query()
	page, ok := pageNumber(q.Get("page"))
	if !ok {
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusBadRequest, msgBadPage)
		return
	}
	status := q.Get("status")
	if status == "" {
		status = string(core.LearningProposed)
	}
	offset := (page - 1) * pageSize
	req := core.LearningListRequest{AllProjects: all, Offset: &offset, Limit: pageSize}
	// On the list across projects, a project filter reads that one project, as its own page does,
	// and the page stays at /ui/learnings.
	filterProject := ""
	if all {
		if filterProject = q.Get("project"); filterProject != "" {
			if !core.ValidProjectName(filterProject) {
				u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
				return
			}
			ctx = readerCtx(r, s, filterProject)
			if _, err := u.project(ctx, filterProject); err != nil {
				u.pageError(readerCtx(r, s, ""), w, r, s, err)
				return
			}
			req.AllProjects = false
		}
	}
	switch status {
	case "all":
	case string(core.LearningProposed), statusDeferred:
		// proposed lists the learnings waiting now; deferred, the ones set aside (#305).
		d := status == statusDeferred
		req.Status = []core.LearningStatus{core.LearningProposed}
		req.Deferred = &d
	default:
		req.Status = []core.LearningStatus{core.LearningStatus(status)}
	}
	category := strings.TrimSpace(q.Get("category"))
	req.Category = category
	kind := q.Get("kind")
	if kind != "" {
		req.Kind = []core.LearningKind{core.LearningKind(kind)}
	}
	list, err := u.cfg.Service.LearningList(ctx, req)
	if err != nil {
		u.pageError(readerCtx(r, s, ""), w, r, s, err)
		return
	}
	base := "/ui/learnings"
	if !all {
		base = projectLearningsHref(project)
	}
	operator := s.Key.Scope == auth.ScopeOperator
	nav := u.navFor(ctx, s)
	total := 0
	if list.Total != nil {
		total = *list.Total
	}
	// The links of the pager carry the filters as the page read them, not as they were typed.
	links := url.Values{}
	if filterProject != "" {
		links.Set("project", filterProject)
	}
	if status != string(core.LearningProposed) {
		links.Set("status", status)
	}
	if kind != "" {
		links.Set("kind", kind)
	}
	if category != "" {
		links.Set("category", category)
	}
	out := learningsPage{
		Project: project, AllProjects: all, Operator: operator,
		StatusOptions: optionsOf(status, "", "proposed", statusDeferred, "accepted", "rejected",
			"applied", "retired", "superseded", "all"),
		Category:    category,
		KindOptions: optionsOf(kind, "any kind", "", "finding", "pattern", "agent-note"),
		Filtered:    len(links) > 0,
		ClearHref:   base,
		Pager:       newPager(page, total, pageSize, "learning", "learnings", pageHrefFunc(base, links)),
		Requested:   page,
		FormAction:  base,
	}
	out.PastEnd = out.Pager != nil && page > out.Pager.Pages
	if all {
		names, err := u.projectNames(readerCtx(r, s, ""))
		if err != nil {
			u.pageError(readerCtx(r, s, ""), w, r, s, err)
			return
		}
		if filterProject != "" && !slices.Contains(names, filterProject) {
			names = append(names, filterProject) // an archived project, or one past the bound: it has a row, the select still shows it
		}
		out.ProjectOptions = markArchived(optionsOf(filterProject, "All projects", append([]string{""}, names...)...),
			filterProject, u.archivedProject(readerCtx(r, s, ""), filterProject))
	}
	// A failed decision re-renders this page, so each form's action carries the filter and the page.
	formQuery := pageHrefFunc("", links)(page)
	formQuery = strings.TrimPrefix(formQuery, "?")
	// A decision started from a row returns to this list, with its filters and its page (#321).
	returnTo := pageHrefFunc(base, links)(page)
	if operator {
		out.Dialog = newDecideDialog(nav.CSRF)
	}
	for _, l := range list.Learnings {
		row := learningRowOf(l)
		row.CategoryHref = categoryHref(base, l.Category)
		if operator {
			row.Ratifiable = l.Status == core.LearningAccepted
			if l.Status == core.LearningProposed {
				row.Decide = decideFormOf(l, project, f)
				row.Decide.Action = decideAction(l.ID, formQuery)
				row.Decide.CSRF = nav.CSRF
				row.Verbs = decideLinksOf(l, returnTo)
			}
		}
		out.Learnings = append(out.Learnings, row)
	}
	code := http.StatusOK
	if f.active() {
		code = f.Status
	}
	shownProject := project
	if all {
		shownProject = filterProject
	}
	u.render(w, code, "learnings", view{Title: "Learnings", Nav: nav, Notice: f.Message, Page: out,
		Archived: u.archivedProject(readerCtx(r, s, ""), shownProject)})
}

// msgBadLearning is the fixed message of a learning address whose number is not a whole number
// from 1 up. It never repeats the value.
const msgBadLearning = "The learning number is not valid."

// decisionRow is one entry of a learning's decision history, as the page shows it. SupersededBy is
// "#12" with its link, DeferredUntil is a day, and Backfilled marks a decision recorded before
// history was kept (#320). Inferred marks a backfilled row that is a deduction, not a record: the
// data fits it and fits another history, and the page says so.
type decisionRow struct {
	Status, DecidedBy, DecidedAt, Note string
	SupersededBy, SupersededHref       string
	DeferredUntil                      string
	Backfilled, Inferred               bool
}

// learningPage is one learning with its decision history and, for an operator, the decision form.
// Sources are the directives the learning is a source of; a viewer sees them as a warning, and an
// operator sees them in the form, so the warning shows once (#320).
type learningPage struct {
	Learning learningRow
	Operator bool
	Sources  []directiveLink
	History  []decisionRow
	Decide   *decideForm
	// ListHref is the learnings list, filtered to the status the learning has.
	ListHref string
	// Dialog is the page's one decision dialog, set for an operator only (#321).
	Dialog *decideDialog
}

// historyRowsOf converts a learning's decision history, oldest first as core gives it, to rows.
func historyRowsOf(h []core.LearningDecision) []decisionRow {
	rows := make([]decisionRow, 0, len(h))
	for _, d := range h {
		row := decisionRow{
			Status: string(d.Status), DecidedBy: d.DecidedBy, DecidedAt: stamp(d.DecidedAt),
			Note: d.Note, Backfilled: d.Backfilled, Inferred: d.Inferred,
		}
		if d.SupersededBy != nil {
			row.SupersededBy = "#" + strconv.FormatInt(*d.SupersededBy, 10)
			row.SupersededHref = learningPageHref(*d.SupersededBy)
		}
		if d.DeferredUntil != nil {
			row.DeferredUntil = d.DeferredUntil.UTC().Format("2006-01-02")
		}
		rows = append(rows, row)
	}
	return rows
}

// directiveLinksOf links each directive code in codes to the directive's own page, which also
// answers for a retired directive (#322). A code that is not of the form D-0001 gets no link, since
// it is not a valid path part.
func directiveLinksOf(codes []string) []directiveLink {
	out := make([]directiveLink, 0, len(codes))
	for _, c := range codes {
		l := directiveLink{Code: c}
		if core.ValidDirectiveCode(c) {
			l.Href = directivePageHref(c)
		}
		out = append(out, l)
	}
	return out
}

// learning shows one learning: the record, the decision history oldest first, and for an operator
// the decision form (#320). The id in the path is checked first: a number that is not a whole number
// from 1 up is 400, and a learning that does not exist is 404.
func (u *ui) learning(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderLearning(w, r, s, failed{})
}

// renderLearning answers the learning page of the id in the path. f is the failed decision to show,
// if any, with the typed values in the form. The same page answers a failed decision that came
// from its own form, at the status of the failure.
func (u *ui) renderLearning(w http.ResponseWriter, r *http.Request, s signedIn, f failed) {
	ctx := readerCtx(r, s, "")
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadLearning)
		return
	}
	list, err := u.cfg.Service.LearningList(ctx, core.LearningListRequest{AllProjects: true, ID: id, Limit: 1})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	if len(list.Learnings) != 1 {
		u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
		return
	}
	l := list.Learnings[0]
	nav := u.navFor(ctx, s)
	row := learningRowOf(l)
	row.CategoryHref = categoryHref(pathLearnings, l.Category)
	listStatus := string(l.Status)
	if deferred(l, time.Now()) {
		listStatus = statusDeferred
	}
	out := learningPage{
		Learning: row, Operator: nav.Operator, Sources: directiveLinksOf(l.SourceOf),
		History:  historyRowsOf(l.History),
		ListHref: pathLearnings + "?status=" + url.QueryEscape(listStatus),
	}
	if nav.Operator {
		out.Learning.Ratifiable = l.Status == core.LearningAccepted
		// An agent's suggestion is for a learning still proposed; once decided it no longer starts the form.
		c := l
		if l.Status != core.LearningProposed {
			c.Recommendation = nil
		}
		d := decideFormOf(c, "", f)
		d.Action = decideAction(l.ID, "")
		d.CSRF, d.FromPage, d.Sources = nav.CSRF, true, out.Sources
		d.Redecision = l.Status != core.LearningProposed
		d.NoDefer = d.Redecision
		// A decision started from a list returns there, on success and on a failure shown here. The
		// target is the query's on the first view and the form's own after a failed post (#321).
		ret := returnTarget(r.URL.Query().Get("from"))
		if ret == "" {
			ret = returnTarget(r.PostForm.Get("from"))
		}
		d.Return = ret
		if !f.active() {
			preselect(d, r.URL.Query().Get("decide"))
		}
		out.Decide = d
		out.Dialog = newDecideDialog(nav.CSRF)
		out.Learning.Verbs = decideLinksOf(l, ret)
	}
	code := http.StatusOK
	if f.active() {
		code = f.Status
	}
	u.render(w, code, "learning", view{Title: "Learning " + strconv.FormatInt(id, 10), Nav: nav, Notice: f.Message, Page: out})
}

// decideFormOf returns the decide form of learning l. The form shows the typed values when the
// failed decision was for this learning. Otherwise it starts on the newest suggested decision,
// with its reason as the note, so the operator confirms or changes it (#305); with no
// suggestion no decision is chosen, so each one is a deliberate choice (#303).
func decideFormOf(l core.Learning, project string, f failed) *decideForm {
	now := time.Now().UTC()
	d := &decideForm{
		ID: l.ID, Project: project,
		Until:    now.AddDate(0, 0, core.DeferDays).Format("2006-01-02"),
		MinUntil: now.AddDate(0, 0, 1).Format("2006-01-02"),
	}
	if f.active() && f.Target == strconv.FormatInt(l.ID, 10) {
		d.Status = f.Draft["status"]
		d.SupersededBy = f.Draft["superseded_by"]
		d.Note = f.Draft["note"]
		if v := f.Draft["until"]; v != "" {
			d.Until = v
		}
		return d
	}
	if r := l.Recommendation; r != nil {
		d.Status = decisionOf(r.Verdict)
		d.Suggested = d.Status != ""
		if r.SupersededBy != nil {
			d.SupersededBy = strconv.FormatInt(*r.SupersededBy, 10)
		}
		d.Note = r.Reason
	}
	return d
}

// decideAction is the decide form's action for learning id, with the page's filter query.
func decideAction(id int64, query string) string {
	a := "/ui/learnings/" + strconv.FormatInt(id, 10) + "/decide"
	if query != "" {
		a += "?" + query
	}
	return a
}

// decisionOf is the operator's decision a suggestion maps to, or "" for one it does not know.
func decisionOf(v core.Suggestion) string {
	switch v {
	case core.SuggestAccept:
		return string(core.LearningAccepted)
	case core.SuggestReject:
		return string(core.LearningRejected)
	case core.SuggestDefer:
		return statusDeferred
	case core.SuggestSupersede:
		return string(core.LearningSuperseded)
	}
	return ""
}

// categoryHref is the learnings page at base filtered to category c, over every status, or ""
// when there is no category or no page.
func categoryHref(base, c string) string {
	if c == "" || base == "" {
		return ""
	}
	return base + "?status=all&category=" + url.QueryEscape(c)
}

// suggestionOf converts a learning's newest suggestion to its view, or nil when it has none.
func suggestionOf(l core.Learning) *suggestionView {
	r := l.Recommendation
	if r == nil {
		return nil
	}
	base := projectLearningsHref(l.Project)
	learningLink := func(id int64) string {
		if base == "" {
			return ""
		}
		return base + "?status=all#l-" + strconv.FormatInt(id, 10)
	}
	v := &suggestionView{
		Verdict: string(r.Verdict), Decision: decisionOf(r.Verdict),
		Agent: r.Agent, At: stamp(r.At), Reason: r.Reason, AIReview: r.Agent == core.ReviewAgent,
	}
	if r.SupersededBy != nil {
		v.SupersededBy = "#" + strconv.FormatInt(*r.SupersededBy, 10)
		v.SupersededHref = learningLink(*r.SupersededBy)
	}
	for _, c := range r.Cites.Directives {
		href := ""
		if core.ValidDirectiveCode(c) {
			href = directivePageHref(c)
		}
		v.Cites = append(v.Cites, citeLink{Label: c, Href: href})
	}
	for _, id := range r.Cites.Learnings {
		v.Cites = append(v.Cites, citeLink{Label: "#" + strconv.FormatInt(id, 10), Href: learningLink(id)})
	}
	for _, t := range r.Cites.Tasks {
		v.Cites = append(v.Cites, citeLink{Label: t, Href: taskHref(l.Project, t)})
	}
	return v
}

// learningRowOf converts a learning to a row.
func learningRowOf(l core.Learning) learningRow {
	return learningRow{
		ID: l.ID, Project: l.Project, ProjectHref: projectLearningsHref(l.Project),
		Kind: string(l.Kind), Title: l.Title, Body: l.Body, Target: l.Target,
		Rationale: l.Rationale, Example: l.Example, Status: string(l.Status),
		DecidedBy: l.DecidedBy, DecidedAt: stampPtr(l.DecidedAt), DecisionNote: l.DecisionNote,
		TaskID: l.TaskID, TaskHref: taskHrefAt(l.Project, l.TaskID, "learning-"+strconv.FormatInt(l.ID, 10)),
		Category: l.Category, Suggestion: suggestionOf(l),
		DeferredUntil: deferredUntil(l), PageHref: learningPageHref(l.ID),
		// Only a proposed learning goes to the review, so only a proposed one is marked.
		HeldBack: l.Status == core.LearningProposed && core.HeldBack(l),
	}
}

// learningPageHref is the page of learning id: /ui/learnings/{id} (#320).
func learningPageHref(id int64) string {
	return pathLearnings + "/" + strconv.FormatInt(id, 10)
}

// deferredUntil is the day l's deferral ends, or "" when it is not deferred now.
func deferredUntil(l core.Learning) string {
	if !deferred(l, time.Now()) {
		return ""
	}
	return l.DeferredUntil.UTC().Format("2006-01-02")
}

// ---- directives ----

// directiveRow is one directive. State is active, expired or retired: an active directive
// past its review_by is expired, and that is the list's flag, not a second list.
type directiveRow struct {
	Code, Scope, State, Title                   string
	AppliesWhen, Rule, Rationale, ReviewerCheck string
	Example, ReviewBy, RatifiedBy, RatifiedAt   string
	RetiredAt, SourceLearning, SourceProposal   string
	// Href is the directive's own page, and SourceLearningHref its source learning's page. Each is
	// "" when there is nothing valid to link to (#322).
	Href, SourceLearningHref string
	// Actions is set for an operator on a directive that is not retired. ReaffirmBy is the day
	// its reaffirm form offers, and CSRF the value of the hidden csrf field of its two forms.
	Actions    bool
	ReaffirmBy string
	CSRF       string
	// Suggestion is the newest suggested decision on the directive, or nil when it has none (M6.8 item 7). It is
	// read-only and the same for every reader: the forms above are the operator's way to act on it.
	Suggestion *directiveSuggestionView
}

// directiveSuggestionView is the AI review's suggested decision on a directive, as the page shows it. Verdict is
// reaffirm, retire, merge or reword. MergeInto is the directive that takes over, for a merge, and MergeHref its
// page ("" when the code is not of the form D-0001). Model is "" when none was stored. AIReview is set for a
// suggestion written by the reserved agent ai-review, and the page then labels it. It carries no form: the operator
// acts with the reaffirm and retire forms, and a reword is done by hand.
type directiveSuggestionView struct {
	Verdict, Agent, Model, At, Reason string
	MergeInto, MergeHref              string
	Cites                             []citeLink
	AIReview                          bool
}

// directiveSuggestionOf converts a directive's newest suggestion to its view, or nil when it has none. Each cited
// directive links to its page when the code is well formed.
func directiveSuggestionOf(r *core.DirectiveRecommendation) *directiveSuggestionView {
	if r == nil {
		return nil
	}
	v := &directiveSuggestionView{
		Verdict: string(r.Verdict), Agent: r.Agent, Model: r.Model, At: stamp(r.At), Reason: r.Reason,
		MergeInto: r.MergeInto, AIReview: r.Agent == core.ReviewAgent,
	}
	if core.ValidDirectiveCode(r.MergeInto) {
		v.MergeHref = directivePageHref(r.MergeInto)
	}
	for _, c := range r.Cites.Directives {
		href := ""
		if core.ValidDirectiveCode(c) {
			href = directivePageHref(c)
		}
		v.Cites = append(v.Cites, citeLink{Label: c, Href: href})
	}
	return v
}

// directivesPage is the directives across projects, of one state, with the head figures.
// Operator is set for an operator's key: the detail of an active directive then carries the
// reaffirm and retire forms, and the page links to the ratify form. Pager, Filtered, Requested
// and PastEnd are the numbered paging, as the tasks page has them (#322).
type directivesPage struct {
	// Proposals are the directive proposals waiting on the operator, from every project (#306).
	Proposals      []proposalView
	State          string
	StateOptions   []option
	Operator       bool
	Active         int
	Expired        int
	OldestReview   string
	OldestRatified string
	Directives     []directiveRow
	// Filtered is set when the list is not the default one (a state other than active), so the
	// page offers the Clear link.
	Filtered bool
	// Pager is nil when the list is empty. PastEnd is set when the page asked for is beyond the last
	// one, and Requested is the number asked for.
	Pager     *pager
	Requested int
	PastEnd   bool
	// Truncated is the number of directives listed when the read stopped at its bound (directiveReads)
	// with more to read, so the page says it lists only that many; 0 when the list is whole.
	Truncated int
	// ShowCap is set on the active list, which carries the cap section. CapGroups is the directives
	// the cap of core.DirectiveCap leaves out, one group for each project and role that has any; it
	// is empty when the cap leaves nothing out, and the section then says so (M6.8 item 8).
	ShowCap   bool
	CapGroups []capGroupView
}

// capGroupView is the directives the cap leaves out for one project and one role. Role is "" for a
// caller whose role has no agent directive of its own. AllRoles is set for the listing of
// directive_list with no agent, which every role's directives share.
type capGroupView struct {
	Project, Role string
	AllRoles      bool
	Directives    []capRefView
}

// capRefView is one left-out directive: its code and title, the scope as the list words it, and the
// link to its page ("" when the code is not of the form D-0001).
type capRefView struct {
	Code, Title, Scope, Href string
}

// capGroupViewsOf converts the cap groups of directive_browse to the page's form.
func capGroupViewsOf(groups []core.DirectiveCapGroup) []capGroupView {
	out := make([]capGroupView, 0, len(groups))
	for _, g := range groups {
		v := capGroupView{Project: g.Project, Role: g.Agent, AllRoles: g.AllRoles}
		for _, r := range g.Omitted {
			ref := capRefView{Code: r.Code, Title: r.Title, Scope: string(r.Scope)}
			switch r.Scope {
			case core.ScopeProject:
				ref.Scope = "project " + r.Project
			case core.ScopeAgent:
				ref.Scope = "agent " + r.Agent
			}
			if core.ValidDirectiveCode(r.Code) {
				ref.Href = directivePageHref(r.Code)
			}
			v.Directives = append(v.Directives, ref)
		}
		out = append(out, v)
	}
	return out
}

// directiveReads bounds eachDirective: that many reads of core.MaxLimit directives each. The page
// reads the whole list on every request, one store read per core.MaxLimit directives, so the bound
// keeps one request's work finite however many directives a state holds. It is a variable so a test
// can lower it. Hitting it is never silent: eachDirective reports it (#322).
var directiveReads = 100

// errDirectivesTruncated is what directiveByCode returns when it did not find the code and the scan
// stopped at directiveReads: the directive may exist, so the answer is a failure (500), not a 404.
var errDirectivesTruncated = errors.New("ui: directive list read stopped at its bound")

// eachDirective calls fn with every directive of state, in the order directive_browse gives, until
// fn returns false or the list ends. It reads the list a page at a time through the cursor, since
// directive_browse has no offset (#322). truncated is true when it stopped at directiveReads reads
// with more directives still to read; fn then saw only the first directives of the list.
func (u *ui) eachDirective(ctx context.Context, state core.DirectiveStatus, fn func(core.BrowsedDirective) bool) (truncated bool, err error) {
	return u.eachDirectiveCap(ctx, state, nil, fn)
}

// eachDirectiveCap is eachDirective that also keeps the cap view of the first read: when capOut is
// not nil, it is set to the groups directive_browse gives on its first page, the directives the cap
// leaves out for each project and role. fn may stop the walk early, but the groups come with the
// first page, so they are set either way. The first read asks for the groups (IncludeCap) only when
// capOut is not nil, because core computes them at a cost for each project and role.
func (u *ui) eachDirectiveCap(ctx context.Context, state core.DirectiveStatus, capOut *[]core.DirectiveCapGroup, fn func(core.BrowsedDirective) bool) (truncated bool, err error) {
	cursor := ""
	for i := 0; i < directiveReads; i++ {
		page, err := u.cfg.Service.DirectiveBrowse(ctx, core.DirectiveBrowseRequest{
			State: state, Limit: core.MaxLimit, Cursor: cursor, IncludeCap: capOut != nil && i == 0,
		})
		if err != nil {
			return false, err
		}
		if i == 0 && capOut != nil {
			*capOut = page.CapOmitted
		}
		for _, b := range page.Directives {
			if !fn(b) {
				return false, nil
			}
		}
		if page.Next == "" {
			return false, nil
		}
		cursor = page.Next
	}
	return true, nil
}

// directiveByCode returns the directive with code, active or retired, or nil when there is none.
// directive_browse has no read by code, so it looks through the active list and then the retired
// one, and stops at the first match. When it finds none and either scan stopped at its bound, it
// returns errDirectivesTruncated rather than nil: the directive may be past the bound.
func (u *ui) directiveByCode(ctx context.Context, code string) (*core.BrowsedDirective, error) {
	var found *core.BrowsedDirective
	anyTruncated := false
	for _, state := range []core.DirectiveStatus{core.DirectiveActive, core.DirectiveRetired} {
		truncated, err := u.eachDirective(ctx, state, func(b core.BrowsedDirective) bool {
			if b.Directive.Code == code {
				found = &b
				return false
			}
			return true
		})
		if err != nil || found != nil {
			return found, err
		}
		anyTruncated = anyTruncated || truncated
	}
	if anyTruncated {
		return nil, errDirectivesTruncated
	}
	return nil, nil
}

// directivePageHref is the page of directive code: /ui/directives/{code} (#322). The code must have
// passed core.ValidDirectiveCode.
func directivePageHref(code string) string {
	return pathDirectives + "/" + code
}

// fromDirective is the value of the reaffirm and retire forms' from field when the form sits on a
// directive's page or in its dialog: the action then returns to that page, on success and on
// failure. A form with no from field returns to the list, as before (#322).
const fromDirective = "directive"

// msgBadDirective is the fixed message of a directive address whose code is not of the form D-0001.
// It never repeats the value.
const msgBadDirective = "The directive code is not valid."

// armDirective sets the operator's parts of row: the forms of an active or expired directive, with
// the csrf value and the day the reaffirm form offers. f is the failed form to show, if any: the day
// typed before a failed reaffirm stays in that directive's form. A viewer's row is left bare, so no
// form is drawn for it (D24).
func armDirective(row *directiveRow, nav *navView, f failed) {
	if !nav.Operator || row.State == "retired" || row.Href == "" {
		return
	}
	row.Actions, row.CSRF = true, nav.CSRF
	row.ReaffirmBy = defaultReviewBy()
	if f.active() && f.Target == row.Code && f.Draft["review_by"] != "" {
		row.ReaffirmBy = f.Draft["review_by"]
	}
}

// directives lists the directives of the state in the query, active by default, with the head
// figures of the dashboard: the active count, the expired count and the oldest review_by.
func (u *ui) directives(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderDirectives(w, r, s, failed{})
}

// renderDirectives answers the directives page: a compact list, 20 to a page, with each row's
// detail in a <template> for app.js's dialog (#322). f is the failed form to show, if any; the page
// shows the state in the query, which a re-rendered page of a failed POST does not carry, so it
// is the active list. The list is read through directive_browse and paged here, since that read has
// no offset.
func (u *ui) renderDirectives(w http.ResponseWriter, r *http.Request, s signedIn, f failed) {
	q := r.URL.Query()
	ctx := readerCtx(r, s, "")
	page, ok := pageNumber(q.Get("page"))
	if !ok {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadPage)
		return
	}
	state := q.Get("state")
	if state == "" {
		state = string(core.DirectiveActive)
	}
	d, err := u.cfg.Service.Dashboard(ctx)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	var all []core.BrowsedDirective
	// Only a plain read of the active list shows the cap section. The re-render of a failed form
	// (f active) skips it, so a reaffirm, retire or decline that fails does not pay for the groups.
	showCap := state == string(core.DirectiveActive) && !f.active()
	var capGroups []core.DirectiveCapGroup
	var capOut *[]core.DirectiveCapGroup
	if showCap {
		capOut = &capGroups
	}
	truncated, err := u.eachDirectiveCap(ctx, core.DirectiveStatus(state), capOut, func(b core.BrowsedDirective) bool {
		all = append(all, b)
		return true
	})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	props, err := u.cfg.Service.DirectiveProposalList(ctx, core.DirectiveProposalListRequest{
		Status: []core.ProposalStatus{core.ProposalProposed}, AllProjects: true, Limit: 100,
	})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	nav := u.navFor(ctx, s)
	links := url.Values{}
	if state != string(core.DirectiveActive) {
		links.Set("state", state)
	}
	out := directivesPage{
		State:        state,
		StateOptions: optionsOf(state, "", "active", "retired"),
		Operator:     nav.Operator,
		Active:       d.Directives.Active,
		Expired:      d.Directives.Expired,
		OldestReview: d.Directives.OldestReviewBy,
		Filtered:     len(links) > 0,
		Pager:        newPager(page, len(all), pageSize, "directive", "directives", pageHrefFunc(pathDirectives, links)),
		Requested:    page,
	}
	out.PastEnd = out.Pager != nil && page > out.Pager.Pages
	if truncated {
		out.Truncated = len(all)
	}
	if d.Directives.OldestAgeDays != nil {
		out.OldestRatified = fmt.Sprintf("%d days ago", *d.Directives.OldestAgeDays)
	}
	for _, p := range props.Proposals {
		out.Proposals = append(out.Proposals, proposalViewOf(p, nav.Operator, f))
	}
	// The cap view is about the active list, so the retired list does not carry it.
	if showCap {
		out.ShowCap = true
		out.CapGroups = capGroupViewsOf(capGroups)
	}
	start := (page - 1) * pageSize // pageNumber keeps page at or below maxPageNumber, so this cannot overflow
	for i := start; i < len(all) && i < start+pageSize; i++ {
		row := directiveRowOf(all[i])
		armDirective(&row, nav, f)
		out.Directives = append(out.Directives, row)
	}
	code := http.StatusOK
	if f.active() {
		code = f.Status
	}
	u.render(w, code, "directives", view{Title: "Directives", Nav: nav, Notice: f.Message, Page: out})
}

// directivePage is one directive with, for an operator, its reaffirm and retire forms (#322).
type directivePage struct {
	Directive directiveRow
	// ListHref is the retired list, set for a retired directive so the page can link back to it;
	// "" for any other, whose list is the plain one.
	ListHref string
}

// directive shows one directive by its code (#322), active, expired or retired. A code that is not
// of the form D-0001 is 400, and a code with no directive is 404.
func (u *ui) directive(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderDirective(w, r, s, failed{})
}

// renderDirective answers the page of the directive in the path. f is the failed reaffirm or retire
// to show, if any, at the status of the failure: an action posted with from=directive that core
// refused shows this page again, with the message and the day typed (DESIGN §5.5).
func (u *ui) renderDirective(w http.ResponseWriter, r *http.Request, s signedIn, f failed) {
	ctx := readerCtx(r, s, "")
	code := r.PathValue("code")
	if !core.ValidDirectiveCode(code) {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadDirective)
		return
	}
	b, err := u.directiveByCode(ctx, code)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	if b == nil {
		u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
		return
	}
	nav := u.navFor(ctx, s)
	row := directiveRowOf(*b)
	armDirective(&row, nav, f)
	list := ""
	if row.State == "retired" {
		list = pathDirectives + "?state=retired"
	}
	status := http.StatusOK
	if f.active() {
		status = f.Status
	}
	u.render(w, status, "directive", view{
		Title: "Directive " + code, Nav: nav, Notice: f.Message, Page: directivePage{Directive: row, ListHref: list},
	})
}

// proposalView is a directive proposal on the directives page and the ratify form (#306). Length
// and Budget are the meter; Over is set past the budget, which warns and never blocks. RatifyHref
// opens the ratify form filled in from it, and DeclineAction is its decline form's action; both
// are set for an operator only. Note is the decline note typed before a failed decline.
type proposalView struct {
	ID                                  int64
	Project, ProjectHref, Agent, Scope  string
	Title, AppliesWhen, Rule, Rationale string
	ReviewerCheck, Example, Created     string
	Evidence                            []citeLink
	Length, Budget                      int
	Over                                bool
	RatifyHref, DeclineAction, Note     string
}

// proposalTarget is the failed-form target of proposal id's decline form.
func proposalTarget(id int64) string {
	return "p-" + strconv.FormatInt(id, 10)
}

// proposalViewOf converts a proposal to its view. operator sets the forms; f is the failed
// decline, if any, whose note the form keeps.
func proposalViewOf(p core.DirectiveProposal, operator bool, f failed) proposalView {
	v := proposalView{
		ID: p.ID, Project: p.Project, ProjectHref: projectLearningsHref(p.Project), Agent: p.Agent,
		Scope: string(p.Scope), Title: p.Title, AppliesWhen: p.AppliesWhen, Rule: p.Rule,
		Rationale: p.Rationale, ReviewerCheck: p.ReviewerCheck, Example: p.Example,
		Created: stamp(p.CreatedAt), Length: p.Length, Budget: p.Budget, Over: p.Length > p.Budget,
	}
	switch p.Scope {
	case core.ScopeProject:
		v.Scope = "project " + p.Project
	case core.ScopeAgent:
		v.Scope = "agent " + p.Role
	}
	base := projectLearningsHref(p.Project)
	for _, id := range p.Evidence.Learnings {
		href := ""
		if base != "" {
			href = base + "?status=all#l-" + strconv.FormatInt(id, 10)
		}
		v.Evidence = append(v.Evidence, citeLink{Label: "learning #" + strconv.FormatInt(id, 10), Href: href})
	}
	for _, t := range p.Evidence.Tasks {
		v.Evidence = append(v.Evidence, citeLink{Label: t, Href: taskHref(p.Project, t)})
	}
	if operator {
		id := strconv.FormatInt(p.ID, 10)
		v.RatifyHref = pathRatify + "?from_proposal=" + id
		v.DeclineAction = "/ui/directives/proposals/" + id + "/decline"
		if f.active() && f.Target == proposalTarget(p.ID) {
			v.Note = f.Draft["note"]
		}
	}
	return v
}

// defaultReviewBy is the day a reaffirm form offers: 90 days from today, in UTC (DESIGN §5.5).
func defaultReviewBy() string {
	return time.Now().UTC().AddDate(0, 0, core.DirectiveReviewDays).Format("2006-01-02")
}

// directiveRowOf converts a browsed directive to a row.
func directiveRowOf(b core.BrowsedDirective) directiveRow {
	d := b.Directive
	row := directiveRow{
		Code: d.Code, Scope: string(d.Scope), Title: d.Title,
		AppliesWhen: d.AppliesWhen, Rule: d.Rule, Rationale: d.Rationale,
		ReviewerCheck: d.ReviewerCheck, Example: d.Example,
		RatifiedBy: d.RatifiedBy, RatifiedAt: stamp(d.RatifiedAt), RetiredAt: stampPtr(d.RetiredAt),
		Suggestion: directiveSuggestionOf(b.Recommendation),
	}
	switch d.Scope {
	case core.ScopeProject:
		row.Scope = "project " + d.Project
	case core.ScopeAgent:
		row.Scope = "agent " + d.Agent
	}
	if d.ReviewBy != nil {
		row.ReviewBy = d.ReviewBy.UTC().Format("2006-01-02")
	}
	if d.SourceProposal != nil {
		row.SourceProposal = strconv.FormatInt(*d.SourceProposal, 10)
	}
	if d.SourceLearning != nil {
		row.SourceLearning = strconv.FormatInt(*d.SourceLearning, 10)
		row.SourceLearningHref = learningPageHref(*d.SourceLearning)
	}
	if core.ValidDirectiveCode(d.Code) {
		row.Href = directivePageHref(d.Code)
	}
	switch {
	case d.Status == core.DirectiveRetired:
		row.State = "retired"
	case b.Expired:
		row.State = "expired"
	default:
		row.State = "active"
	}
	return row
}

// ---- projects ----

// projectRow is one line of the project list.
type projectRow struct {
	Name, Href, DisplayName, LastSeenAt string
	Parallel, CloseOn                   string
	// CloseCount is how many of the five switches are on: the meter's fill, set by class.
	CloseCount int
}

// projectsPage is the project list, in name order.
type projectsPage struct {
	Projects []projectRow
	Next     string
}

// projects lists the projects with their settings: parallel tasks, and how many of the five
// close-policy switches are on.
func (u *ui) projects(w http.ResponseWriter, r *http.Request, s signedIn) {
	ctx := readerCtx(r, s, "")
	list, err := u.cfg.Service.ProjectList(ctx, core.ProjectListRequest{
		Cursor: r.URL.Query().Get("cursor"), Limit: pageSize,
	})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	out := projectsPage{Next: pageHref(r, "/ui/projects", list.Next)}
	for _, p := range list.Projects {
		out.Projects = append(out.Projects, projectRow{
			Name: p.Name, Href: projectSettingsHref(p.Name), DisplayName: p.DisplayName,
			LastSeenAt: stamp(p.LastSeenAt), Parallel: onOff(p.Settings.ParallelTasks),
			CloseOn:    fmt.Sprintf("%d of 5", closeSwitchesOn(p.Settings.ClosePolicy)),
			CloseCount: closeSwitchesOn(p.Settings.ClosePolicy),
		})
	}
	u.render(w, http.StatusOK, "projects", view{Title: "Projects", Nav: u.navFor(ctx, s), Page: out})
}

// closeSwitchesOn counts the close-policy switches that are on.
func closeSwitchesOn(c core.ClosePolicy) int {
	n := 0
	for _, on := range []bool{c.RequireSummary, c.RequireCriteriaResults, c.RequireLessons,
		c.RequireMistakes, c.RequireNoActiveSteps} {
		if on {
			n++
		}
	}
	return n
}

// switchRow is one close-policy switch of a project's settings. State is the stored value, as
// text. On is the value the form shows: the stored one, or the one the operator typed when a save
// failed. Key is the form field.
type switchRow struct {
	Key, Label, State string
	On                bool
}

// projectPage is one project's settings. An operator gets the form, with the display name and
// the switches as selects; a viewer gets the same values as text.
type projectPage struct {
	Name, DisplayName, CreatedAt, LastSeenAt string
	Parallel                                 string
	ParallelOn                               bool
	Switches                                 []switchRow
	LearningsHref                            string
	Operator                                 bool
}

// settingsKeys are the form fields of the settings form, in the order the page shows them. The
// first is parallel_tasks; the rest are the five close-policy switches of CONTRACT §8.
var settingsKeys = []string{
	"parallel_tasks", "require_summary", "require_criteria_results", "require_lessons",
	"require_mistakes", "require_no_active_steps",
}

// projectSettings shows one project's settings. The project is checked first.
func (u *ui) projectSettings(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderSettings(w, r, s, r.PathValue("project"), failed{})
}

// renderSettings answers the settings page of name. f is the failed save to show, if any: its
// draft holds what the operator typed, and the form shows it in place of the stored values.
func (u *ui) renderSettings(w http.ResponseWriter, r *http.Request, s signedIn, name string, f failed) {
	ctx := readerCtx(r, s, "")
	if !core.ValidProjectName(name) {
		u.pageFail(ctx, w, s, http.StatusNotFound, msgNotFound)
		return
	}
	p, err := u.project(ctx, name)
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	c := p.Settings.ClosePolicy
	// shown returns the form's value for key: the typed one after a failed save, else the stored one.
	shown := func(key string, stored bool) bool {
		if f.active() {
			if v, ok := f.Draft[key]; ok {
				return v == "on"
			}
		}
		return stored
	}
	display := p.DisplayName
	if v, ok := f.Draft["display_name"]; ok && f.active() {
		display = v
	}
	out := projectPage{
		Name: p.Name, DisplayName: display,
		CreatedAt: stamp(p.CreatedAt), LastSeenAt: stamp(p.LastSeenAt),
		Parallel:   onOff(p.Settings.ParallelTasks),
		ParallelOn: shown("parallel_tasks", p.Settings.ParallelTasks),
		Switches: []switchRow{
			{"require_summary", "Summary", onOff(c.RequireSummary), shown("require_summary", c.RequireSummary)},
			{"require_criteria_results", "Criteria results", onOff(c.RequireCriteriaResults), shown("require_criteria_results", c.RequireCriteriaResults)},
			{"require_lessons", "Lessons, or a reason for none", onOff(c.RequireLessons), shown("require_lessons", c.RequireLessons)},
			{"require_mistakes", "Mistakes", onOff(c.RequireMistakes), shown("require_mistakes", c.RequireMistakes)},
			{"require_no_active_steps", "No active steps", onOff(c.RequireNoActiveSteps), shown("require_no_active_steps", c.RequireNoActiveSteps)},
		},
		LearningsHref: projectLearningsHref(p.Name),
		Operator:      s.Key.Scope == auth.ScopeOperator,
	}
	code := http.StatusOK
	if f.active() {
		code = f.Status
	}
	u.render(w, code, "project", view{Title: p.Name, Nav: u.navFor(ctx, s), Notice: f.Message, Archived: p.Archived, Page: out})
}

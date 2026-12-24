package ui

import (
	"net/http"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// The admin pages of the stored text and the projects (CONTRACT §9 items 104 to 107; PLAN M6.7 item 3):
// Redact finds the fields that hold a text and replaces it with a marker, and Projects archives and
// unarchives. Both are admin-only like the other /ui/admin pages (adminPage and adminForm), and ask
// core for every rule: these handlers carry the text and the choices and show the answer.
//
// The text typed on the Redact page is a secret by assumption. It travels in a POST body only, never in
// an address, a redirect, a flash notice or a log line, and every page that holds it is sent no-store.

// The paths of the Redact and Projects pages are with the other admin paths in admin.go, where the
// server's route walk reads every pathAdmin constant from.

// redactTextCap is the longest text the form takes, in bytes. The form body cap (64 KiB) holds every
// chosen field as well as the text; this keeps one text from filling it.
const redactTextCap = 4096

// postedText returns the text of the form with each CRLF made one LF, so the text that the page carries
// back in its hidden field is the same whatever the browser sent. This does not decide how the text is
// matched: a stored value may hold its line breaks as CRLF, LF or a lone CR, and the store searches for
// and redacts all three forms of a text with a line break (store.FindRedactMatches).
func postedText(r *http.Request) string {
	return strings.ReplaceAll(r.PostForm.Get("text"), "\r\n", "\n")
}

// The fixed messages of the Redact page. None repeats what was typed.
const (
	msgRedactNoTargets = "Tick at least one field to redact."
	msgRedactTextLong  = "That text is too long to search for."
	msgRedactBadTarget = "A chosen field is not one that can be redacted."
)

// redactMatchRow is one field a find returned. Value is what the checkbox carries: table, row and
// column, joined with "|" (none of them holds one). Snippet is stored text and shows escaped.
type redactMatchRow struct {
	Value   string
	Table   string
	Row     string
	Column  string
	Project string
	Snippet string
	Checked bool
}

// redactApplied is the outcome of an apply, as the page reports it.
type redactApplied struct {
	Changed  int
	Skipped  int
	Deferred int
	// Checkpoint is "complete", "busy", "failed" or "" (nothing changed, none ran).
	Checkpoint string
}

// adminRedactPage is the data of the Redact page. Text is carried back in a hidden field of the apply
// form, which is why the page is no-store. Searched is set once a find has run; Matches may be empty
// then. Applied is set on the answer to an apply. Checkpoint is set on the answer to a retry.
type adminRedactPage struct {
	Text       string
	Searched   bool
	Matches    []redactMatchRow
	Truncated  bool
	Applied    *redactApplied
	Checkpoint string
	MaxRows    int
	MinRunes   int
	// TextCap is the longest text the form takes, in bytes: the textarea's limit is the server's.
	TextCap int
	CSRF    string
}

// adminRedactGet is GET /ui/admin/redact: the empty search form.
func (u *ui) adminRedactGet(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderRedact(w, r, s, http.StatusOK, "", adminRedactPage{})
}

// renderRedact writes the Redact page with status. The page is sent no-store whatever it holds.
func (u *ui) renderRedact(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice string, page adminRedactPage) {
	page.CSRF = csrfToken(s.token)
	page.MaxRows = core.MaxRedactRows
	page.MinRunes = core.RedactMinRunes
	page.TextCap = redactTextCap
	w.Header().Set("Cache-Control", "no-store")
	u.render(w, status, "admin_redact", view{Title: "Redact", Nav: u.navFor(readerCtx(r, s, ""), s), Notice: notice, Page: page})
}

// redactFound asks core for the fields that hold text and turns the answer into page rows. A failure
// is returned for the caller to answer.
func (u *ui) redactFound(r *http.Request, s signedIn, text string) (page adminRedactPage, err error) {
	res, err := u.cfg.Admin.RedactFind(readerCtx(r, s, ""), core.RedactFindRequest{Text: text})
	if err != nil {
		return page, err
	}
	page = adminRedactPage{Text: text, Searched: true, Truncated: res.Truncated, Matches: make([]redactMatchRow, 0, len(res.Matches))}
	for i, m := range res.Matches {
		page.Matches = append(page.Matches, redactMatchRow{
			Value: m.Table + "|" + m.Row + "|" + m.Column, Table: m.Table, Row: m.Row, Column: m.Column,
			Project: m.Project, Snippet: m.Snippet,
			// The first fields up to one call's limit start ticked, so an apply with no change of the boxes
			// is one that core takes; the rest wait for the next apply.
			Checked: i < core.MaxRedactRows,
		})
	}
	return page, nil
}

// redactFail answers a failed core call of the Redact page: invalid is 400 and refused 409, each with
// core's message and, when text is still held, the search shown again so the admin can choose again;
// anything else is adminFail's. The message is core's fixed one and never holds the text.
//
// posted is the set of boxes the admin had ticked ("table|row|column"), or nil. After a refusal the
// search is shown with exactly those boxes ticked, less the field the refusal names, so the admin's own
// choices stay and the next press does not stop at the same field again. With nil (a find, or a call
// refused before any field was judged) the first fields up to one call's limit start ticked.
func (u *ui) redactFail(w http.ResponseWriter, r *http.Request, s signedIn, err error, text string, posted map[string]bool) {
	status := 0
	switch core.KindOf(err) {
	case core.KindInvalid:
		status = http.StatusBadRequest
	case core.KindRefused:
		status = http.StatusConflict
	default:
		u.adminFail(w, r, s, err)
		return
	}
	page := adminRedactPage{Text: text}
	if again, ferr := u.redactFound(r, s, text); ferr == nil {
		page = again
		if posted != nil && status == http.StatusConflict {
			refused := ""
			if f, ok := core.RedactRefusedField(err); ok {
				refused = f.Table + "|" + f.Row + "|" + f.Column
			}
			for i := range page.Matches {
				m := &page.Matches[i]
				m.Checked = posted[m.Value] && m.Value != refused
			}
		}
	}
	u.renderRedact(w, r, s, status, coreMessage(err), page)
}

// adminRedactFind is POST /ui/admin/redact/find, after adminForm's checks: it searches for the text in
// the body and shows the fields that hold it, each with a checkbox. The search writes nothing.
func (u *ui) adminRedactFind(w http.ResponseWriter, r *http.Request, s signedIn) {
	text := postedText(r)
	if len(text) > redactTextCap {
		u.renderRedact(w, r, s, http.StatusBadRequest, msgRedactTextLong, adminRedactPage{})
		return
	}
	page, err := u.redactFound(r, s, text)
	if err != nil {
		u.redactFail(w, r, s, err, "", nil)
		return
	}
	u.renderRedact(w, r, s, http.StatusOK, "", page)
}

// adminRedactApply is POST /ui/admin/redact/apply, after adminForm's checks. The body carries the text
// again (a hidden field of the find page) and one "target" value per ticked field. Core replaces the
// text in those fields, in one transaction, and the page then searches again so what is left shows:
// fields a time-limited call did not reach, or any the apply skipped. A refusal names the field it
// stopped at (core's message), and nothing was written.
func (u *ui) adminRedactApply(w http.ResponseWriter, r *http.Request, s signedIn) {
	text := postedText(r)
	if len(text) > redactTextCap {
		u.renderRedact(w, r, s, http.StatusBadRequest, msgRedactTextLong, adminRedactPage{})
		return
	}
	var targets []core.RedactTarget
	posted := map[string]bool{}
	for _, v := range r.PostForm["target"] {
		parts := strings.Split(v, "|")
		if len(parts) != 3 {
			u.redactFail(w, r, s, core.Invalid("%s", msgRedactBadTarget), text, nil)
			return
		}
		targets = append(targets, core.RedactTarget{Table: parts[0], Row: parts[1], Column: parts[2]})
		posted[v] = true
	}
	if len(targets) == 0 {
		u.redactFail(w, r, s, core.Invalid("%s", msgRedactNoTargets), text, nil)
		return
	}
	res, err := u.cfg.Admin.RedactApply(readerCtx(r, s, ""), core.RedactApplyRequest{Text: text, Targets: targets, RemoteAddr: u.clientAddr(r)})
	if err != nil {
		u.redactFail(w, r, s, err, text, posted)
		return
	}
	// Search again: what still holds the text is what the admin has left to do.
	page, ferr := u.redactFound(r, s, text)
	if ferr != nil {
		page = adminRedactPage{}
	}
	page.Applied = &redactApplied{Changed: res.Changed, Skipped: res.Skipped, Deferred: res.Deferred, Checkpoint: res.Checkpoint}
	u.renderRedact(w, r, s, http.StatusOK, "", page)
}

// adminRedactCheckpoint is POST /ui/admin/redact/checkpoint, after adminForm's checks: it runs the
// checkpoint again, for an apply that reported busy or failed. It carries no text.
func (u *ui) adminRedactCheckpoint(w http.ResponseWriter, r *http.Request, s signedIn) {
	got, err := u.cfg.Admin.RedactCheckpoint(readerCtx(r, s, ""))
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	u.renderRedact(w, r, s, http.StatusOK, "", adminRedactPage{Checkpoint: got})
}

// ---- the project list of the admin ----

// adminProjectRow is one project of the admin's project page.
type adminProjectRow struct {
	Name string
	// Archived is the time it was archived, "" for an active project.
	Archived string
}

// adminProjectsPage is the data of GET /ui/admin/projects. Done is a good action's notice.
type adminProjectsPage struct {
	Projects []adminProjectRow
	Done     string
	CSRF     string
}

// projectDone maps the whole query of a redirect after a good archive to its notice, as userDone does.
var projectDone = map[string]string{
	"done=archive":   "The project was archived. It is hidden from the project lists and the menu, and nothing of it was deleted.",
	"done=unarchive": "The project was unarchived. It is in the project lists again.",
}

// adminProjects is GET /ui/admin/projects: every project, archived ones included, each with the button
// that archives or unarchives it.
func (u *ui) adminProjects(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.renderAdminProjects(w, r, s, http.StatusOK, "", projectDone[r.URL.RawQuery])
}

// renderAdminProjects writes the Projects page with status. notice is a failure's message, done a good
// action's, both fixed text.
func (u *ui) renderAdminProjects(w http.ResponseWriter, r *http.Request, s signedIn, status int, notice, done string) {
	ctx := readerCtx(r, s, "")
	list, err := u.cfg.Admin.ProjectAdminList(ctx)
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	page := adminProjectsPage{Projects: make([]adminProjectRow, 0, len(list)), Done: done, CSRF: csrfToken(s.token)}
	for _, p := range list {
		page.Projects = append(page.Projects, adminProjectRow{Name: p.Name, Archived: stampPtr(p.ArchivedAt)})
	}
	u.render(w, status, "admin_projects", view{Title: "Projects", Nav: u.navFor(ctx, s), Notice: notice, Page: page})
}

// adminProjectArchive is POST /ui/admin/projects/{project}/archive, after adminForm's checks. The form
// must carry confirm=yes (else 400, core not called), since an archive hides a project from the menu. A
// good one is a 303 to the page with a fixed notice. Core refuses a project that is archived already
// (409) and answers 404 for one that does not exist.
func (u *ui) adminProjectArchive(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.projectAction(w, r, s, true)
}

// adminProjectUnarchive is POST /ui/admin/projects/{project}/unarchive, after adminForm's checks. It
// asks for no confirmation: it only puts a project back.
func (u *ui) adminProjectUnarchive(w http.ResponseWriter, r *http.Request, s signedIn) {
	u.projectAction(w, r, s, false)
}

// projectAction is the body of the archive and unarchive handlers.
func (u *ui) projectAction(w http.ResponseWriter, r *http.Request, s signedIn, archive bool) {
	req := core.ProjectArchiveRequest{Project: r.PathValue("project"), RemoteAddr: u.clientAddr(r)}
	var err error
	if archive {
		if r.PostForm.Get("confirm") != "yes" {
			u.renderAdminProjects(w, r, s, http.StatusBadRequest, msgConfirm, "")
			return
		}
		err = u.cfg.Admin.ProjectArchive(readerCtx(r, s, ""), req)
	} else {
		err = u.cfg.Admin.ProjectUnarchive(readerCtx(r, s, ""), req)
	}
	if err == nil {
		done := "unarchive"
		if archive {
			done = "archive"
		}
		http.Redirect(w, r, pathAdminProjects+"?done="+done, http.StatusSeeOther)
		return
	}
	switch core.KindOf(err) {
	case core.KindInvalid:
		u.renderAdminProjects(w, r, s, http.StatusBadRequest, coreMessage(err), "")
	case core.KindRefused:
		u.renderAdminProjects(w, r, s, http.StatusConflict, coreMessage(err), "")
	case core.KindNotFound:
		u.pageFail(readerCtx(r, s, ""), w, s, http.StatusNotFound, msgNotFound)
	default:
		u.adminFail(w, r, s, err)
	}
}

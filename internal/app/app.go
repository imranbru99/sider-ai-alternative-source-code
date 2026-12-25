package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

// fold makes searches ignore case in every script, not only in English.
func init() {
	platform.ExtraFuncs["dir"] = func(v any) string { return bitext.Dir(fmt.Sprint(v)) }
	platform.ExtraFuncs["langname"] = func(v any) string { return bitext.LangName(fmt.Sprint(v)) }
	platform.ExtraFuncs["hit"] = hit
	sqlite.MustRegisterDeterministicScalarFunction("fold", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		v, _ := args[0].(string)
		return strings.ToLower(v), nil
	})
}

type (
	// Row is a database record.
	Row = platform.Row
	ctx = platform.Ctx
)

func fail(format string, args ...any) error { return platform.UserError(fmt.Sprintf(format, args...)) }

// A text has passages. A sheet is one second column of a text and has one cell per passage.
const schema = `
CREATE TABLE IF NOT EXISTS texts(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, title TEXT NOT NULL, lang TEXT NOT NULL, private INTEGER NOT NULL DEFAULT 0, sentences INTEGER NOT NULL DEFAULT 1, origin TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_texts ON texts(workspace_id,updated_at);
CREATE TABLE IF NOT EXISTS passages(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, text_id INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE, pos INTEGER NOT NULL, para INTEGER NOT NULL, kind TEXT NOT NULL, body TEXT NOT NULL, hash TEXT NOT NULL, since INTEGER NOT NULL DEFAULT 1, gone INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_passages ON passages(text_id,gone,pos);
CREATE TABLE IF NOT EXISTS passage_log(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, passage_id INTEGER NOT NULL REFERENCES passages(id) ON DELETE CASCADE, version INTEGER NOT NULL, body TEXT NOT NULL, hash TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS ix_passage_log ON passage_log(passage_id,id);
CREATE TABLE IF NOT EXISTS revisions(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, text_id INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE, n INTEGER NOT NULL, state TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', user_id INTEGER NOT NULL, payload TEXT NOT NULL DEFAULT '', same INTEGER NOT NULL DEFAULT 0, changed INTEGER NOT NULL DEFAULT 0, added INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_revisions ON revisions(text_id,id);
CREATE TABLE IF NOT EXISTS sheets(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, text_id INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE, kind TEXT NOT NULL, lang TEXT NOT NULL, title TEXT NOT NULL, brief_id INTEGER NOT NULL DEFAULT 0, reviewer_id INTEGER NOT NULL DEFAULT 0, second INTEGER NOT NULL DEFAULT 0, due TEXT NOT NULL DEFAULT '', ready INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_sheets ON sheets(text_id);
CREATE INDEX IF NOT EXISTS ix_sheets_ws ON sheets(workspace_id);
CREATE TABLE IF NOT EXISTS cells(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, sheet_id INTEGER NOT NULL REFERENCES sheets(id) ON DELETE CASCADE, passage_id INTEGER NOT NULL REFERENCES passages(id) ON DELETE CASCADE, body TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'empty', origin TEXT NOT NULL DEFAULT '', source_hash TEXT NOT NULL DEFAULT '', rev INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, approver_id INTEGER NOT NULL DEFAULT 0, assignee_id INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, UNIQUE(sheet_id,passage_id));
CREATE INDEX IF NOT EXISTS ix_cells_passage ON cells(passage_id);
CREATE INDEX IF NOT EXISTS ix_cells_who ON cells(workspace_id,assignee_id);
CREATE TABLE IF NOT EXISTS cell_log(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, cell_id INTEGER NOT NULL REFERENCES cells(id) ON DELETE CASCADE, rev INTEGER NOT NULL, body TEXT NOT NULL, state TEXT NOT NULL, origin TEXT NOT NULL, user_id INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_cell_log ON cell_log(cell_id,id);
CREATE TABLE IF NOT EXISTS waivers(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, cell_id INTEGER NOT NULL REFERENCES cells(id) ON DELETE CASCADE, finding TEXT NOT NULL, user_id INTEGER NOT NULL, created_at INTEGER NOT NULL, UNIQUE(cell_id,finding));
CREATE TABLE IF NOT EXISTS remarks(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, passage_id INTEGER NOT NULL REFERENCES passages(id) ON DELETE CASCADE, sheet_id INTEGER NOT NULL REFERENCES sheets(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, body TEXT NOT NULL, done INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_remarks ON remarks(passage_id,sheet_id);
CREATE TABLE IF NOT EXISTS marks(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, passage_id INTEGER NOT NULL REFERENCES passages(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, colour TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, UNIQUE(passage_id,user_id));
CREATE TABLE IF NOT EXISTS asks(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, text_id INTEGER NOT NULL REFERENCES texts(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, passage_id INTEGER NOT NULL DEFAULT 0, question TEXT NOT NULL, answer TEXT NOT NULL DEFAULT '', refs TEXT NOT NULL DEFAULT '{}', state TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_asks ON asks(text_id,user_id);
CREATE TABLE IF NOT EXISTS memory(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, lang TEXT NOT NULL, target_lang TEXT NOT NULL, source TEXT NOT NULL, target TEXT NOT NULL, hash TEXT NOT NULL, target_hash TEXT NOT NULL, cell_id INTEGER NOT NULL DEFAULT 0, text_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL, origin TEXT NOT NULL, created_at INTEGER NOT NULL, UNIQUE(workspace_id,lang,target_lang,hash,target_hash));
CREATE INDEX IF NOT EXISTS ix_memory_cell ON memory(cell_id);
CREATE TABLE IF NOT EXISTS runs(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, sheet_id INTEGER NOT NULL REFERENCES sheets(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, state TEXT NOT NULL, message TEXT NOT NULL DEFAULT '', tokens INTEGER NOT NULL DEFAULT 0, requests INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_runs ON runs(workspace_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS ix_runs_one ON runs(sheet_id) WHERE state IN ('running','paused');
CREATE TABLE IF NOT EXISTS run_items(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE, cell_id INTEGER NOT NULL REFERENCES cells(id) ON DELETE CASCADE, rev INTEGER NOT NULL, state TEXT NOT NULL DEFAULT 'queued', tries INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '', UNIQUE(run_id,cell_id));
CREATE INDEX IF NOT EXISTS ix_run_items_cell ON run_items(cell_id);
CREATE TABLE IF NOT EXISTS shares(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, sheet_id INTEGER NOT NULL REFERENCES sheets(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, hash TEXT NOT NULL UNIQUE, sealed TEXT NOT NULL, approved INTEGER NOT NULL DEFAULT 1, note TEXT NOT NULL DEFAULT '', until INTEGER NOT NULL, withdrawn INTEGER NOT NULL DEFAULT 0, views INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_shares ON shares(workspace_id,id);
`

// service carries what the modules share.
type service struct {
	*platform.App
	stop context.Context
	runs chan struct{} // limits model runs at the same time
	read chan struct{} // limits files being read at the same time
	busy sync.Map      // one lock for each column: only one worker drafts it
}

func newService(c context.Context, a *platform.App) *service {
	return &service{App: a, stop: c, runs: make(chan struct{}, 6), read: make(chan struct{}, 3)}
}

// Setup registers the modules.
func Setup(c context.Context, a *platform.App) error {
	if _, err := a.DB.Exec(schema); err != nil {
		return err
	}
	s := newService(c, a)
	for _, rs := range s.resources() {
		if err := a.AddResource(rs); err != nil {
			return err
		}
	}
	if _, err := a.DB.Exec(`CREATE TRIGGER IF NOT EXISTS tr_wordlists AFTER DELETE ON wordlists BEGIN DELETE FROM terms WHERE list_id=old.id AND workspace_id=old.workspace_id; END;
CREATE TRIGGER IF NOT EXISTS tr_briefs AFTER DELETE ON briefs BEGIN UPDATE sheets SET brief_id=0 WHERE brief_id=old.id; END;`); err != nil {
		return err
	}
	s.textRoutes()
	s.benchRoutes()
	s.versionRoutes()
	s.runRoutes()
	s.askRoutes()
	s.memoryRoutes()
	s.shareRoutes()
	s.workRoutes()
	s.apiRoutes()
	a.Dashboard, a.Starter = s.dashboard, s.starter
	// whatever was with a model when the server stopped has an unknown end: it is never sent again without asking
	for _, q := range []string{
		"UPDATE run_items SET state='unsure' WHERE state='sent'",
		"UPDATE runs SET state='paused', message='The server was restarted. Continue when you are ready.' WHERE state='running'",
		"UPDATE asks SET state='failed', answer='The server was restarted before the answer arrived.' WHERE state='waiting'",
	} {
		if _, err := a.DB.Run(q); err != nil {
			return err
		}
	}
	a.Every(c, time.Hour, func(context.Context) {
		if _, err := a.DB.Run("DELETE FROM revisions WHERE state='pending' AND created_at<?", platform.Now()-7*86400); err != nil {
			slog.Error("clean previews", "err", err)
		}
	})
	return nil
}

func (s *service) resources() []*platform.Resource {
	langs := []string{"any"}
	for _, l := range bitext.Langs {
		langs = append(langs, l.Code)
	}
	member := func(c *ctx, table string, id int64) error {
		if id != 0 && s.DB.Int("SELECT COUNT(*) FROM "+table+" WHERE id=? AND workspace_id=?", id, c.WSID()) == 0 {
			return fail("Choose a word list of this workspace.")
		}
		return nil
	}
	return []*platform.Resource{
		{Key: "wordlists", Title: "Word lists", Singular: "word list", Desc: "A word list belongs to a pair of languages. Its words are checked in every text of that pair. Add the words themselves under Words.", Icon: "list",
			Fields: []platform.Field{
				{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
				{Name: "source_lang", Label: "From", Type: "select", Options: langs, Default: "any", List: true, Help: "Language code of the source, or any."},
				{Name: "target_lang", Label: "To", Type: "select", Options: langs, Default: "any", List: true, Help: "Language code of the second column, or any."},
				{Name: "active", Label: "Use this list", Type: "bool", Default: "1", List: true},
				{Name: "about", Label: "What it is for", Type: "textarea"},
			}},
		{Key: "terms", Title: "Words", Singular: "word", Desc: "Fixed: must be translated as given. Forbidden: must not appear in the second column. Keep: a name that stays as it is.", Icon: "file",
			Fields: []platform.Field{
				{Name: "source", Label: "Word or phrase", Type: "text", Required: true, List: true, Help: "For a forbidden word, write the word that must not appear in the second column."},
				{Name: "target", Label: "Write this", Type: "text", List: true, Help: "The fixed translation, or a better word for a forbidden one. Separate several accepted forms with |."},
				{Name: "rule", Label: "Rule", Type: "select", Options: []string{"fixed", "forbidden", "keep"}, Default: "fixed", List: true},
				{Name: "list_id", Label: "Word list", Type: "ref", Ref: "wordlists", List: true, Required: true},
				{Name: "case_sensitive", Label: "Upper and lower case matter", Type: "bool"},
				{Name: "note", Label: "Note", Type: "textarea"},
			},
			Check: func(c *ctx, r Row) error {
				if r.I("list_id") == 0 {
					return fail("Choose a word list. Create one first if there is none.")
				}
				if r.S("rule") == "fixed" && strings.TrimSpace(strings.ReplaceAll(r.S("target"), "|", "")) == "" {
					return fail("A fixed word needs its translation.")
				}
				if len(bitext.Words(r.S("source"))) == 0 || len(r.S("source")) > 300 || len(r.S("target")) > 600 {
					return fail("Write a word or a short phrase.")
				}
				return member(c, "wordlists", r.I("list_id"))
			}},
		{Key: "briefs", Title: "Briefs", Singular: "brief", Desc: "A brief tells people and the model for whom a second column is written and in which tone. Choose it in the settings of a column.", Icon: "chat",
			Fields: []platform.Field{
				{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
				{Name: "readers", Label: "For whom", Type: "text", List: true},
				{Name: "tone", Label: "Tone", Type: "select", Options: []string{"neutral", "formal", "friendly", "simple"}, Default: "neutral", List: true},
				{Name: "rules", Label: "What to watch", Type: "textarea", Required: true},
			},
			Check: func(_ *ctx, r Row) error {
				if len(r.S("rules")) > 4000 {
					return fail("Keep the brief under 4,000 characters.")
				}
				return nil
			}},
	}
}

// tx runs fn in one transaction. Nothing inside may use the database outside the transaction.
func (s *service) tx(fn func(*sql.Tx) error) error {
	t, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback() }()
	if err := fn(t); err != nil {
		return err
	}
	return t.Commit()
}

func api(c *ctx) bool { return strings.HasPrefix(c.R.URL.Path, "/api/") }

// viewer is the person a private text must belong to. Keys see shared texts only.
func person(c *ctx) int64 {
	if api(c) {
		return -1
	}
	return c.UID()
}

// text loads a text the current person may see.
func (s *service) text(c *ctx, id int64) (Row, error) {
	r, err := s.DB.One("SELECT t.*, u.name AS who FROM texts t LEFT JOIN users u ON u.id=t.user_id WHERE t.id=? AND t.workspace_id=? AND (t.private=0 OR t.user_id=?)", id, c.WSID(), person(c))
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

// sheet loads a second column with the facts about its text.
func (s *service) sheet(c *ctx, id int64) (Row, error) {
	r, err := s.DB.One("SELECT s.*, t.title AS text_title, t.lang AS source_lang, t.private, t.user_id AS text_owner, t.version FROM sheets s JOIN texts t ON t.id=s.text_id WHERE s.id=? AND s.workspace_id=? AND (t.private=0 OR t.user_id=?)", id, c.WSID(), person(c))
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

const lineCols = "c.id, c.sheet_id, c.passage_id, c.body, c.state, c.origin, c.source_hash, c.rev, c.user_id, c.approver_id, c.assignee_id, c.updated_at, p.pos, p.para, p.kind, p.body AS source, p.hash, p.since, p.gone, p.text_id, COALESCE(u.name,'') AS writer, COALESCE(w.name,'') AS assignee, COALESCE(v.name,'') AS approver"
const lineFrom = " FROM cells c JOIN passages p ON p.id=c.passage_id LEFT JOIN users u ON u.id=c.user_id LEFT JOIN users w ON w.id=c.assignee_id LEFT JOIN users v ON v.id=c.approver_id "

// cell loads one passage of a second column.
func (s *service) cell(c *ctx, id int64) (cell, sheet Row, err error) {
	cell, err = s.DB.One("SELECT "+lineCols+lineFrom+"WHERE c.id=? AND c.workspace_id=?", id, c.WSID())
	if err == nil && cell == nil {
		err = platform.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	sheet, err = s.sheet(c, cell.I("sheet_id"))
	return cell, sheet, err
}

// passage loads a passage of a text the current person may see.
func (s *service) passage(c *ctx, id int64) (Row, error) {
	r, err := s.DB.One("SELECT p.* FROM passages p JOIN texts t ON t.id=p.text_id WHERE p.id=? AND p.workspace_id=? AND (t.private=0 OR t.user_id=?)", id, c.WSID(), person(c))
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

func (s *service) lines(sheet int64) ([]Row, error) {
	return s.DB.All("SELECT "+lineCols+lineFrom+"WHERE c.sheet_id=? AND p.gone=0 ORDER BY p.pos", sheet)
}

// tell sends a live event to those who may see the text.
func (s *service) tell(sheet Row, event string, data any) {
	topic := fmt.Sprintf("ws:%d", sheet.I("workspace_id"))
	if sheet.B("private") {
		topic = fmt.Sprintf("user:%d", sheet.I("text_owner"))
	}
	s.Hub.Publish(topic, event, data)
}

// terms returns the words that count for a pair of languages.
func (s *service) terms(ws int64, from, to string) []bitext.Term {
	rs, err := s.DB.All("SELECT t.* FROM terms t JOIN wordlists l ON l.id=t.list_id AND l.workspace_id=t.workspace_id WHERE t.workspace_id=? AND l.active=1 AND l.source_lang IN ('any',?) AND l.target_lang IN ('any',?) ORDER BY t.id LIMIT 5000", ws, from, to)
	if err != nil {
		slog.Error("word lists", "err", err)
	}
	out := make([]bitext.Term, 0, len(rs))
	for _, r := range rs {
		out = append(out, bitext.Term{ID: r.I("id"), Kind: r.S("rule"), Source: r.S("source"), Target: r.S("target"), Note: r.S("note"), Case: r.B("case_sensitive")})
	}
	return bitext.Prepare(out)
}

func pair(sheet, line Row, terms []bitext.Term) bitext.Pair {
	return bitext.Pair{Source: line.S("source"), Target: line.S("body"), From: sheet.S("source_lang"), To: sheet.S("lang"), Kind: sheet.S("kind"), Terms: terms, Changed: line.S("body") != "" && line.S("source_hash") != line.S("hash")}
}

// waived returns the findings that people marked as fine, per cell.
func (s *service) waived(sheet int64) map[int64]map[string]bool {
	out := map[int64]map[string]bool{}
	rs, _ := s.DB.All("SELECT w.cell_id, w.finding FROM waivers w JOIN cells c ON c.id=w.cell_id WHERE c.sheet_id=?", sheet)
	for _, r := range rs {
		id := r.I("cell_id")
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		out[id][r.S("finding")] = true
	}
	return out
}

// report adds the open findings to every line. The rule "uneven" looks at the whole column.
func (s *service) report(sheet Row, lines []Row) {
	terms, fine := s.terms(sheet.I("workspace_id"), sheet.S("source_lang"), sheet.S("lang")), s.waived(sheet.I("id"))
	first := map[string]Row{}
	for _, l := range lines {
		list := bitext.Check(pair(sheet, l, terms))
		if l.S("body") != "" && sheet.S("kind") == "translation" {
			if f := first[l.S("hash")]; f == nil {
				first[l.S("hash")] = l
			} else if bitext.Hash(f.S("body")) != bitext.Hash(l.S("body")) {
				list = append(list, bitext.Finding{Rule: "uneven", Level: "look", Text: fmt.Sprintf("Passage %d has the same source but another text.", f.I("pos")), Detail: f.S("body")})
			}
		}
		open, ok := bitext.Open(list, fine[l.I("id")])
		l["Findings"], l["Fine"] = open, ok
		stops, looks := 0, 0
		for _, f := range open {
			if f.Rule == "missing" {
				continue
			}
			if f.Level == "stop" {
				stops++
			} else {
				looks++
			}
		}
		l["stops"], l["looks"] = int64(stops), int64(looks)
	}
}

func (s *service) model(ws Row) agent.Model {
	if ws.S("llm_base") != "" {
		return agent.Model{Base: ws.S("llm_base"), Key: s.Open(ws.S("llm_key")), Name: ws.S("llm_model"), AllowPrivate: s.Cfg.AllowPrivateNet}
	}
	return agent.Model{Base: s.Cfg.LLMBase, Key: s.Cfg.LLMKey, Name: s.Cfg.LLMModel, AllowPrivate: true}
}

func modelText(err error) string {
	var f *agent.Failure
	if errors.As(err, &f) {
		t := f.Error()
		return strings.ToUpper(t[:1]) + t[1:] + "."
	}
	return "The model did not answer in a usable way."
}

func atoi(v string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64); return n }

func (s *service) members(ws int64) []Row {
	rs, _ := s.DB.All("SELECT u.id, u.name, m.role FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.name", ws)
	return rs
}

// tidy cleans what people and models write into a second column. Line breaks stay.
func tidy(v string) string {
	ls := strings.Split(strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n"), "\n")
	for i := range ls {
		ls[i] = bitext.Clean(ls[i])
	}
	return strings.Trim(strings.Join(ls, "\n"), "\n")
}

var kindNames = map[string]string{"translation": "Translation", "plain": "Plain version", "explain": "Explanation", "own": "Own words"}

func columnTitle(kind, lang string) string {
	if kind == "translation" {
		return bitext.LangName(lang)
	}
	return kindNames[kind] + " (" + bitext.LangName(lang) + ")"
}

// hit marks the places where a search was found. It compares character by character, because a lower-case letter can need more bytes than its capital.
func hit(q, text string) template.HTML {
	low := func(v string) []rune { return []rune(strings.ToLower(v)) }
	rs, a, b := []rune(text), low(text), low(q)
	if len(b) == 0 || len(a) != len(rs) {
		return template.HTML(template.HTMLEscapeString(text))
	}
	var out strings.Builder
	for i := 0; i < len(rs); {
		if i+len(b) <= len(a) && slices.Equal(a[i:i+len(b)], b) {
			out.WriteString("<mark>" + template.HTMLEscapeString(string(rs[i:i+len(b)])) + "</mark>")
			i += len(b)
			continue
		}
		out.WriteString(template.HTMLEscapeString(string(rs[i])))
		i++
	}
	return template.HTML(out.String())
}

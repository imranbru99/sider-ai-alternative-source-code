package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

const (
	perPage = 40
	maxCell = 20_000
)

// clash is returned when somebody else saved a passage first.
type clash struct{ cell Row }

func (clash) Error() string { return "changed by somebody else" }

func (s *service) benchRoutes() {
	s.Member("GET /app/texts/{id}", "viewer", s.bench)
	s.Member("GET /app/texts/{id}/read", "viewer", s.readPage)
	s.Member("GET /app/sheets/{id}/checks", "viewer", s.checksPage)
	s.Member("POST /app/sheets/{id}", "editor", s.saveSheet)
	s.Member("POST /app/sheets/{id}/delete", "editor", func(c *ctx) error {
		sh, err := s.sheet(c, c.ID("id"))
		if err != nil {
			return err
		}
		if sh.I("user_id") != c.UID() && !c.Can("manager") {
			return fail("Only the person who added this column or a manager can delete it.")
		}
		if s.DB.Int("SELECT COUNT(*) FROM sheets WHERE text_id=?", sh.I("text_id")) < 2 {
			return fail("A text keeps at least one column. Delete the text instead.")
		}
		if _, err := s.DB.Run("DELETE FROM sheets WHERE id=?", sh.I("id")); err != nil {
			return err
		}
		return c.Go("/app/texts/"+sh.S("text_id"), "The column was deleted.")
	})
	s.Member("POST /app/sheets/{id}/assign", "editor", s.assign)
	s.Member("POST /app/sheets/{id}/approve", "editor", s.approveMany)
	s.Member("POST /app/sheets/{id}/memory", "editor", s.fillFromMemory)
	s.Member("GET /app/cells/{id}", "viewer", s.cellPage)
	s.Member("POST /app/cells/{id}", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		err = s.save(sh, cell, c.UID(), c.R.FormValue("body"), atoi(c.F("rev")), c.F("seen"), "person")
		var cl clash
		if errors.As(err, &cl) {
			return s.showClash(c, cl.cell, sh, tidy(c.R.FormValue("body")))
		}
		if err != nil {
			return err
		}
		return s.after(c, sh, cell.I("id"), "Saved.")
	})
	s.Member("POST /app/cells/{id}/approve", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		if err := s.approve(c, sh, cell, atoi(c.F("rev"))); err != nil {
			return err
		}
		return s.after(c, sh, cell.I("id"), "Approved.")
	})
	s.Member("POST /app/cells/{id}/reopen", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		if n, err := s.DB.Changed("UPDATE cells SET state='edited', approver_id=0, rev=rev+1, updated_at=? WHERE id=? AND rev=? AND state='approved'", platform.Now(), cell.I("id"), atoi(c.F("rev"))); err != nil {
			return err
		} else if n == 0 {
			return fail("This passage changed in the meantime. Look at it again.")
		}
		s.moved(sh, cell.I("id"), c.UID())
		return s.after(c, sh, cell.I("id"), "Open again.")
	})
	s.Member("POST /app/cells/{id}/fine", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		k := c.F("finding")
		if c.F("undo") == "1" {
			_, err = s.DB.Run("DELETE FROM waivers WHERE cell_id=? AND finding=?", cell.I("id"), k)
		} else {
			lines := []Row{cell}
			if s.report(sh, lines); !slices.ContainsFunc(cell["Findings"].([]bitext.Finding), func(f bitext.Finding) bool { return f.Key() == k }) && !strings.HasPrefix(k, "uneven:") {
				return fail("This note is no longer there.")
			}
			if strings.HasPrefix(k, "missing:") || strings.HasPrefix(k, "source:") {
				return fail("This can only be solved by writing.")
			}
			if len(k) > 60 {
				return fail("This note is not known.")
			}
			_, err = s.DB.Run("INSERT INTO waivers(workspace_id,cell_id,finding,user_id,created_at) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", c.WSID(), cell.I("id"), k, c.UID(), platform.Now())
		}
		if err != nil {
			return err
		}
		return s.after(c, sh, cell.I("id"), "Noted.")
	})
	s.Member("POST /app/cells/{id}/restore", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		old, err := s.DB.One("SELECT * FROM cell_log WHERE id=? AND cell_id=?", atoi(c.F("entry")), cell.I("id"))
		if err != nil || old == nil {
			return platform.ErrNotFound
		}
		if err := s.save(sh, cell, c.UID(), old.S("body"), atoi(c.F("rev")), cell.S("source_hash"), "person"); err != nil {
			var cl clash
			if errors.As(err, &cl) {
				return fail("This passage changed in the meantime. Look at it again.")
			}
			return err
		}
		return s.after(c, sh, cell.I("id"), "The earlier text is back.")
	})
	s.Member("POST /app/cells/{id}/suggest", "editor", s.suggest)
	s.Member("POST /app/cells/{id}/remarks", "viewer", s.addRemark)
	s.Member("POST /app/remarks/{id}/done", "viewer", s.remarkDone)
	s.Member("POST /app/passages/{id}/mark", "viewer", s.mark)
}

// after answers scripts with the new row and forms with a redirect.
func (s *service) after(c *ctx, sh Row, id int64, msg string) error {
	if c.R.Header.Get("Accept") == "application/json" {
		cell, _, err := s.cell(c, id)
		if err != nil {
			return err
		}
		s.report(sh, []Row{cell})
		finds := []Row{}
		for _, f := range cell["Findings"].([]bitext.Finding) {
			if f.Rule != "missing" {
				finds = append(finds, Row{"level": f.Level, "text": f.Text})
			}
		}
		return c.JSON(200, Row{"id": id, "rev": cell["rev"], "state": cell["state"], "stops": cell["stops"], "looks": cell["looks"], "finds": finds, "message": msg, "progress": s.progress(sh.I("id"))})
	}
	if c.F("back") == "bench" {
		return c.Go(fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")), msg)
	}
	return c.Go(fmt.Sprintf("/app/cells/%d", id), msg)
}

func (s *service) progress(sheet int64) Row {
	r, _ := s.DB.One("SELECT COUNT(*) total, COALESCE(SUM(c.state='approved'),0) approved, COALESCE(SUM(c.state='edited'),0) edited, COALESCE(SUM(c.state='draft'),0) draft, COALESCE(SUM(c.state='empty'),0) empty FROM cells c JOIN passages p ON p.id=c.passage_id AND p.gone=0 WHERE c.sheet_id=?", sheet)
	return r
}

func (s *service) moved(sh Row, cell, by int64) {
	r, _ := s.DB.One("SELECT c.id, c.rev, c.state, c.sheet_id, u.name AS who FROM cells c LEFT JOIN users u ON u.id=? WHERE c.id=?", by, cell)
	if r != nil {
		s.tell(sh, "cell", Row{"id": r["id"], "rev": r["rev"], "state": r["state"], "sheet": r["sheet_id"], "who": r["who"], "by": by})
	}
}

// save writes one passage. rev is what the person saw; a newer one means that somebody was faster.
func (s *service) save(sh, cell Row, uid int64, body string, rev int64, seen, origin string) error {
	body = tidy(body)
	if len([]rune(body)) > maxCell {
		return fail("A passage can have up to 20,000 characters.")
	}
	if cell.I("gone") != 0 {
		return fail("This passage is no longer part of the text.")
	}
	state := "edited"
	if body == "" {
		state, origin = "empty", ""
	}
	if len(seen) != len(cell.S("hash")) {
		seen = cell.S("hash")
	}
	if body == cell.S("body") && cell.S("state") == "approved" && rev == cell.I("rev") && seen == cell.S("source_hash") {
		return nil
	}
	now := platform.Now()
	err := s.tx(func(x *sql.Tx) error {
		r, err := x.Exec("UPDATE cells SET body=?, state=?, origin=?, source_hash=?, rev=rev+1, user_id=?, approver_id=0, updated_at=? WHERE id=? AND rev=?", body, state, origin, seen, uid, now, cell.I("id"), rev)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return clash{}
		}
		return keep(x, cell, body, state, origin, uid, now)
	})
	if errors.As(err, &clash{}) {
		now, e := s.DB.One("SELECT "+lineCols+lineFrom+"WHERE c.id=?", cell.I("id"))
		if e != nil || now == nil {
			return platform.ErrNotFound
		}
		return clash{now}
	}
	if err != nil {
		return err
	}
	_, _ = s.DB.Run("UPDATE texts SET updated_at=? WHERE id=?", now, sh.I("text_id"))
	s.moved(sh, cell.I("id"), uid)
	s.maybeReady(sh)
	return nil
}

// keep writes the history of a passage: the state before the first change and every change after it, 30 at most.
func keep(x *sql.Tx, cell Row, body, state, origin string, uid, now int64) error {
	if cell.S("body") != "" {
		if _, err := x.Exec("INSERT INTO cell_log(workspace_id,cell_id,rev,body,state,origin,user_id,created_at) SELECT ?1,?2,?3,?4,?5,?6,?7,?8 WHERE NOT EXISTS(SELECT 1 FROM cell_log WHERE cell_id=?2)", cell.I("workspace_id"), cell.I("id"), cell.I("rev"), cell.S("body"), cell.S("state"), cell.S("origin"), cell.I("user_id"), cell.I("updated_at")); err != nil {
			return err
		}
	}
	if body == cell.S("body") {
		return nil
	}
	if _, err := x.Exec("INSERT INTO cell_log(workspace_id,cell_id,rev,body,state,origin,user_id,created_at) SELECT workspace_id,id,rev,?,?,?,?,? FROM cells WHERE id=?", body, state, origin, uid, now, cell.I("id")); err != nil {
		return err
	}
	_, err := x.Exec("DELETE FROM cell_log WHERE cell_id=?1 AND id NOT IN (SELECT id FROM cell_log WHERE cell_id=?1 ORDER BY id DESC LIMIT 30)", cell.I("id"))
	return err
}

// maybeReady tells the reviewer once that every passage is written.
func (s *service) maybeReady(sh Row) {
	r, _ := s.DB.One("SELECT reviewer_id, ready FROM sheets WHERE id=?", sh.I("id"))
	if r == nil || r.I("reviewer_id") == 0 || r.B("ready") {
		return
	}
	if p := s.progress(sh.I("id")); p.I("empty")+p.I("draft") > 0 {
		return
	}
	if n, _ := s.DB.Changed("UPDATE sheets SET ready=1 WHERE id=? AND ready=0", sh.I("id")); n == 1 {
		s.Notify(r.I("reviewer_id"), "Ready for your review: "+platform.Trunc(80, sh.S("text_title")), fmt.Sprintf("/app/texts/%d?sheet=%d&show=edited", sh.I("text_id"), sh.I("id")))
	}
}

func (s *service) mayApprove(c *ctx, sh, cell Row) error {
	if r := sh.I("reviewer_id"); r != 0 && r != c.UID() && !c.Can("manager") {
		return fail("This column has a reviewer. Only the reviewer or a manager can approve it.")
	}
	if sh.B("second") && cell.I("user_id") == c.UID() {
		return fail("This column needs a second person. You wrote this passage, so somebody else approves it.")
	}
	return nil
}

func (s *service) approve(c *ctx, sh, cell Row, rev int64) error {
	if err := s.mayApprove(c, sh, cell); err != nil {
		return err
	}
	if cell.I("rev") != rev {
		return fail("This passage changed in the meantime. Look at it again before you approve it.")
	}
	if cell.S("state") == "approved" {
		return nil
	}
	s.report(sh, []Row{cell})
	for _, f := range cell["Findings"].([]bitext.Finding) {
		if f.Level == "stop" {
			return fail("Passage %d cannot be approved yet. %s", cell.I("pos"), f.Text)
		}
	}
	if _, err := s.approveRow(sh, cell, c.UID()); err != nil {
		return err
	}
	s.moved(sh, cell.I("id"), c.UID())
	return nil
}

// approveRow approves exactly the seen revision and remembers the pair.
func (s *service) approveRow(sh, cell Row, uid int64) (bool, error) {
	now, done := platform.Now(), false
	err := s.tx(func(x *sql.Tx) error {
		r, err := x.Exec("UPDATE cells SET state='approved', approver_id=?, rev=rev+1, updated_at=? WHERE id=? AND rev=? AND state<>'empty' AND source_hash=(SELECT hash FROM passages WHERE id=passage_id AND gone=0)", uid, now, cell.I("id"), cell.I("rev"))
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return nil
		}
		done = true
		if sh.S("kind") != "translation" || sh.B("private") {
			return nil
		}
		// a corrected translation replaces what this passage gave to the memory before
		if _, err := x.Exec("DELETE FROM memory WHERE cell_id=? AND workspace_id=?", cell.I("id"), sh.I("workspace_id")); err != nil {
			return err
		}
		_, err = x.Exec("INSERT INTO memory(workspace_id,lang,target_lang,source,target,hash,target_hash,cell_id,text_id,user_id,origin,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,'approved',?) ON CONFLICT(workspace_id,lang,target_lang,hash,target_hash) DO UPDATE SET created_at=excluded.created_at",
			sh.I("workspace_id"), sh.S("source_lang"), sh.S("lang"), cell.S("source"), cell.S("body"), bitext.Hash(cell.S("source")), bitext.Hash(cell.S("body")), cell.I("id"), sh.I("text_id"), uid, now)
		return err
	})
	if err == nil && !done && cell.S("state") != "approved" {
		return false, nil
	}
	return done, err
}

func (s *service) approveMany(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	if err := s.mayApprove(c, sh, Row{"user_id": int64(-1)}); err != nil {
		return err
	}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return err
	}
	s.report(sh, ls)
	done, own, open := 0, 0, 0
	for _, l := range ls {
		if l.S("state") != "edited" {
			continue
		}
		if l.I("stops")+l.I("looks") > 0 {
			open++
			continue
		}
		if s.mayApprove(c, sh, l) != nil {
			own++
			continue
		}
		ok, err := s.approveRow(sh, l, c.UID())
		if err != nil {
			return err
		}
		if ok {
			done++
		}
	}
	msg := fmt.Sprintf("%d passages approved.", done)
	if open > 0 {
		msg += fmt.Sprintf(" %d have something to look at.", open)
	}
	if own > 0 {
		msg += fmt.Sprintf(" %d were written by you and wait for somebody else.", own)
	}
	c.Audit("column.approve", fmt.Sprintf("%s: %d", sh.S("title"), done))
	s.tell(sh, "sheet", Row{"id": sh["id"]})
	return c.Go(fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")), msg)
}

func (s *service) saveSheet(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	title := bitext.Clean(c.F("title"))
	if title == "" || len([]rune(title)) > 80 {
		return fail("Give the column a name of up to 80 characters.")
	}
	if err := checkDue(c.F("due")); err != nil {
		return err
	}
	brief, rev, second := atoi(c.F("brief")), atoi(c.F("reviewer")), c.F("second") == "1"
	if brief != 0 && s.DB.Int("SELECT COUNT(*) FROM briefs WHERE id=? AND workspace_id=?", brief, c.WSID()) == 0 {
		return fail("Choose a brief of this workspace.")
	}
	if rev != sh.I("reviewer_id") || second != sh.B("second") {
		if !c.Can("manager") && sh.I("user_id") != c.UID() {
			return fail("Only a manager or the person who added the column can change who reviews it.")
		}
	}
	if rev != 0 && rev != c.UID() && sh.B("private") {
		return fail("A private text cannot be given to others. Share it with the workspace first.")
	}
	if rev != 0 && s.DB.Int("SELECT COUNT(*) FROM members WHERE workspace_id=? AND user_id=? AND role<>'viewer'", c.WSID(), rev) == 0 {
		return fail("Choose a reviewer who can edit in this workspace.")
	}
	ready := sh.I("ready")
	if rev != sh.I("reviewer_id") {
		ready = 0
	}
	if _, err := s.DB.Run("UPDATE sheets SET title=?, brief_id=?, reviewer_id=?, second=?, due=?, ready=? WHERE id=?", title, brief, rev, b2i(second), c.F("due"), ready, sh.I("id")); err != nil {
		return err
	}
	if rev != 0 && rev != sh.I("reviewer_id") && rev != c.UID() {
		s.Notify(rev, "You review "+platform.Trunc(80, sh.S("text_title")), fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")))
	}
	s.maybeReady(sh)
	return c.Go(fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")), "Saved.")
}

func (s *service) assign(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	from, to, who := atoi(c.F("first")), atoi(c.F("last")), atoi(c.F("member"))
	if from < 1 || to < from {
		return fail("Enter the first and the last passage.")
	}
	if who != 0 && who != c.UID() && sh.B("private") {
		return fail("A private text cannot be given to others. Share it with the workspace first.")
	}
	if who != 0 && s.DB.Int("SELECT COUNT(*) FROM members WHERE workspace_id=? AND user_id=? AND role<>'viewer'", c.WSID(), who) == 0 {
		return fail("Choose a person who can edit in this workspace.")
	}
	n, err := s.DB.Changed("UPDATE cells SET assignee_id=? WHERE sheet_id=? AND passage_id IN (SELECT id FROM passages WHERE text_id=? AND gone=0 AND pos BETWEEN ? AND ?)", who, sh.I("id"), sh.I("text_id"), from, to)
	if err != nil {
		return err
	}
	if n == 0 {
		return fail("There are no passages with these numbers.")
	}
	if who != 0 && who != c.UID() {
		s.Notify(who, fmt.Sprintf("%d passages for you: %s", n, platform.Trunc(70, sh.S("text_title"))), fmt.Sprintf("/app/texts/%d?sheet=%d&show=mine", sh.I("text_id"), sh.I("id")))
	}
	return c.Go(fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")), fmt.Sprintf("%d passages were handed out.", n))
}

// pick chooses the column from ?sheet= or the first one.
func (s *service) pick(c *ctx, text Row) (Row, []Row, error) {
	all, err := s.sheetsOf(text.I("id"))
	if err != nil || len(all) == 0 {
		return nil, nil, errors.Join(err, platform.ErrNotFound)
	}
	id := all[0].I("id")
	if w := atoi(c.F("sheet")); w != 0 {
		if !slices.ContainsFunc(all, func(r Row) bool { return r.I("id") == w }) {
			return nil, nil, platform.ErrNotFound
		}
		id = w
	}
	sh, err := s.sheet(c, id)
	return sh, all, err
}

func (s *service) bench(c *ctx) error {
	t, err := s.text(c, c.ID("id"))
	if err != nil {
		return err
	}
	sh, all, err := s.pick(c, t)
	if err != nil {
		return err
	}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return err
	}
	show := c.F("show")
	s.report(sh, ls) // the rule about equal sources needs every line, not only one page
	talk := map[int64]int64{}
	rs, _ := s.DB.All("SELECT passage_id, COUNT(*) n FROM remarks WHERE sheet_id=? AND done=0 GROUP BY passage_id", sh.I("id"))
	for _, r := range rs {
		talk[r.I("passage_id")] = r.I("n")
	}
	for _, l := range ls {
		l["talk"] = talk[l.I("passage_id")]
	}
	var sel []Row
	for _, l := range ls {
		ok := true
		switch show {
		case "empty", "draft", "edited", "approved":
			ok = l.S("state") == show
		case "mine":
			ok = l.I("assignee_id") == c.UID()
		case "stale":
			ok = l.S("body") != "" && l.S("source_hash") != l.S("hash")
		case "open":
			ok = l.I("stops")+l.I("looks") > 0
		case "remarks":
			ok = l.I("talk") > 0
		}
		if ok {
			sel = append(sel, l)
		}
	}
	page := max(1, atoi(c.F("page")))
	if at := atoi(c.F("at")); at > 0 {
		for i, l := range sel {
			if l.I("pos") == at {
				page = int64(i/perPage) + 1
			}
		}
	}
	total := int64(len(sel))
	page = min(page, max(1, (total+perPage-1)/perPage))
	from := (page - 1) * perPage
	sel = sel[min(from, total):min(from+perPage, total)]
	open := 0
	for _, l := range ls {
		if l.I("stops")+l.I("looks") > 0 {
			open++
		}
	}
	briefs, _ := s.DB.All("SELECT id, name FROM briefs WHERE workspace_id=? ORDER BY name", c.WSID())
	run, _ := s.DB.One("SELECT r.*, (SELECT COUNT(*) FROM run_items i WHERE i.run_id=r.id) AS total, (SELECT COUNT(*) FROM run_items i WHERE i.run_id=r.id AND i.state NOT IN ('queued','sent','unsure')) AS done FROM runs r WHERE r.sheet_id=? AND r.state IN ('running','paused')", sh.I("id"))
	return c.Render("bench", Row{"Title": t.S("title"), "Text": t, "Sheet": sh, "Sheets": all, "Lines": sel, "Now": s.progress(sh.I("id")), "Count": len(ls), "Open": open, "Remarks": len(talk), "Show": show, "Page": page, "Prev": page - 1, "Next": page + 1, "More": total > page*perPage, "Total": total, "Members": s.members(c.WSID()), "Briefs": briefs, "Langs": bitext.Langs, "Kinds": kindNames, "Run": run, "Model": s.model(c.WS).Ready(), "Mine": t.I("user_id") == c.UID(), "Notes": t.S("notes")})
}

func (s *service) readPage(c *ctx) error {
	t, err := s.text(c, c.ID("id"))
	if err != nil {
		return err
	}
	sh, all, err := s.pick(c, t)
	if err != nil {
		return err
	}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return err
	}
	ms, _ := s.DB.All("SELECT * FROM marks WHERE user_id=? AND passage_id IN (SELECT id FROM passages WHERE text_id=?)", c.UID(), t.I("id"))
	by := map[int64]Row{}
	for _, m := range ms {
		by[m.I("passage_id")] = m
	}
	for i, l := range ls {
		l["Mark"] = by[l.I("passage_id")]
		l["first"] = i == 0 || ls[i-1].I("para") != l.I("para")
	}
	return c.Render("read", Row{"Title": t.S("title"), "Text": t, "Sheet": sh, "Sheets": all, "Lines": ls, "Colours": colours, "Model": s.model(c.WS).Ready()})
}

func (s *service) checksPage(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return err
	}
	s.report(sh, ls)
	type item struct {
		Line Row
		F    bitext.Finding
	}
	type group struct {
		Name, Rule string
		Items      []item
		More       int
	}
	by, fine := map[string]*group{}, 0
	for _, l := range ls {
		fine += len(l["Fine"].([]bitext.Finding))
		for _, f := range l["Findings"].([]bitext.Finding) {
			g := by[f.Rule]
			if g == nil {
				g = &group{Name: bitext.RuleNames[f.Rule], Rule: f.Rule}
				by[f.Rule] = g
			}
			if len(g.Items) < 200 {
				g.Items = append(g.Items, item{l, f})
			} else {
				g.More++
			}
		}
	}
	var groups []*group
	for _, r := range []string{"source", "placeholder", "link", "keep", "forbidden", "number", "term", "uneven", "untouched", "end", "brackets", "spaces", "length", "missing"} {
		if by[r] != nil {
			groups = append(groups, by[r])
		}
	}
	return c.Render("checks", Row{"Title": "Checks: " + sh.S("text_title"), "Sheet": sh, "Groups": groups, "Waived": fine, "Count": len(ls)})
}

// cellPage shows everything about one passage.
func (s *service) cellPage(c *ctx) error {
	cell, sh, err := s.cell(c, c.ID("id"))
	if err != nil {
		return err
	}
	ls := []Row{cell}
	// the rule about equal sources needs its partner
	if first, _ := s.DB.One("SELECT "+lineCols+lineFrom+"WHERE c.sheet_id=? AND p.hash=? AND p.gone=0 AND p.pos<? AND c.body<>'' ORDER BY p.pos LIMIT 1", sh.I("id"), cell.S("hash"), cell.I("pos")); first != nil {
		ls = []Row{first, cell}
	}
	s.report(sh, ls)
	// forbidden words show up as a finding once they are used; listing all of them here would only distract
	terms := slices.DeleteFunc(bitext.Hints(cell.S("source"), s.terms(c.WSID(), sh.S("source_lang"), sh.S("lang"))), func(t bitext.Term) bool { return t.Kind == "forbidden" })
	var hits []bitext.Hit
	if sh.S("kind") == "translation" {
		mem, err := s.memory(c.WSID(), sh.S("source_lang"), sh.S("lang"))
		if err != nil {
			return err
		}
		for _, h := range mem.Find(cell.S("source"), 60, 6) {
			if !(h.Score == 100 && h.Target == cell.S("body")) && len(hits) < 3 {
				hits = append(hits, h)
			}
		}
	}
	var was []bitext.Piece
	if cell.S("body") != "" && cell.S("source_hash") != cell.S("hash") {
		if old, _ := s.DB.One("SELECT body FROM passage_log WHERE passage_id=? AND hash=? ORDER BY id DESC LIMIT 1", cell.I("passage_id"), cell.S("source_hash")); old != nil {
			was = bitext.Diff(old.S("body"), cell.S("source"))
		}
	}
	log, _ := s.DB.All("SELECT l.*, u.name AS who FROM cell_log l LEFT JOIN users u ON u.id=l.user_id WHERE l.cell_id=? ORDER BY l.id DESC LIMIT 10", cell.I("id"))
	talk, _ := s.DB.All("SELECT r.*, u.name AS who FROM remarks r LEFT JOIN users u ON u.id=r.user_id WHERE r.passage_id=? AND r.sheet_id=? ORDER BY r.id", cell.I("passage_id"), sh.I("id"))
	near, _ := s.DB.All("SELECT c.id, p.pos FROM cells c JOIN passages p ON p.id=c.passage_id WHERE c.sheet_id=? AND p.gone=0 AND p.pos IN (?,?)", sh.I("id"), cell.I("pos")-1, cell.I("pos")+1)
	d := Row{"Title": fmt.Sprintf("Passage %d", cell.I("pos")), "Cell": cell, "Sheet": sh, "Terms": terms, "Hits": hits, "Was": was, "Log": log, "Talk": talk, "Near": near, "Rules": bitext.RuleNames, "Model": s.model(c.WS).Ready(), "Edit": c.Can("editor") && cell.I("gone") == 0}
	if c.F("part") == "1" {
		return c.Render("cell_part", d)
	}
	return c.Render("cell", d)
}

func (s *service) showClash(c *ctx, now, sh Row, mine string) error {
	if c.R.Header.Get("Accept") == "application/json" {
		return c.JSON(409, Row{"error": "changed", "who": now.S("writer"), "body": now.S("body"), "rev": now["rev"], "state": now["state"]})
	}
	c.W.WriteHeader(409)
	return c.Render("clash", Row{"Title": "Two people wrote here", "Cell": now, "Sheet": sh, "Mine": mine, "Diff": bitext.Diff(now.S("body"), mine)})
}

var asks = map[string]string{
	"draft":    "Write this passage new.",
	"shorter":  "Make it shorter without losing a fact.",
	"clearer":  "Make it clearer and simpler.",
	"formal":   "Make the tone more formal.",
	"friendly": "Make the tone friendlier.",
	"literal":  "Stay closer to the source.",
	"fluent":   "Make it read more fluently, as if it had been written in this language.",
}

// suggest asks the model for another wording. Nothing is saved: the person decides.
func (s *service) suggest(c *ctx) error {
	cell, sh, err := s.cell(c, c.ID("id"))
	if err != nil {
		return err
	}
	say := func(code int, v Row) error {
		if c.R.Header.Get("Accept") == "application/json" {
			return c.JSON(code, v)
		}
		if v["error"] != nil {
			return fail("%s", v.S("error"))
		}
		return c.Render("proposal", Row{"Title": fmt.Sprintf("Proposal for passage %d", cell.I("pos")), "Cell": cell, "Sheet": sh, "New": v.S("text"), "Diff": bitext.Diff(cell.S("body"), v.S("text"))})
	}
	m := s.model(c.WS)
	if !m.Ready() {
		return say(422, Row{"error": "No language model is connected. A manager can add one under Settings."})
	}
	how := asks[c.F("how")]
	if own := bitext.Clean(c.F("wish")); c.F("how") == "own" && own != "" {
		how = platform.Trunc(300, own)
	}
	if how == "" {
		return say(422, Row{"error": "Say what should change."})
	}
	if err := s.Spend(c.WSID(), "drafts", 1); err != nil {
		var ue platform.UserError
		if errors.As(err, &ue) {
			return say(422, Row{"error": ue.Error()})
		}
		return err
	}
	body := tidy(c.R.FormValue("body"))
	if body == "" {
		body = cell.S("body")
	}
	data := Row{"source": cell.S("source"), "wish": how}
	if c.F("how") != "draft" && body != "" {
		data["current"] = body
	}
	x, cancel := context.WithTimeout(c.R.Context(), 90*time.Second)
	defer cancel()
	msg, _, err := m.Chat(x, []agent.Message{
		{Role: "system", Content: s.instructions(sh, bitext.Hints(cell.S("source"), s.terms(c.WSID(), sh.S("source_lang"), sh.S("lang")))) + "\nYou get one passage as JSON. If \"current\" is given, reword it as \"wish\" says. Answer with the new passage only, without quotation marks around it and without any comment."},
		{Role: "user", Content: toJSON(data)},
	}, nil)
	out := tidy(stripFence(msg.Content))
	if err != nil || out == "" || len([]rune(out)) > maxCell {
		s.Meter(c.WSID(), "drafts", -1)
		if err == nil {
			return say(502, Row{"error": "The model did not answer in a usable way."})
		}
		return say(502, Row{"error": modelText(err)})
	}
	return say(200, Row{"text": out})
}

func stripFence(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "```") && strings.HasSuffix(v, "```") && len(v) > 6 {
		v = v[3 : len(v)-3]
		if i := strings.IndexByte(v, '\n'); i >= 0 && i < 12 {
			v = v[i+1:]
		}
	}
	return strings.TrimSpace(v)
}

func (s *service) addRemark(c *ctx) error {
	cell, sh, err := s.cell(c, c.ID("id"))
	if err != nil {
		return err
	}
	body := tidy(c.R.FormValue("body"))
	if body == "" || len([]rune(body)) > 2000 {
		return fail("Write a comment of up to 2,000 characters.")
	}
	if _, err := s.DB.Insert("remarks", Row{"workspace_id": c.WSID(), "passage_id": cell.I("passage_id"), "sheet_id": sh.I("id"), "user_id": c.UID(), "body": body, "created_at": platform.Now()}); err != nil {
		return err
	}
	if !sh.B("private") {
		tell := map[int64]bool{sh.I("text_owner"): true, cell.I("user_id"): true, cell.I("assignee_id"): true, sh.I("reviewer_id"): true}
		rs, _ := s.DB.All("SELECT DISTINCT user_id FROM remarks WHERE passage_id=? AND sheet_id=?", cell.I("passage_id"), sh.I("id"))
		for _, r := range rs {
			tell[r.I("user_id")] = true
		}
		delete(tell, 0)
		delete(tell, c.UID())
		for u := range tell {
			if s.DB.Int("SELECT COUNT(*) FROM members WHERE workspace_id=? AND user_id=?", c.WSID(), u) > 0 {
				s.Notify(u, fmt.Sprintf("%s on passage %d: %s", c.User.S("name"), cell.I("pos"), platform.Trunc(80, body)), "/app/cells/"+cell.S("id"))
			}
		}
	}
	s.tell(sh, "remark", Row{"id": cell["id"], "by": c.UID()})
	return s.after(c, sh, cell.I("id"), "The comment was added.")
}

func (s *service) remarkDone(c *ctx) error {
	r, err := s.DB.One("SELECT * FROM remarks WHERE id=? AND workspace_id=?", c.ID("id"), c.WSID())
	if err != nil || r == nil {
		return platform.ErrNotFound
	}
	sh, err := s.sheet(c, r.I("sheet_id"))
	if err != nil {
		return err
	}
	if !c.Can("editor") && r.I("user_id") != c.UID() {
		return platform.ErrForbidden
	}
	if _, err := s.DB.Run("UPDATE remarks SET done=1-done WHERE id=?", r.I("id")); err != nil {
		return err
	}
	return s.after(c, sh, s.DB.Int("SELECT id FROM cells WHERE sheet_id=? AND passage_id=?", sh.I("id"), r.I("passage_id")), "Saved.")
}

var colours = []string{"amber", "green", "blue", "rose"}

// mark sets or removes a personal mark.
func (s *service) mark(c *ctx) error {
	p, err := s.passage(c, c.ID("id"))
	if err != nil {
		return err
	}
	col, note := c.F("colour"), bitext.Clean(c.F("note"))
	if len([]rune(note)) > 500 {
		return fail("A note can have up to 500 characters.")
	}
	if col == "" || col == "none" {
		_, err = s.DB.Run("DELETE FROM marks WHERE passage_id=? AND user_id=?", p.I("id"), c.UID())
	} else if !slices.Contains(colours, col) {
		return fail("Choose one of the colours.")
	} else {
		_, err = s.DB.Run("INSERT INTO marks(workspace_id,passage_id,user_id,colour,note,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT(passage_id,user_id) DO UPDATE SET colour=excluded.colour, note=excluded.note", c.WSID(), p.I("id"), c.UID(), col, note, platform.Now())
	}
	if err != nil {
		return err
	}
	if c.R.Header.Get("Accept") == "application/json" {
		return c.JSON(200, Row{"colour": col, "note": note})
	}
	return c.Go(fmt.Sprintf("/app/texts/%d/read?sheet=%d#p%d", p.I("text_id"), atoi(c.F("sheet")), p.I("pos")), "Saved.")
}

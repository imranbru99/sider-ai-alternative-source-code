package app

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"context"
	"database/sql"
	"io"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

func (s *service) shareRoutes() {
	s.Member("GET /app/sheets/{id}/export", "viewer", func(c *ctx) error { return s.export(c) })
	s.Member("POST /app/sheets/{id}/import", "editor", s.importXLIFF)
	s.Member("GET /app/shares", "editor", func(c *ctx) error {
		rs, err := s.DB.All("SELECT h.*, s.title AS sheet_title, t.title AS text_title, t.id AS text_id, u.name AS who FROM shares h JOIN sheets s ON s.id=h.sheet_id JOIN texts t ON t.id=s.text_id LEFT JOIN users u ON u.id=h.user_id WHERE h.workspace_id=? AND (t.private=0 OR t.user_id=?) ORDER BY h.id DESC LIMIT 200", c.WSID(), c.UID())
		if err != nil {
			return err
		}
		for _, r := range rs {
			r["live"] = int64(b2i(r.I("withdrawn") == 0 && r.I("until") > platform.Now()))
			if r.B("live") {
				r["url"] = s.Cfg.BaseURL + "/s/" + s.Open(r.S("sealed"))
			}
		}
		return c.Render("shares", Row{"Title": "Shared links", "Rows": rs})
	})
	s.Member("POST /app/sheets/{id}/share", "editor", func(c *ctx) error {
		sh, err := s.sheet(c, c.ID("id"))
		if err != nil {
			return err
		}
		d, err := time.Parse("2006-01-02", c.F("until"))
		end := d.Add(24*time.Hour - time.Second)
		if err != nil || end.Before(time.Now()) || end.After(time.Now().AddDate(1, 0, 1)) {
			return fail("Choose an end date within the next year.")
		}
		if s.DB.Int("SELECT COUNT(*) FROM shares WHERE sheet_id=? AND withdrawn=0 AND until>?", sh.I("id"), platform.Now()) >= 20 {
			return fail("This column has 20 links that still work. Withdraw one first.")
		}
		tok := platform.Token(20)
		if _, err := s.DB.Insert("shares", Row{"workspace_id": c.WSID(), "sheet_id": sh.I("id"), "user_id": c.UID(), "hash": platform.Hash(tok), "sealed": s.Seal(tok), "approved": b2i(c.F("all") != "1"), "note": platform.Trunc(200, bitext.Clean(c.F("note"))), "until": end.Unix(), "created_at": platform.Now()}); err != nil {
			return err
		}
		if !sh.B("private") {
			c.Audit("share.create", sh.S("text_title")+" until "+c.F("until"))
		}
		return c.Go("/app/shares", "The link works now. Copy it from the list.")
	})
	s.Member("POST /app/shares/{id}/withdraw", "editor", func(c *ctx) error {
		r, err := s.DB.One("SELECT * FROM shares WHERE id=? AND workspace_id=?", c.ID("id"), c.WSID())
		if err != nil || r == nil {
			return platform.ErrNotFound
		}
		sh, err := s.sheet(c, r.I("sheet_id"))
		if err != nil {
			return err
		}
		if _, err := s.DB.Run("UPDATE shares SET withdrawn=1, sealed='' WHERE id=?", r.I("id")); err != nil {
			return err
		}
		if !sh.B("private") {
			c.Audit("share.withdraw", sh.S("text_title"))
		}
		return c.Go("/app/shares", "The link no longer works.")
	})
	s.Public("GET /s/{token}", func(c *ctx) error {
		c.W.Header().Set("X-Robots-Tag", "noindex, nofollow")
		c.W.Header().Set("Referrer-Policy", "no-referrer")
		c.W.Header().Set("Cache-Control", "no-store")
		if !s.Allow("share:"+c.IP(), 120, time.Minute) {
			c.W.WriteHeader(http.StatusTooManyRequests)
			return c.Render("ended", Row{"Title": "One moment", "Text": "Too many pages were opened from your address. Try again in a minute."})
		}
		r, err := s.DB.One("SELECT h.*, s.title, s.kind, s.lang, s.text_id, t.title AS text_title, t.lang AS source_lang, w.status FROM shares h JOIN sheets s ON s.id=h.sheet_id JOIN texts t ON t.id=s.text_id JOIN workspaces w ON w.id=h.workspace_id WHERE h.hash=?", platform.Hash(c.R.PathValue("token")))
		if err != nil {
			return err
		}
		if r == nil {
			return platform.ErrNotFound
		}
		if r.B("withdrawn") || r.I("until") < platform.Now() || r.S("status") != "active" {
			c.W.WriteHeader(http.StatusGone)
			return c.Render("ended", Row{"Title": "This link has ended", "Text": "The person who shared this text set an end date or withdrew the link. Ask them for a new one."})
		}
		ls, err := s.lines(r.I("sheet_id"))
		if err != nil {
			return err
		}
		missing := 0
		for i, l := range ls {
			l["first"] = i == 0 || ls[i-1].I("para") != l.I("para")
			if r.B("approved") && l.S("state") != "approved" {
				l["body"] = ""
				missing++
			}
		}
		_, _ = s.DB.Run("UPDATE shares SET views=views+1 WHERE id=?", r.I("id"))
		return c.Render("shared", Row{"Title": r.S("text_title"), "Share": r, "Lines": ls, "Missing": missing})
	})
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func (s *service) doc(sh Row) (bitext.Doc, error) {
	d := bitext.Doc{Title: sh.S("text_title"), From: sh.S("source_lang"), To: sh.S("lang"), Kind: sh.S("kind"), Column: sh.S("title"), Made: time.Now()}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return d, err
	}
	notes := map[int64][]string{}
	rs, _ := s.DB.All("SELECT passage_id, body FROM remarks WHERE sheet_id=? AND done=0 ORDER BY id", sh.I("id"))
	for _, r := range rs {
		notes[r.I("passage_id")] = append(notes[r.I("passage_id")], r.S("body"))
	}
	for _, l := range ls {
		d.Lines = append(d.Lines, bitext.Line{ID: l.I("passage_id"), No: int(l.I("pos")), Para: int(l.I("para")), Kind: l.S("kind"), Source: l.S("source"), Target: l.S("body"), State: l.S("state"), Note: strings.Join(notes[l.I("passage_id")], " / ")})
	}
	return d, nil
}

func (s *service) export(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	d, err := s.doc(sh)
	if err != nil {
		return err
	}
	if c.F("only") == "approved" {
		for i := range d.Lines {
			if d.Lines[i].State != "approved" {
				d.Lines[i].Target, d.Lines[i].State = "", "empty"
			}
		}
	}
	name := strings.Trim(unsafeName.ReplaceAllString(d.Title, "-"), "-")
	if name = name[:min(len(name), 60)]; name == "" {
		name = "text-" + sh.S("text_id")
	}
	name += "-" + d.To
	switch c.F("as") {
	case "html":
		return download(c, name+".html", "text/html; charset=utf-8", d.HTML())
	case "txt":
		return download(c, name+".txt", "text/plain; charset=utf-8", d.Text())
	case "md":
		return download(c, name+".md", "text/markdown; charset=utf-8", d.Markdown())
	case "csv":
		return download(c, name+".csv", "text/csv; charset=utf-8", d.CSV())
	case "xliff":
		return download(c, name+".xlf", "application/xliff+xml", d.XLIFF())
	case "tmx":
		if d.Kind != "translation" {
			return fail("TMX holds translations. This column is something else.")
		}
		var ls []bitext.Line
		for _, l := range d.Lines {
			if l.State == "approved" || l.State == "edited" {
				ls = append(ls, l)
			}
		}
		return download(c, name+".tmx", "application/x-tmx+xml", bitext.TMX(d.From, d.To, ls, d.Made))
	}
	return fail("Choose html, txt, md, csv, xliff or tmx.")
}

// importXLIFF takes over the second column from a file that was exported here and edited elsewhere.
// A passage is taken only if its number and its source still fit; passages that a person changed after the export are kept unless asked.
func (s *service) importXLIFF(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	f, _, err := c.R.FormFile("file")
	if err != nil {
		return fail("Choose an XLIFF file of up to 5 MB.")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(b) > maxFile {
		return fail("The file is larger than 5 MB.")
	}
	var us []bitext.Unit
	if err := s.reading(c.R.Context(), func(x context.Context) (err error) { _, us, err = bitext.ReadXLIFF(x, b); return }); err != nil {
		return err
	}
	if l, ok := bitext.FindLang(us[0].To); ok && l.Code != sh.S("lang") {
		return fail("The file is in %s, this column in %s.", l.Name, bitext.LangName(sh.S("lang")))
	}
	ls, err := s.lines(sh.I("id"))
	if err != nil {
		return err
	}
	byID, bySource := map[string]Row{}, map[string][]Row{}
	for _, l := range ls {
		byID[l.S("passage_id")] = l
		bySource[l.S("hash")] = append(bySource[l.S("hash")], l)
	}
	over := c.F("over") == "1"
	taken, same, kept, lost := 0, 0, 0, 0
	used := map[int64]bool{}
	now := platform.Now()
	err = s.tx(func(x *sql.Tx) error {
		for _, u := range us {
			if u.Target == "" {
				continue
			}
			h := bitext.Hash(u.Source)
			l := byID[u.ID]
			if l == nil || l.S("hash") != h {
				l = nil
				for _, k := range bySource[h] {
					if !used[k.I("id")] {
						l = k
						break
					}
				}
			}
			switch {
			case l == nil || used[l.I("id")]:
				lost++
				continue
			case l.S("body") == u.Target:
				used[l.I("id")] = true
				same++
				continue
			case !over && (l.S("state") == "approved" || l.S("state") == "edited"):
				used[l.I("id")] = true
				kept++
				continue
			}
			used[l.I("id")] = true
			st := "edited"
			if u.State == "draft" {
				st = "draft"
			}
			r, err := x.Exec("UPDATE cells SET body=?, state=?, origin='import', source_hash=?, rev=rev+1, user_id=?, approver_id=0, updated_at=? WHERE id=? AND rev=?", u.Target, st, h, c.UID(), now, l.I("id"), l.I("rev"))
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				kept++
				continue
			}
			taken++
			if err := keep(x, l, u.Target, st, "import", c.UID(), now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	msg := []string{fmt.Sprintf("%d passages were taken over.", taken)}
	for _, m := range []struct {
		n    int
		text string
	}{{same, "%d were the same."}, {kept, "%d have a text by a person here and were kept."}, {lost, "%d fit no passage of this version."}} {
		if m.n > 0 {
			msg = append(msg, fmt.Sprintf(m.text, m.n))
		}
	}
	s.tell(sh, "sheet", Row{"id": sh["id"]})
	s.maybeReady(sh)
	return c.Go(fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id")), strings.Join(msg, " "))
}

func (s *service) workRoutes() {
	s.Member("GET /app/work", "viewer", func(c *ctx) error {
		d, err := s.todo(c)
		if err != nil {
			return err
		}
		d["Title"] = "My work"
		return c.Render("work", d)
	})
	s.Member("GET /app/marks", "viewer", func(c *ctx) error {
		where, args := "m.user_id=? AND m.workspace_id=? AND (t.private=0 OR t.user_id=?)", []any{c.UID(), c.WSID(), c.UID()}
		if slices.Contains(colours, c.F("colour")) {
			where += " AND m.colour=?"
			args = append(args, c.F("colour"))
		}
		rs, err := s.DB.All("SELECT m.*, p.pos, p.body, p.gone, t.id AS text_id, t.title, t.lang FROM marks m JOIN passages p ON p.id=m.passage_id JOIN texts t ON t.id=p.text_id WHERE "+where+" ORDER BY m.id DESC LIMIT 300", args...)
		if err != nil {
			return err
		}
		return c.Render("marks", Row{"Title": "My marks", "Rows": rs, "Colours": colours, "Colour": c.F("colour")})
	})
	s.Member("GET /app/find", "viewer", func(c *ctx) error {
		q := c.F("q")
		var rs []Row
		if len([]rune(q)) >= 2 {
			var err error
			rs, err = s.DB.All(`SELECT c.id, c.body, c.state, p.pos, p.body AS source, t.id AS text_id, t.title, t.lang AS source_lang, s.id AS sheet_id, s.title AS sheet_title, s.lang FROM cells c JOIN passages p ON p.id=c.passage_id AND p.gone=0 JOIN sheets s ON s.id=c.sheet_id JOIN texts t ON t.id=s.text_id
WHERE c.workspace_id=? AND (t.private=0 OR t.user_id=?) AND (instr(fold(p.body),fold(?))>0 OR instr(fold(c.body),fold(?))>0) ORDER BY t.updated_at DESC, p.pos, s.id LIMIT 101`, c.WSID(), c.UID(), q, q)
			if err != nil {
				return err
			}
		}
		more := len(rs) > 100
		return c.Render("find", Row{"Title": "Find", "Q": q, "Rows": rs[:min(len(rs), 100)], "More": more})
	})
}

// todo collects what waits for a person.
func (s *service) todo(c *ctx) (Row, error) {
	mine, err := s.DB.All(`SELECT s.id, s.title, s.due, t.id AS text_id, t.title AS text_title, COUNT(*) AS n, SUM(c.state IN ('empty','draft') OR c.source_hash<>p.hash) AS open FROM cells c JOIN passages p ON p.id=c.passage_id AND p.gone=0 JOIN sheets s ON s.id=c.sheet_id JOIN texts t ON t.id=s.text_id
WHERE c.workspace_id=? AND c.assignee_id=? AND (t.private=0 OR t.user_id=?) GROUP BY s.id HAVING open>0 ORDER BY s.due='', s.due, s.id`, c.WSID(), c.UID(), c.UID())
	if err != nil {
		return nil, err
	}
	review, err := s.DB.All(`SELECT s.id, s.title, s.due, t.id AS text_id, t.title AS text_title, SUM(c.state='edited') AS open, COUNT(*) AS n FROM sheets s JOIN texts t ON t.id=s.text_id JOIN cells c ON c.sheet_id=s.id JOIN passages p ON p.id=c.passage_id AND p.gone=0
WHERE s.workspace_id=? AND s.reviewer_id=? AND (t.private=0 OR t.user_id=?) GROUP BY s.id HAVING open>0 ORDER BY s.due='', s.due, s.id`, c.WSID(), c.UID(), c.UID())
	if err != nil {
		return nil, err
	}
	talk, err := s.DB.All(`SELECT r.body, r.created_at, u.name AS who, p.pos, t.title AS text_title, c.id AS cell_id FROM remarks r JOIN passages p ON p.id=r.passage_id AND p.gone=0 JOIN texts t ON t.id=p.text_id JOIN cells c ON c.sheet_id=r.sheet_id AND c.passage_id=r.passage_id LEFT JOIN users u ON u.id=r.user_id
WHERE r.workspace_id=? AND r.done=0 AND r.user_id<>? AND (t.user_id=? OR t.private=0 AND (c.user_id=? OR c.assignee_id=?)) ORDER BY r.id DESC LIMIT 20`, c.WSID(), c.UID(), c.UID(), c.UID(), c.UID())
	if err != nil {
		return nil, err
	}
	return Row{"Mine": mine, "Review": review, "Talk": talk, "Today": time.Now().UTC().Format("2006-01-02")}, nil
}

func (s *service) dashboard(c *ctx) (string, Row, error) {
	d, err := s.todo(c)
	if err != nil {
		return "", nil, err
	}
	ts, err := s.DB.All("SELECT t.*, u.name AS who, (SELECT COUNT(*) FROM passages p WHERE p.text_id=t.id AND p.gone=0) AS n FROM texts t LEFT JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? AND (t.private=0 OR t.user_id=?) ORDER BY t.updated_at DESC, t.id DESC LIMIT 5", c.WSID(), c.UID())
	if err != nil {
		return "", nil, err
	}
	if err := s.withSheets(ts); err != nil {
		return "", nil, err
	}
	if len(ts) > 0 { // the newest text opens the page with its first lines
		if sh := ts[0]["Sheets"].([]Row); len(sh) > 0 {
			ls, err := s.lines(sh[0].I("id"))
			if err != nil {
				return "", nil, err
			}
			d["Lines"], d["Sheet"], d["Text"] = ls[:min(len(ls), 4)], sh[0], ts[0]
		}
	}
	d["Title"], d["Texts"] = "Overview", ts
	d["Approved"] = s.DB.Int("SELECT COUNT(*) FROM memory WHERE workspace_id=?", c.WSID())
	d["Used"], d["Limit"] = s.Used(c.WSID(), "texts"), s.PlanOf(c.WS).Limits["texts"]
	return "dash", d, nil
}

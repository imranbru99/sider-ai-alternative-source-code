package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/agent"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

const (
	maxFile = 5 << 20
	maxPage = 3 << 20
)

type incoming struct {
	title, lang, origin, address string
	page                         bitext.Page
	units                        []bitext.Unit // from XLIFF: passages are cut already
}

func (s *service) textRoutes() {
	s.Member("GET /app/texts/export.csv", "viewer", func(c *ctx) error {
		rs, err := s.DB.All(`SELECT t.id, t.title, t.lang, t.origin, t.version, t.created_at, s.title AS sheet_title, s.lang AS target, s.due, u.name AS who, COUNT(p.id) AS total, COALESCE(SUM(c.state='approved' AND p.id IS NOT NULL),0) AS approved
FROM texts t JOIN sheets s ON s.text_id=t.id LEFT JOIN cells c ON c.sheet_id=s.id LEFT JOIN passages p ON p.id=c.passage_id AND p.gone=0 LEFT JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? AND (t.private=0 OR t.user_id=?) GROUP BY s.id ORDER BY t.id, s.id`, c.WSID(), c.UID())
		if err != nil {
			return err
		}
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write([]string{"id", "title", "language", "origin", "version", "brought_in_by", "created_at", "column", "column_language", "due", "passages", "approved"})
		for _, r := range rs {
			_ = w.Write([]string{r.S("id"), bitext.CSVSafe(r.S("title")), r.S("lang"), r.S("origin"), r.S("version"), bitext.CSVSafe(r.S("who")), time.Unix(r.I("created_at"), 0).UTC().Format(time.RFC3339), bitext.CSVSafe(r.S("sheet_title")), r.S("target"), r.S("due"), r.S("total"), r.S("approved")})
		}
		w.Flush()
		return download(c, "texts.csv", "text/csv; charset=utf-8", b.Bytes())
	})
	s.Member("GET /app/texts", "viewer", s.listTexts)
	s.Member("GET /app/texts/new", "editor", func(c *ctx) error {
		return c.Render("text_new", Row{"Title": "Bring in a text", "Langs": bitext.Langs, "Private": c.F("private") == "1"})
	})
	s.Member("POST /app/texts", "editor", func(c *ctx) error {
		in, err := s.incoming(c, c.F("from"))
		if err != nil {
			return err
		}
		id, err := s.addText(c, in, Row{"title": c.F("title"), "lang": c.F("lang"), "kind": c.F("kind"), "target": c.F("target"), "private": c.F("private") == "1", "paragraphs": c.F("cut") == "paragraphs", "due": c.F("due")})
		if err != nil {
			return err
		}
		return c.Go("/app/texts/"+Row{"id": id}.S("id"), "The text is ready.")
	})
	s.Member("POST /app/texts/{id}", "editor", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		title, private := bitext.Clean(c.F("title")), 0
		if title == "" || len([]rune(title)) > 200 {
			return fail("Give the text a title of up to 200 characters.")
		}
		if c.F("private") == "1" {
			private = 1
		}
		if int64(private) != t.I("private") && t.I("user_id") != c.UID() {
			return fail("Only the person who brought the text in can make it private or shared.")
		}
		if _, err := s.DB.Run("UPDATE texts SET title=?, private=?, updated_at=? WHERE id=?", title, private, platform.Now(), t.I("id")); err != nil {
			return err
		}
		if private == 1 {
			// what the others were given to do ends here, and links stay only with the owner
			if _, err := s.DB.Run("UPDATE cells SET assignee_id=0 WHERE assignee_id NOT IN (0,?) AND sheet_id IN (SELECT id FROM sheets WHERE text_id=?)", c.UID(), t.I("id")); err != nil {
				return err
			}
			if _, err := s.DB.Run("UPDATE sheets SET reviewer_id=0, second=0 WHERE text_id=? AND reviewer_id<>?", t.I("id"), c.UID()); err != nil {
				return err
			}
			if _, err := s.DB.Run("DELETE FROM memory WHERE text_id=? AND workspace_id=?", t.I("id"), c.WSID()); err != nil {
				return err
			}
		}
		return c.Go("/app/texts/"+t.S("id"), "Saved.")
	})
	s.Member("POST /app/texts/{id}/delete", "editor", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		if t.I("user_id") != c.UID() && !c.Can("manager") {
			return fail("Only the person who brought the text in or a manager can delete it.")
		}
		if err := s.tx(func(x *sql.Tx) error {
			if c.F("memory") == "1" {
				if _, err := x.Exec("DELETE FROM memory WHERE text_id=? AND workspace_id=?", t.I("id"), c.WSID()); err != nil {
					return err
				}
			}
			_, err := x.Exec("DELETE FROM texts WHERE id=?", t.I("id"))
			return err
		}); err != nil {
			return err
		}
		if !t.B("private") {
			c.Audit("text.delete", t.S("title"))
		}
		return c.Go("/app/texts", "Deleted.")
	})
	s.Member("POST /app/texts/{id}/sheets", "editor", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		id, err := s.addSheet(c.WSID(), c.UID(), t.I("id"), c.F("kind"), c.F("target"), t.S("lang"), c.F("due"))
		if err != nil {
			return err
		}
		return c.Go("/app/texts/"+t.S("id")+"?sheet="+Row{"id": id}.S("id"), "The column was added.")
	})
}

func (s *service) listTexts(c *ctx) error {
	page := max(1, atoi(c.F("page")))
	where, args := "t.workspace_id=? AND (t.private=0 OR t.user_id=?)", []any{c.WSID(), c.UID()}
	if q := c.F("q"); q != "" {
		where += " AND instr(fold(t.title),fold(?))>0"
		args = append(args, q)
	}
	switch c.F("show") {
	case "mine":
		where += " AND t.user_id=?"
		args = append(args, c.UID())
	case "private":
		where += " AND t.private=1"
	}
	total := s.DB.Int("SELECT COUNT(*) FROM texts t WHERE "+where, args...)
	ts, err := s.DB.All("SELECT t.*, u.name AS who, (SELECT COUNT(*) FROM passages p WHERE p.text_id=t.id AND p.gone=0) AS n FROM texts t LEFT JOIN users u ON u.id=t.user_id WHERE "+where+" ORDER BY t.updated_at DESC, t.id DESC LIMIT 20 OFFSET ?", append(args, (page-1)*20)...)
	if err != nil {
		return err
	}
	if err := s.withSheets(ts); err != nil {
		return err
	}
	return c.Render("texts", Row{"Title": "Texts", "Texts": ts, "Q": c.F("q"), "Show": c.F("show"), "Total": total, "Page": page, "Prev": page - 1, "Next": page + 1, "More": total > page*20})
}

// withSheets adds the columns and their progress to texts.
func (s *service) withSheets(ts []Row) error {
	for _, t := range ts {
		sh, err := s.sheetsOf(t.I("id"))
		if err != nil {
			return err
		}
		t["Sheets"] = sh
	}
	return nil
}

func (s *service) sheetsOf(text int64) ([]Row, error) {
	return s.DB.All(`SELECT s.*, COUNT(p.id) AS total, COALESCE(SUM(c.state='approved' AND p.id IS NOT NULL),0) AS approved, COALESCE(SUM(c.state='edited' AND p.id IS NOT NULL),0) AS edited, COALESCE(SUM(c.state='draft' AND p.id IS NOT NULL),0) AS draft, COALESCE(SUM(c.state='empty' AND p.id IS NOT NULL),0) AS empty,
COALESCE(SUM(c.body<>'' AND c.source_hash<>p.hash),0) AS stale FROM sheets s LEFT JOIN cells c ON c.sheet_id=s.id LEFT JOIN passages p ON p.id=c.passage_id AND p.gone=0 WHERE s.text_id=? GROUP BY s.id ORDER BY s.id`, text)
}

// incoming reads a text from the request: pasted, from a file or from a web address.
func (s *service) incoming(c *ctx, from string) (*incoming, error) {
	in := &incoming{lang: c.F("lang"), origin: from}
	switch from {
	case "file":
		f, h, err := c.R.FormFile("file")
		if err != nil {
			return nil, fail("Choose a file of up to 5 MB.")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
		if err != nil || len(b) > maxFile {
			return nil, fail("The file is larger than 5 MB.")
		}
		name := bitext.Clean(h.Filename)
		in.address = platform.Trunc(200, name)
		if low := strings.ToLower(name); strings.HasSuffix(low, ".xlf") || strings.HasSuffix(low, ".xliff") {
			in.origin = "xliff"
			var title string
			if err := s.reading(c.R.Context(), func(x context.Context) (err error) {
				title, in.units, err = bitext.ReadXLIFF(x, b)
				return
			}); err != nil {
				return nil, err
			}
			in.title = title
			if l, ok := bitext.FindLang(in.units[0].From); ok {
				in.lang = l.Code
			}
			return in, nil
		}
		if err := s.reading(c.R.Context(), func(x context.Context) (err error) { in.page, err = bitext.File(x, name, b); return }); err != nil {
			return nil, err
		}
		in.title = in.page.Title
		if in.title == "" {
			in.title = strings.TrimSpace(strings.TrimSuffix(name, name[max(0, strings.LastIndex(name, ".")):]))
		}
	case "url":
		pg, addr, err := s.fetch(c, c.F("url"))
		if err != nil {
			return nil, err
		}
		in.page, in.address, in.title = pg, addr, pg.Title
	default:
		in.origin = "paste"
		body := c.R.FormValue("text")
		switch c.F("format") {
		case "markdown":
			in.page.Blocks = bitext.Markdown(body)
		case "html":
			in.page = bitext.HTML(body)
			in.title = in.page.Title
		default:
			in.page.Blocks = bitext.Plain(body)
		}
	}
	if in.lang == "" {
		in.lang = in.page.Lang
	}
	return in, nil
}

// reading limits how many files are read at once and for how long.
func (s *service) reading(c context.Context, fn func(context.Context) error) error {
	x, cancel := context.WithTimeout(c, 15*time.Second)
	defer cancel()
	select {
	case s.read <- struct{}{}:
		defer func() { <-s.read }()
	case <-x.Done():
		return fail("The server is busy reading other files. Try again in a moment.")
	}
	err := fn(x)
	var p bitext.Problem
	if errors.As(err, &p) {
		return fail("%s", p.Error())
	}
	return err
}

var (
	notFree = regexp.MustCompile(`"isAccessibleForFree"\s*:\s*"?(?i:false)`)
	signIn  = regexp.MustCompile(`(?i)<input[^>]{0,300}type\s*=\s*["']?password`)
	charset = regexp.MustCompile(`(?i)<meta[^>]{0,200}charset\s*=\s*["']?([a-z0-9_-]{2,20})`)
)

// fetch reads one public page. Private addresses are blocked for every connection, also after a redirect.
func (s *service) fetch(c *ctx, address string) (bitext.Page, string, error) {
	none := bitext.Page{}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || len(address) > 2000 {
		return none, "", fail("Enter a full address that starts with http:// or https://.")
	}
	if u.User != nil {
		return none, "", fail("Addresses with a user name or password are not accepted.")
	}
	if !s.Allow("fetch:"+c.WS.S("id"), 30, time.Hour) {
		return none, "", fail("Your workspace fetched 30 pages within an hour. Wait a little.")
	}
	x, cancel := context.WithTimeout(c.R.Context(), 25*time.Second)
	defer cancel()
	rq, err := http.NewRequestWithContext(x, "GET", u.String(), nil)
	if err != nil {
		return none, "", fail("This address cannot be read.")
	}
	rq.Header.Set("User-Agent", "Loanword (one page, asked for by a reader)")
	rq.Header.Set("Accept", "text/html, text/plain, text/markdown, application/pdf, application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	cl := agent.Client(s.Cfg.AllowPrivateNet, 25*time.Second)
	cl.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || r.URL.Scheme != "http" && r.URL.Scheme != "https" || r.URL.User != nil {
			return errors.New("redirect refused")
		}
		return nil
	}
	rs, err := cl.Do(rq)
	if err != nil {
		if strings.Contains(err.Error(), "private and local addresses") {
			return none, "", fail("Private and local addresses are blocked on this server.")
		}
		return none, "", fail("The page could not be reached. Check the address.")
	}
	defer rs.Body.Close()
	switch {
	case rs.StatusCode == 401 || rs.StatusCode == 402 || rs.StatusCode == 403 || rs.StatusCode == 407 || rs.StatusCode == 451:
		return none, "", fail("The site does not give this page to guests (answer %d). Loanword does not go around sign-ins or paywalls. If you may use the text, paste it.", rs.StatusCode)
	case rs.StatusCode != 200:
		return none, "", fail("The site answered with %d instead of a page.", rs.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(rs.Body, maxPage+1))
	if err != nil {
		return none, "", fail("The page stopped before its end. Try again.")
	}
	if len(b) > maxPage {
		return none, "", fail("The page is larger than 3 MB.")
	}
	ct, parms, _ := mime.ParseMediaType(rs.Header.Get("Content-Type"))
	final := *rs.Request.URL
	final.Fragment = ""
	name := "page"
	switch {
	case ct == "text/html" || ct == "application/xhtml+xml" || ct == "" && strings.HasPrefix(strings.TrimSpace(string(b[:min(len(b), 100)])), "<"):
		cs := parms["charset"]
		if m := charset.FindSubmatch(b[:min(len(b), 4096)]); cs == "" && m != nil {
			cs = string(m[1])
		}
		src, note, err := bitext.Decode(b, cs)
		if err != nil {
			return none, "", fail("%s", err.Error())
		}
		if notFree.MatchString(src) {
			return none, "", fail("This page says that it is not free to read. Loanword does not go around paywalls. If you may use the text, paste it.")
		}
		var pg bitext.Page
		if err := s.reading(x, func(context.Context) error { pg = bitext.HTML(src); return nil }); err != nil {
			return none, "", err
		}
		n := 0
		for _, bl := range pg.Blocks {
			n += len([]rune(bl.Text))
		}
		if signIn.MatchString(src) && n < 1500 {
			return none, "", fail("This page asks for a sign-in. Loanword does not sign in anywhere. If you may use the text, paste it.")
		}
		if n == 0 {
			return none, "", fail("No text was found on this page. It may be built by scripts, which are not run here. Paste the text instead.")
		}
		if note != "" {
			pg.Notes = append(pg.Notes, note)
		}
		return pg, final.String(), nil
	case ct == "text/markdown":
		name = "page.md"
	case strings.HasPrefix(ct, "text/plain"):
		name = "page.txt"
	case ct == "application/pdf":
		name = "page.pdf"
	case strings.Contains(ct, "wordprocessingml"):
		name = "page.docx"
	default:
		return none, "", fail("The address does not lead to a text.")
	}
	var pg bitext.Page
	err = s.reading(x, func(y context.Context) (err error) { pg, err = bitext.File(y, name, b); return })
	return pg, final.String(), err
}

// cut makes passages and checks the limits.
func (in *incoming) cut(lang string, paragraphs bool) ([]bitext.Passage, error) {
	var ps []bitext.Passage
	if in.units != nil {
		para := 0
		for _, u := range in.units {
			k := u.Kind
			switch k {
			case "h1", "h2", "h3", "li", "quote":
			default:
				k = "p"
			}
			if u.Para == 0 {
				para++
			} else {
				para = u.Para
			}
			ps = append(ps, bitext.Passage{Kind: k, Para: para, Text: u.Source})
		}
	} else {
		ps = bitext.Cut(in.page.Blocks, lang, !paragraphs)
	}
	n := 0
	for _, p := range ps {
		n += len([]rune(p.Text))
	}
	switch {
	case len(ps) == 0:
		return nil, fail("There is no text to bring in.")
	case n > bitext.MaxText:
		return nil, fail("The text has more than %s characters. Split it into parts.", platform.Big(bitext.MaxText))
	case len(ps) > bitext.MaxPassages:
		return nil, fail("The text has more than %s passages. Split it into parts.", platform.Big(bitext.MaxPassages))
	}
	return ps, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func checkDue(v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return fail("Write the date as year-month-day.")
	}
	return nil
}

func (s *service) addText(c *ctx, in *incoming, o Row) (int64, error) {
	l, ok := bitext.FindLang(in.lang)
	if !ok {
		return 0, fail("Choose the language of the text.")
	}
	private, _ := o["private"].(bool)
	paragraphs, _ := o["paragraphs"].(bool)
	ps, err := in.cut(l.Code, paragraphs)
	if err != nil {
		return 0, err
	}
	kind, target := o.S("kind"), o.S("target")
	if in.units != nil {
		kind = "translation"
		if t, ok := bitext.FindLang(in.units[0].To); ok {
			target = t.Code
		}
	}
	tl, err := checkColumn(kind, target, l.Code)
	if err != nil {
		return 0, err
	}
	if err := checkDue(o.S("due")); err != nil {
		return 0, err
	}
	title := bitext.Clean(o.S("title"))
	if title == "" {
		title = in.title
	}
	if title == "" {
		title = ps[0].Text
	}
	title = platform.Trunc(150, title)
	if err := s.Spend(c.WSID(), "texts", 1); err != nil {
		return 0, err
	}
	id, _, err := s.createText(c.WSID(), c.UID(), in, ps, Row{"title": title, "lang": l.Code, "private": b2i(private), "sentences": b2i(!paragraphs), "kind": kind, "target": tl, "due": o.S("due")}, platform.Now())
	if err != nil {
		s.Meter(c.WSID(), "texts", -1)
		return 0, err
	}
	return id, nil
}

// createText stores a text with its passages and its first column.
func (s *service) createText(ws, uid int64, in *incoming, ps []bitext.Passage, o Row, now int64) (id, sh int64, err error) {
	err = s.tx(func(x *sql.Tx) error {
		r, err := x.Exec("INSERT INTO texts(workspace_id,user_id,title,lang,private,sentences,origin,address,notes,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)", ws, uid, o["title"], o["lang"], o["private"], o["sentences"], in.origin, in.address, strings.Join(in.page.Notes, "\n"), now, now)
		if err != nil {
			return err
		}
		id, _ = r.LastInsertId()
		if _, err := x.Exec("INSERT INTO revisions(workspace_id,text_id,n,state,user_id,added,created_at) VALUES(?,?,1,'applied',?,?,?)", ws, id, uid, len(ps), now); err != nil {
			return err
		}
		for i, p := range ps {
			if _, err := x.Exec("INSERT INTO passages(workspace_id,text_id,pos,para,kind,body,hash) VALUES(?,?,?,?,?,?,?)", ws, id, i+1, p.Para, p.Kind, p.Text, bitext.Hash(p.Text)); err != nil {
				return err
			}
		}
		sh, err = insertSheet(x, ws, uid, id, o.S("kind"), o.S("target"), o.S("due"), now)
		if err != nil || in.units == nil {
			return err
		}
		for i, u := range in.units {
			if u.Target == "" {
				continue
			}
			st := u.State
			if st == "approved" {
				st = "edited" // approval is given here, by a person
			}
			if _, err := x.Exec("UPDATE cells SET body=?, state=?, origin='import', source_hash=?, rev=1, user_id=?, updated_at=? WHERE sheet_id=? AND passage_id=(SELECT id FROM passages WHERE text_id=? AND pos=?)", u.Target, st, bitext.Hash(u.Source), uid, now, sh, id, i+1); err != nil {
				return err
			}
		}
		return nil
	})
	return id, sh, err
}

func checkColumn(kind, target, source string) (string, error) {
	if kindNames[kind] == "" {
		return "", fail("Choose what the second column holds.")
	}
	if target == "" && kind != "translation" {
		return source, nil
	}
	t, ok := bitext.FindLang(target)
	if !ok {
		return "", fail("Choose the language of the second column.")
	}
	if kind == "translation" && t.Code == source {
		return "", fail("The translation needs another language than the text. For the same language choose a plain version, an explanation or own words.")
	}
	return t.Code, nil
}

func insertSheet(x *sql.Tx, ws, uid, text int64, kind, lang, due string, now int64) (int64, error) {
	r, err := x.Exec("INSERT INTO sheets(workspace_id,text_id,kind,lang,title,due,user_id,created_at) VALUES(?,?,?,?,?,?,?,?)", ws, text, kind, lang, columnTitle(kind, lang), due, uid, now)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	_, err = x.Exec("INSERT INTO cells(workspace_id,sheet_id,passage_id) SELECT ?,?,id FROM passages WHERE text_id=?", ws, id, text)
	return id, err
}

func (s *service) addSheet(ws, uid, text int64, kind, target, source, due string) (int64, error) {
	l, err := checkColumn(kind, target, source)
	if err != nil {
		return 0, err
	}
	if err := checkDue(due); err != nil {
		return 0, err
	}
	if s.DB.Int("SELECT COUNT(*) FROM sheets WHERE text_id=?", text) >= 20 {
		return 0, fail("A text can have up to 20 columns.")
	}
	var id int64
	err = s.tx(func(x *sql.Tx) error {
		var err error
		id, err = insertSheet(x, ws, uid, text, kind, l, due, platform.Now())
		return err
	})
	return id, err
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

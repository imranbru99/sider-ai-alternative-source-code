package app

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

func decode(c *ctx, v any) error {
	if err := json.NewDecoder(c.R.Body).Decode(v); err != nil {
		return fail("Send a JSON object.")
	}
	return nil
}

func apiSheet(r Row) Row {
	return Row{"id": r["id"], "text_id": r["text_id"], "kind": r["kind"], "language": r["lang"], "title": r["title"], "due": r["due"]}
}

func apiLine(l Row) Row {
	out := Row{"id": l["id"], "number": l["pos"], "paragraph": l["para"], "kind": l["kind"], "source": l["source"], "text": l["body"], "state": l["state"], "revision": l["rev"], "source_changed": l.S("body") != "" && l.S("source_hash") != l.S("hash")}
	if f, ok := l["Findings"].([]bitext.Finding); ok {
		if f == nil {
			f = []bitext.Finding{}
		}
		out["findings"] = f
	}
	return out
}

func (s *service) apiRoutes() {
	s.API("GET /api/v1/texts", "viewer", func(c *ctx) error {
		page := max(1, atoi(c.F("page")))
		rs, err := s.DB.All("SELECT id, title, lang AS language, origin, version, created_at, updated_at FROM texts WHERE workspace_id=? AND private=0 ORDER BY id DESC LIMIT 50 OFFSET ?", c.WSID(), (page-1)*50)
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"data": rs, "page": page, "total": s.DB.Int("SELECT COUNT(*) FROM texts WHERE workspace_id=? AND private=0", c.WSID())})
	})
	s.API("GET /api/v1/texts/{id}", "viewer", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		return s.apiText(c, 200, t)
	})
	s.API("POST /api/v1/texts", "editor", func(c *ctx) error {
		var in struct {
			Title, Language, Text, Format, Kind, Target, Cut, Due string
		}
		if err := decode(c, &in); err != nil {
			return err
		}
		x := &incoming{lang: in.Language, origin: "api"}
		switch in.Format {
		case "", "text":
			x.page.Blocks = bitext.Plain(in.Text)
		case "markdown":
			x.page.Blocks = bitext.Markdown(in.Text)
		case "html":
			x.page = bitext.HTML(in.Text)
			x.title = x.page.Title
		default:
			return fail("format is text, markdown or html.")
		}
		if in.Kind == "" {
			in.Kind = "translation"
		}
		id, err := s.addText(c, x, Row{"title": in.Title, "kind": in.Kind, "target": in.Target, "paragraphs": in.Cut == "paragraphs", "due": in.Due})
		if err != nil {
			return err
		}
		t, err := s.text(c, id)
		if err != nil {
			return err
		}
		return s.apiText(c, 201, t)
	})
	s.API("GET /api/v1/sheets/{id}", "viewer", func(c *ctx) error {
		sh, err := s.sheet(c, c.ID("id"))
		if err != nil {
			return err
		}
		ls, err := s.lines(sh.I("id"))
		if err != nil {
			return err
		}
		s.report(sh, ls)
		out := []Row{}
		for _, l := range ls {
			if st := c.F("state"); st == "" || st == l.S("state") {
				out = append(out, apiLine(l))
			}
		}
		r := apiSheet(sh)
		r["progress"], r["passages"] = s.progress(sh.I("id")), out
		return c.JSON(200, r)
	})
	s.API("GET /api/v1/sheets/{id}/export", "viewer", func(c *ctx) error { return s.export(c) })
	s.API("PATCH /api/v1/cells/{id}", "editor", func(c *ctx) error {
		cell, sh, err := s.cell(c, c.ID("id"))
		if err != nil {
			return err
		}
		var in struct {
			Text     *string
			Revision *int64
		}
		if err := decode(c, &in); err != nil {
			return err
		}
		if in.Text == nil || in.Revision == nil {
			return fail("Send text and the revision you read.")
		}
		err = s.save(sh, cell, c.UID(), *in.Text, *in.Revision, "", "api")
		var cl clash
		if errors.As(err, &cl) {
			s.report(sh, []Row{cl.cell})
			return c.JSON(409, Row{"error": "this passage was changed by somebody else", "current": apiLine(cl.cell)})
		}
		if err != nil {
			return err
		}
		if cell, _, err = s.cell(c, cell.I("id")); err != nil {
			return err
		}
		s.report(sh, []Row{cell})
		return c.JSON(200, apiLine(cell))
	})
	s.API("GET /api/v1/memory", "viewer", func(c *ctx) error {
		from, ok1 := bitext.FindLang(c.F("from"))
		to, ok2 := bitext.FindLang(c.F("to"))
		if !ok1 || !ok2 || c.F("text") == "" {
			return fail("Send from, to and text.")
		}
		m, err := s.memory(c.WSID(), from.Code, to.Code)
		if err != nil {
			return err
		}
		out := []Row{}
		for _, h := range m.Find(bitext.Clean(c.F("text")), 60, 5) {
			out = append(out, Row{"source": h.Source, "target": h.Target, "likeness": h.Score})
		}
		return c.JSON(200, Row{"data": out})
	})
	s.API("POST /api/v1/checks", "viewer", func(c *ctx) error {
		var in struct{ Source, Text, From, To, Kind string }
		if err := decode(c, &in); err != nil {
			return err
		}
		from, ok1 := bitext.FindLang(in.From)
		to, ok2 := bitext.FindLang(in.To)
		if !ok1 || !ok2 {
			return fail("Send from and to as language codes.")
		}
		if in.Kind == "" {
			in.Kind = "translation"
		}
		if kindNames[in.Kind] == "" || len(in.Source)+len(in.Text) > 100_000 {
			return fail("Send one passage and a known kind.")
		}
		f := bitext.Check(bitext.Pair{Source: bitext.Clean(in.Source), Target: tidy(in.Text), From: from.Code, To: to.Code, Kind: in.Kind, Terms: s.terms(c.WSID(), from.Code, to.Code)})
		if f == nil {
			f = []bitext.Finding{}
		}
		return c.JSON(200, Row{"findings": f})
	})
	s.API("POST /api/v1/sheets/{id}/draft", "editor", func(c *ctx) error {
		sh, err := s.sheet(c, c.ID("id"))
		if err != nil {
			return err
		}
		id, err := s.startRun(c.WS, sh, c.UID(), "")
		if err != nil {
			return err
		}
		return c.JSON(202, Row{"run": id})
	})
	s.API("GET /api/v1/jobs/{id}", "viewer", func(c *ctx) error {
		r, _, err := s.run(c)
		if err != nil {
			return platform.ErrNotFound
		}
		return c.JSON(200, Row{"id": r["id"], "sheet_id": r["sheet_id"], "state": r["state"], "message": r["message"], "total": r["total"], "done": r["done"], "from_memory": r["remembered"], "failed": r["failed"], "skipped": r["skipped"], "waiting": r["waiting"], "unsure": r["unsure"], "updated_at": time.Unix(r.I("updated_at"), 0).UTC().Format(time.RFC3339)})
	})
}

func (s *service) apiText(c *ctx, code int, t Row) error {
	sh, err := s.sheetsOf(t.I("id"))
	if err != nil {
		return err
	}
	ps, err := s.DB.All("SELECT id, pos AS number, para AS paragraph, kind, body AS text FROM passages WHERE text_id=? AND gone=0 ORDER BY pos", t.I("id"))
	if err != nil {
		return err
	}
	out := []Row{}
	for _, r := range sh {
		x := apiSheet(r)
		x["progress"] = Row{"total": r["total"], "empty": r["empty"], "draft": r["draft"], "edited": r["edited"], "approved": r["approved"]}
		out = append(out, x)
	}
	return c.JSON(code, Row{"id": t["id"], "title": t["title"], "language": t["lang"], "version": t["version"], "origin": t["origin"], "columns": out, "passages": ps})
}

package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

const maxMemory = 50_000 // pairs per language pair that are searched, newest first

func (s *service) memoryRoutes() {
	s.Member("GET /app/memory", "viewer", func(c *ctx) error {
		page := max(1, atoi(c.F("page")))
		where, args := s.memoryWhere(c)
		total := s.DB.Int("SELECT COUNT(*) FROM memory m WHERE "+where, args...)
		rs, err := s.DB.All("SELECT m.*, u.name AS who, t.title AS text_title FROM memory m LEFT JOIN users u ON u.id=m.user_id LEFT JOIN texts t ON t.id=m.text_id WHERE "+where+" ORDER BY m.id DESC LIMIT 30 OFFSET ?", append(args, (page-1)*30)...)
		if err != nil {
			return err
		}
		pairs, _ := s.DB.All("SELECT lang, target_lang, COUNT(*) AS n FROM memory WHERE workspace_id=? GROUP BY lang, target_lang ORDER BY n DESC", c.WSID())
		return c.Render("memory", Row{"Title": "Memory", "Rows": rs, "Pairs": pairs, "Q": c.F("q"), "Pair": c.F("pair"), "Total": total, "Page": page, "Prev": page - 1, "Next": page + 1, "More": total > page*30})
	})
	s.Member("GET /app/memory/export.tmx", "viewer", func(c *ctx) error {
		from, to := splitPair(c.F("pair"))
		if from == "" {
			return fail("Choose a pair of languages first.")
		}
		rs, err := s.DB.All("SELECT source, target FROM memory WHERE workspace_id=? AND lang=? AND target_lang=? ORDER BY id", c.WSID(), from, to)
		if err != nil {
			return err
		}
		ls := make([]bitext.Line, 0, len(rs))
		for _, r := range rs {
			ls = append(ls, bitext.Line{Source: r.S("source"), Target: r.S("target")})
		}
		return download(c, "memory-"+from+"-"+to+".tmx", "application/x-tmx+xml", bitext.TMX(from, to, ls, time.Now()))
	})
	s.Member("POST /app/memory/import", "editor", func(c *ctx) error {
		f, _, err := c.R.FormFile("file")
		if err != nil {
			return fail("Choose a TMX file of up to 5 MB.")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
		if err != nil || len(b) > maxFile {
			return fail("The file is larger than 5 MB.")
		}
		var us []bitext.Unit
		if err := s.reading(c.R.Context(), func(x context.Context) (err error) { us, err = bitext.ReadTMX(x, b); return }); err != nil {
			return err
		}
		added, other := 0, 0
		err = s.tx(func(x *sql.Tx) error {
			for _, u := range us {
				from, ok1 := bitext.FindLang(u.From)
				to, ok2 := bitext.FindLang(u.To)
				if !ok1 || !ok2 || from.Code == to.Code || len([]rune(u.Target)) > maxCell || len([]rune(u.Source)) > maxCell {
					other++
					continue
				}
				r, err := x.Exec("INSERT INTO memory(workspace_id,lang,target_lang,source,target,hash,target_hash,user_id,origin,created_at) VALUES(?,?,?,?,?,?,?,?,'import',?) ON CONFLICT DO NOTHING", c.WSID(), from.Code, to.Code, u.Source, u.Target, bitext.Hash(u.Source), bitext.Hash(u.Target), c.UID(), platform.Now())
				if err != nil {
					return err
				}
				if n, _ := r.RowsAffected(); n > 0 {
					added++
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		msg := fmt.Sprintf("%d pairs were added.", added)
		if same := len(us) - added - other; same > 0 {
			msg += fmt.Sprintf(" %d were known already.", same)
		}
		if other > 0 {
			msg += fmt.Sprintf(" %d have a language that is not supported.", other)
		}
		c.Audit("memory.import", fmt.Sprint(added))
		return c.Go("/app/memory", msg)
	})
	s.Member("POST /app/memory/{id}/delete", "editor", func(c *ctx) error {
		n, err := s.DB.Changed("DELETE FROM memory WHERE id=? AND workspace_id=?", c.ID("id"), c.WSID())
		if err != nil {
			return err
		}
		if n == 0 {
			return platform.ErrNotFound
		}
		return c.Go("/app/memory", "The pair is forgotten.")
	})
}

func splitPair(v string) (string, string) {
	for i := range v {
		if v[i] == '>' {
			a, ok1 := bitext.FindLang(v[:i])
			b, ok2 := bitext.FindLang(v[i+1:])
			if ok1 && ok2 {
				return a.Code, b.Code
			}
		}
	}
	return "", ""
}

func (s *service) memoryWhere(c *ctx) (string, []any) {
	where, args := "m.workspace_id=?", []any{c.WSID()}
	if from, to := splitPair(c.F("pair")); from != "" {
		where += " AND m.lang=? AND m.target_lang=?"
		args = append(args, from, to)
	}
	if q := c.F("q"); q != "" {
		where += " AND (instr(fold(m.source),fold(?))>0 OR instr(fold(m.target),fold(?))>0)"
		args = append(args, q, q)
	}
	return where, args
}

func (s *service) memory(ws int64, from, to string) (*bitext.Memory, error) {
	rs, err := s.DB.All("SELECT id, source, target FROM memory WHERE workspace_id=? AND lang=? AND target_lang=? ORDER BY id DESC LIMIT ?", ws, from, to, maxMemory)
	if err != nil {
		return nil, err
	}
	es := make([]bitext.Entry, len(rs))
	for i, r := range rs {
		es[len(rs)-1-i] = bitext.Entry{ID: r.I("id"), Source: r.S("source"), Target: r.S("target")}
	}
	return bitext.NewMemory(es), nil
}

// fillFromMemory writes remembered translations into empty passages with an equal source. They stay drafts.
func (s *service) fillFromMemory(c *ctx) error {
	sh, err := s.sheet(c, c.ID("id"))
	if err != nil {
		return err
	}
	if sh.S("kind") != "translation" {
		return fail("The memory holds translations. This column is something else.")
	}
	now := platform.Now()
	n, err := s.DB.Changed(`UPDATE cells SET state='draft', origin='memory', rev=rev+1, user_id=0, updated_at=?1,
source_hash=(SELECT hash FROM passages p WHERE p.id=cells.passage_id),
body=(SELECT m.target FROM memory m JOIN passages p ON p.id=cells.passage_id WHERE m.workspace_id=?2 AND m.lang=?3 AND m.target_lang=?4 AND m.hash=p.hash ORDER BY m.created_at DESC, m.id DESC LIMIT 1)
WHERE sheet_id=?5 AND state='empty' AND EXISTS(SELECT 1 FROM memory m JOIN passages p ON p.id=cells.passage_id AND p.gone=0 WHERE m.workspace_id=?2 AND m.lang=?3 AND m.target_lang=?4 AND m.hash=p.hash)`, now, c.WSID(), sh.S("source_lang"), sh.S("lang"), sh.I("id"))
	if err != nil {
		return err
	}
	s.tell(sh, "sheet", Row{"id": sh["id"]})
	to := fmt.Sprintf("/app/texts/%d?sheet=%d", sh.I("text_id"), sh.I("id"))
	if n == 0 {
		return c.Go(to, "The memory has no equal passage for the empty ones. Similar ones are offered when you open a passage.")
	}
	return c.Go(to+"&show=draft", fmt.Sprintf("%d passages were filled from the memory as drafts.", n))
}

func download(c *ctx, name, kind string, b []byte) error {
	h := c.W.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", fmt.Sprint(len(b)))
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(b)
	return err
}

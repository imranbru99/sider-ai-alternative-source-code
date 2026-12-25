package app

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

func (s *service) versionRoutes() {
	s.Member("GET /app/texts/{id}/versions", "viewer", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		vs, err := s.DB.All("SELECT r.id, r.n, r.state, r.note, r.same, r.changed, r.added, r.removed, r.created_at, u.name AS who FROM revisions r LEFT JOIN users u ON u.id=r.user_id WHERE r.text_id=? AND r.state='applied' ORDER BY r.n DESC", t.I("id"))
		if err != nil {
			return err
		}
		gone, err := s.DB.All("SELECT p.id, p.body, p.gone, (SELECT GROUP_CONCAT(c.body, char(10)) FROM cells c WHERE c.passage_id=p.id AND c.body<>'') AS kept FROM passages p WHERE p.text_id=? AND p.gone>0 ORDER BY p.gone DESC, p.pos LIMIT 200", t.I("id"))
		if err != nil {
			return err
		}
		return c.Render("versions", Row{"Title": "Versions: " + t.S("title"), "Text": t, "Versions": vs, "Gone": gone})
	})
	s.Member("POST /app/texts/{id}/versions", "editor", func(c *ctx) error {
		t, err := s.text(c, c.ID("id"))
		if err != nil {
			return err
		}
		if t.S("origin") == "url" && c.F("from") == "again" {
			c.R.Form.Set("url", t.S("address"))
		}
		from := c.F("from")
		if from == "again" {
			from = "url"
		}
		in, err := s.incoming(c, from)
		if err != nil {
			return err
		}
		if in.units != nil {
			return fail("Bring in the new source as text, not as an exchange file.")
		}
		ps, err := in.cut(t.S("lang"), !t.B("sentences"))
		if err != nil {
			return err
		}
		id, err := s.DB.Insert("revisions", Row{"workspace_id": c.WSID(), "text_id": t.I("id"), "n": t.I("version") + 1, "state": "pending", "note": platform.Trunc(200, bitext.Clean(c.F("note"))), "user_id": c.UID(), "payload": toJSON(ps), "created_at": platform.Now()})
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/versions/%d", id), "")
	})
	s.Member("GET /app/versions/{id}", "editor", func(c *ctx) error {
		v, t, err := s.pending(c)
		if err != nil {
			return err
		}
		old, ps, steps, err := s.compare(t, v)
		if err != nil {
			return err
		}
		type show struct {
			Kind     string
			Old, New int64
			Diff     []bitext.Piece
			Text     string
			Work     int64
		}
		var out []show
		n := map[string]int{}
		for _, st := range steps {
			n[st.Kind]++
			switch st.Kind {
			case "changed":
				out = append(out, show{"changed", old[st.Old].I("pos"), int64(st.New) + 1, bitext.Diff(old[st.Old].S("body"), ps[st.New].Text), "", old[st.Old].I("work")})
			case "gone":
				out = append(out, show{"gone", old[st.Old].I("pos"), 0, nil, old[st.Old].S("body"), old[st.Old].I("work")})
			case "new":
				out = append(out, show{"new", 0, int64(st.New) + 1, nil, ps[st.New].Text, 0})
			}
		}
		more := max(0, len(out)-300)
		return c.Render("version", Row{"Title": "New version: " + t.S("title"), "Text": t, "Version": v, "Steps": out[:min(len(out), 300)], "MoreSteps": more, "Same": n["same"], "Changed": n["changed"], "New": n["new"], "Gone": n["gone"], "Late": v.I("n") != t.I("version")+1})
	})
	s.Member("POST /app/versions/{id}/apply", "editor", func(c *ctx) error {
		v, t, err := s.pending(c)
		if err != nil {
			return err
		}
		if err := s.apply(t, v, c.UID()); err != nil {
			return err
		}
		if !t.B("private") {
			c.Audit("text.version", fmt.Sprintf("%s: %d", t.S("title"), v.I("n")))
		}
		return c.Go("/app/texts/"+t.S("id")+"?show=stale", "The new version is in place. Passages with a changed source are listed first.")
	})
	s.Member("POST /app/versions/{id}/drop", "editor", func(c *ctx) error {
		v, t, err := s.pending(c)
		if err != nil {
			return err
		}
		if _, err := s.DB.Run("DELETE FROM revisions WHERE id=? AND state='pending'", v.I("id")); err != nil {
			return err
		}
		return c.Go("/app/texts/"+t.S("id")+"/versions", "Nothing was changed.")
	})
}

func (s *service) pending(c *ctx) (v, t Row, err error) {
	v, err = s.DB.One("SELECT * FROM revisions WHERE id=? AND workspace_id=? AND state='pending'", c.ID("id"), c.WSID())
	if err != nil || v == nil {
		return nil, nil, platform.ErrNotFound
	}
	t, err = s.text(c, v.I("text_id"))
	return v, t, err
}

func (s *service) compare(t, v Row) ([]Row, []bitext.Passage, []bitext.Step, error) {
	var ps []bitext.Passage
	if err := json.Unmarshal([]byte(v.S("payload")), &ps); err != nil {
		return nil, nil, nil, err
	}
	old, err := s.DB.All("SELECT p.*, (SELECT COUNT(*) FROM cells c WHERE c.passage_id=p.id AND c.body<>'') AS work FROM passages p WHERE p.text_id=? AND p.gone=0 ORDER BY p.pos", t.I("id"))
	if err != nil {
		return nil, nil, nil, err
	}
	a, b := make([]string, len(old)), make([]string, len(ps))
	for i, r := range old {
		a[i] = r.S("body")
	}
	for i, p := range ps {
		b[i] = p.Text
	}
	return old, ps, bitext.Align(a, b), nil
}

// apply puts a new version in place. Work on passages that stayed is not touched; work on changed ones is opened again.
func (s *service) apply(t, v Row, uid int64) error {
	old, ps, steps, err := s.compare(t, v)
	if err != nil {
		return err
	}
	n, text, ws := v.I("n"), t.I("id"), t.I("workspace_id")
	count := map[string]int{}
	return s.tx(func(x *sql.Tx) error {
		r, err := x.Exec("UPDATE texts SET version=?, updated_at=? WHERE id=? AND version=?", n, platform.Now(), text, n-1)
		if err != nil {
			return err
		}
		if c, _ := r.RowsAffected(); c == 0 {
			return fail("Somebody put another version in place in the meantime. Bring in your version again.")
		}
		for _, st := range steps {
			if st.Kind == "gone" {
				if _, err := x.Exec("UPDATE passages SET gone=? WHERE id=?", n, old[st.Old].I("id")); err != nil {
					return err
				}
			}
		}
		for _, st := range steps {
			if st.New < 0 {
				count["gone"]++
				continue
			}
			p := ps[st.New]
			h := bitext.Hash(p.Text)
			if st.Kind == "new" {
				// a passage that moved, or one that was gone and returns, brings its work along
				var id, left int64
				if err := x.QueryRow("SELECT id, gone FROM passages WHERE text_id=? AND gone>0 AND hash=? ORDER BY gone DESC, pos LIMIT 1", text, h).Scan(&id, &left); err == nil {
					if _, err := x.Exec("UPDATE passages SET gone=0, pos=?, para=?, kind=?, body=? WHERE id=?", st.New+1, p.Para, p.Kind, p.Text, id); err != nil {
						return err
					}
					count["same"]++
					if left == n {
						count["gone"]--
					}
					continue
				}
				count["new"]++
				r, err := x.Exec("INSERT INTO passages(workspace_id,text_id,pos,para,kind,body,hash,since) VALUES(?,?,?,?,?,?,?,?)", ws, text, st.New+1, p.Para, p.Kind, p.Text, h, n)
				if err != nil {
					return err
				}
				id, _ = r.LastInsertId()
				if _, err := x.Exec("INSERT INTO cells(workspace_id,sheet_id,passage_id) SELECT workspace_id,id,? FROM sheets WHERE text_id=?", id, text); err != nil {
					return err
				}
				continue
			}
			count[st.Kind]++
			o := old[st.Old]
			if st.Kind == "changed" {
				if _, err := x.Exec("INSERT INTO passage_log(workspace_id,passage_id,version,body,hash) VALUES(?,?,?,?,?)", ws, o.I("id"), n-1, o.S("body"), o.S("hash")); err != nil {
					return err
				}
				if _, err := x.Exec("UPDATE cells SET state='edited', approver_id=0, rev=rev+1 WHERE passage_id=? AND state='approved' AND source_hash<>?", o.I("id"), h); err != nil {
					return err
				}
			}
			if _, err := x.Exec("UPDATE passages SET pos=?, para=?, kind=?, body=?, hash=? WHERE id=?", st.New+1, p.Para, p.Kind, p.Text, h, o.I("id")); err != nil {
				return err
			}
		}
		if _, err := x.Exec("UPDATE sheets SET ready=0 WHERE text_id=?", text); err != nil {
			return err
		}
		_, err = x.Exec("UPDATE revisions SET state='applied', payload='', user_id=?, same=?, changed=?, added=?, removed=?, created_at=? WHERE id=?", uid, count["same"], count["changed"], count["new"], max(0, count["gone"]), platform.Now(), v.I("id"))
		return err
	})
}

package app

import (
	"strings"
	"testing"
)

func batchOf(v ...string) (out []Row) {
	for _, s := range v {
		out = append(out, Row{"source": s})
	}
	return
}

func TestMatch(t *testing.T) {
	b := batchOf("The door is open.", "Please close it.", "Thank you all.")
	for name, c := range map[string]struct {
		reply string
		want  map[int]string
	}{
		"right":       {`[{"n":1,"start":"The door is","text":"A"},{"n":2,"start":"Please close it","text":"B"},{"n":3,"start":"Thank you all","text":"C"}]`, map[int]string{0: "A", 1: "B", 2: "C"}},
		"fence":       {"```json\n[{\"n\":1,\"start\":\"the DOOR is\",\"text\":\"A\"}]\n```", map[int]string{0: "A"}},
		"swapped":     {`[{"n":1,"start":"Please close it","text":"B"},{"n":2,"start":"The door is","text":"A"},{"n":3,"start":"Thank you","text":"C"}]`, map[int]string{2: "C"}},
		"twice":       {`[{"n":1,"start":"The door","text":"A"},{"n":1,"start":"The door","text":"X"},{"n":2,"start":"Please","text":"B"}]`, map[int]string{1: "B"}},
		"too many":    {`[{"n":1,"start":"The door","text":"A"},{"n":4,"start":"More","text":"X"},{"n":-1,"start":"More","text":"X"}]`, map[int]string{0: "A"}},
		"no start":    {`[{"n":1,"text":"A"}]`, map[int]string{}},
		"empty":       {`[{"n":1,"start":"The door","text":"  "}]`, map[int]string{}},
		"chatter":     {`Sorry, I cannot do that.`, map[int]string{}},
		"half":        {`[{"n":1,"start":"The door","text":"A"},{"n":2,"sta`, map[int]string{}},
		"brackets ][": {`][`, map[int]string{}},
	} {
		got, wrong := match(c.reply, b)
		if len(got) != len(c.want) || len(got)+len(wrong) != len(b) {
			t.Errorf("%s: %v %v", name, got, wrong)
		}
		for i, v := range c.want {
			if got[i] != v {
				t.Errorf("%s: %d is %q", name, i, got[i])
			}
		}
	}
	if got, _ := match(`[{"n":1,"start":"駅まで","text":"To the station"}]`, batchOf("駅まで歩いて十分かかります。")); got[0] == "" {
		t.Error("a text without spaces was not matched")
	}
}

func TestCited(t *testing.T) {
	h := string(cited("Yes [2, 9]. <b>No</b> [7] [55]", `{"2":20,"7":70}`, 5, map[int64]int64{20: 3}))
	for _, w := range []string{`href="/app/texts/5/read#p3">3</a>`, "9?", "&lt;b&gt;", "no longer part", "55?"} {
		if !strings.Contains(h, w) {
			t.Errorf("%q is missing in %s", w, h)
		}
	}
}

func TestHit(t *testing.T) {
	for _, c := range [][3]string{{"istanbul", "İSTANBUL <x>", "&lt;x&gt;"}, {"ÜBER", "Komm über <b>", "<mark>über</mark> &lt;b&gt;"}, {"", "a<", "a&lt;"}, {"ⱥ", "xȺy", "x<mark>Ⱥ</mark>y"}} {
		if h := string(hit(c[0], c[1])); !strings.Contains(h, c[2]) || strings.Contains(h, "<x>") {
			t.Errorf("%v: %s", c, h)
		}
	}
}

func TestStripFence(t *testing.T) {
	for in, want := range map[string]string{"```\nA\n```": "A", "```text\nA\nB```": "A\nB", "A": "A", "```": "```", "``````": "``````"} {
		if got := stripFence(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestRelevant(t *testing.T) {
	ps := []Row{{"id": int64(1), "body": "The desk opens at nine."}, {"id": int64(2), "body": "Lockers take a coin."}, {"id": int64(3), "body": "Books stay ten days."}}
	if r := relevant(ps, "Where are the lockers?", 0, 5); len(r) != 1 || r[0].I("id") != 2 {
		t.Error(r)
	}
	if r := relevant(ps, "why?", 3, 5); len(r) != 1 || r[0].I("id") != 3 {
		t.Error(r)
	}
}

package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/imranbru99/sider-ai-alternative-source-code/internal/bitext"
	"github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"
)

// one line of a demo text: state is a (approved), e (edited), d (draft by the model), - (empty)
type demo struct{ kind, source, text, state string }

type demoText struct {
	title, lang, kind, target, origin, address string
	private                                    bool
	due                                        string
	lines                                      []demo
}

func (s *service) plant(ws, uid, writer, approver int64, t demoText, at int64) (text, sheet int64, err error) {
	in := &incoming{origin: t.origin, address: t.address}
	var ps []bitext.Passage
	for i, l := range t.lines {
		para := i + 1
		if l.kind == "+" { // same paragraph as the line before
			para, l.kind = ps[i-1].Para, ps[i-1].Kind
		}
		ps = append(ps, bitext.Passage{Kind: l.kind, Para: para, Text: l.source})
	}
	l, _ := bitext.FindLang(t.lang)
	text, sheet, err = s.createText(ws, uid, in, ps, Row{"title": t.title, "lang": l.Code, "private": b2i(t.private), "sentences": 1, "kind": t.kind, "target": t.target, "due": t.due}, at)
	if err != nil {
		return
	}
	return text, sheet, s.write(sheet, writer, approver, t.lines, at)
}

func (s *service) write(sheet, writer, approver int64, lines []demo, at int64) error {
	ls, err := s.lines(sheet)
	if err != nil {
		return err
	}
	sh, err := s.DB.One("SELECT s.*, t.title AS text_title, t.lang AS source_lang, t.private, t.user_id AS text_owner FROM sheets s JOIN texts t ON t.id=s.text_id WHERE s.id=?", sheet)
	if err != nil {
		return err
	}
	for i, d := range lines {
		if d.state == "-" || i >= len(ls) {
			continue
		}
		origin, by, state := "person", writer, "edited"
		if d.state == "d" {
			origin, by, state = "model", 0, "draft"
		}
		if _, err := s.DB.Run("UPDATE cells SET body=?, state=?, origin=?, source_hash=?, rev=1, user_id=?, updated_at=? WHERE id=?", d.text, state, origin, ls[i].S("hash"), by, at+int64(i)*60, ls[i].I("id")); err != nil {
			return err
		}
		if d.state == "a" {
			c, err := s.DB.One("SELECT "+lineCols+lineFrom+"WHERE c.id=?", ls[i].I("id"))
			if err != nil {
				return err
			}
			if ok, err := s.approveRow(sh, c, approver); err != nil || !ok {
				return fmt.Errorf("demo passage %d: %v", i+1, err)
			}
			for _, q := range []string{"UPDATE cells SET updated_at=? WHERE id=?", "UPDATE memory SET created_at=? WHERE cell_id=?"} {
				if _, err := s.DB.Run(q, at+int64(i)*60, ls[i].I("id")); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func day(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02") }

// Seed fills the demo workspace. All texts and translations were written for this demo.
func Seed(a *platform.App, ws, owner int64) error {
	s := newService(context.Background(), a)
	id := func(n string) int64 { return a.DB.Int("SELECT id FROM users WHERE email=?", n+"@demo.test") }
	manager, editor := id("manager"), id("editor")
	now := platform.Now()

	list := func(name, from, to, about string, words [][4]string) error {
		l, err := a.DB.Insert("wordlists", Row{"workspace_id": ws, "created_by": owner, "created_at": now - 9*86400, "updated_at": now - 9*86400, "name": name, "source_lang": from, "target_lang": to, "active": 1, "about": about})
		for _, w := range words {
			if err == nil {
				_, err = a.DB.Insert("terms", Row{"workspace_id": ws, "created_by": manager, "created_at": now - 8*86400, "updated_at": now - 8*86400, "list_id": l, "rule": w[0], "source": w[1], "target": w[2], "note": w[3]})
			}
		}
		return err
	}
	if err := list("Library, English to German", "en", "de", "Words that readers see on signs and in letters.", [][4]string{
		{"fixed", "reading room", "Lesesaal", "Never Leseraum."}, {"fixed", "library card", "Bibliotheksausweis", ""}, {"fixed", "locker", "Schließfach", ""}, {"fixed", "desk", "Tresen", "The place where books are handed out."},
		{"forbidden", "Bücherei", "Bibliothek", "The house calls itself Bibliothek."}, {"keep", "Lindenhof", "", "Name of the house."},
	}); err != nil {
		return err
	}
	if err := list("Housing", "any", "any", "Names in letters to tenants.", [][4]string{{"keep", "Mill Court", "", "Name of the estate."}}); err != nil {
		return err
	}
	brief, err := a.DB.Insert("briefs", Row{"workspace_id": ws, "created_by": owner, "created_at": now - 9*86400, "updated_at": now - 9*86400, "name": "Letters to the public", "readers": "People who visit the house for the first time", "tone": "friendly", "rules": "Address the reader politely. Short sentences. No abbreviations. Times in the 24-hour format."})
	if err != nil {
		return err
	}

	if _, _, err := s.plant(ws, owner, owner, manager, demoText{title: "Ending the agreement", lang: "en", kind: "plain", target: "en", origin: "file", address: "agreement-part-4.docx", lines: []demo{
		{"h1", "Ending the agreement", "How to end the contract", "a"},
		{"p", "The tenant may terminate this agreement by giving 3 months' written notice to the landlord.", "You can end the contract. Write to the landlord 3 months before you want to leave.", "a"},
		{"p", "The deposit shall be repaid within 30 days after the keys have been returned, less the cost of any damage.", "You get the deposit back within 30 days after you return the keys. If something is damaged, the landlord may keep what the repair costs.", "a"},
		{"p", "Keys which have been lost shall be replaced at the tenant's expense.", "If you lose a key, you pay for a new one.", "e"},
		{"p", "Subletting requires the prior consent of the landlord.", "Do you want to rent a room to somebody else? Ask the landlord first.", "d"},
	}}, now-6*86400); err != nil {
		return err
	}

	story, english, err := s.plant(ws, editor, editor, owner, demoText{title: "Die Fähre, die wartete", lang: "de", kind: "translation", target: "en", origin: "paste", lines: []demo{
		{"h1", "Die Fähre, die wartete", "The ferry that waited", "a"},
		{"p", "Jeden Abend um sechs fuhr die letzte Fähre über den See.", "Every evening at six, the last ferry crossed the lake.", "a"},
		{"+", "Der Fährmann hieß Anton, und er sprach nicht viel.", "The ferryman was called Anton, and he did not say much.", "a"},
		{"p", "An einem Novemberabend war der Steg leer.", "One November evening, the landing stage was empty.", "a"},
		{"+", "Anton sah auf die Uhr, dann in den Nebel.", "Anton looked at the clock, then into the fog.", "a"},
		{"p", "»Noch fünf Minuten«, murmelte er.", "“Five more minutes,” he murmured.", "a"},
		{"p", "Nach zehn Minuten hörte er Schritte.", "After ten minutes he heard footsteps.", "a"},
		{"+", "Ein Mädchen kam gerannt, in der Hand einen Geigenkasten.", "A girl came running, a violin case in her hand.", "a"},
		{"p", "»Sie haben gewartet!«, rief sie außer Atem.", "“You waited!” she called, out of breath.", "a"},
		{"p", "Anton hob die Schultern.", "Anton shrugged.", "a"},
		{"p", "»Eine Fähre ohne Musik ist nur ein Boot«, sagte er und löste das Seil.", "“A ferry without music is only a boat,” he said, and untied the rope.", "a"},
	}}, now-5*86400)
	if err != nil {
		return err
	}
	notes, err := s.addSheet(ws, editor, story, "explain", "en", "de", "")
	if err != nil {
		return err
	}
	if err := s.write(notes, editor, owner, []demo{
		{"", "", "", "-"}, {"", "", "“Fuhr” is the past tense of “fahren”. In German, a ferry, a train and a car all “fahren”.", "e"}, {"", "", "“Hieß” comes from “heißen”, to be called.", "e"},
		{"", "", "“Der Steg” is the wooden landing stage where people get on.", "e"}, {"", "", "“Die Uhr” can be a clock or a watch.", "e"}, {"", "", "“Noch” here means “another”. “Murmeln” is to speak so quietly that nobody has to hear it.", "e"},
		{"", "", "", "-"}, {"", "", "“Kam gerannt” joins “kommen” with a participle. It tells how somebody arrives.", "e"}, {"", "", "“Außer Atem” is a fixed phrase: out of breath.", "e"}, {"", "", "", "-"}, {"", "", "“Lösen” means to untie here. In other places it means to solve.", "e"},
	}, now-4*86400); err != nil {
		return err
	}
	at := func(text, pos int64) int64 {
		return a.DB.Int("SELECT id FROM passages WHERE text_id=? AND pos=? AND gone=0", text, pos)
	}
	for _, m := range []struct {
		uid, pos     int64
		colour, note string
	}{{owner, 6, "amber", "Look up: noch plus a time"}, {owner, 8, "green", "kommen with a participle"}, {owner, 11, "rose", "The best line"}, {editor, 4, "blue", "Steg, not Brücke"}} {
		if _, err := a.DB.Insert("marks", Row{"workspace_id": ws, "passage_id": at(story, m.pos), "user_id": m.uid, "colour": m.colour, "note": m.note, "created_at": now - 3*86400}); err != nil {
			return err
		}
	}
	if _, err := a.DB.Insert("asks", Row{"workspace_id": ws, "text_id": story, "user_id": owner, "question": "Why did the ferry leave late?", "state": "answered", "answer": "Anton waited although nobody was at the landing stage [4, 5]. He first gave it five more minutes [6] and heard footsteps after ten [7]. Then a girl with a violin case arrived [8].",
		"refs": toJSON(map[string]int64{"4": at(story, 4), "5": at(story, 5), "6": at(story, 6), "7": at(story, 7), "8": at(story, 8)}), "created_at": now - 3*86400}); err != nil {
		return err
	}

	letter, arabic, err := s.plant(ws, manager, manager, owner, demoText{title: "Welcome to Mill Court", lang: "en", kind: "translation", target: "ar", origin: "file", address: "welcome-letter.md", due: day(6), lines: []demo{
		{"h1", "Welcome to Mill Court", "مرحبًا بكم في Mill Court", "a"},
		{"p", "Dear {name},", "عزيزي {name}،", "a"},
		{"p", "we are glad that you are moving in on 1 March 2027.", "يسعدنا أنكم ستنتقلون إلى مسكنكم في 1 مارس 2027.", "a"},
		{"+", "This letter contains the most important information for your first week.", "تتضمن هذه الرسالة أهم المعلومات لأسبوعكم الأول.", "a"},
		{"h2", "Keys", "المفاتيح", "a"},
		{"p", "You receive 3 keys for the front door and 2 keys for your flat.", "تستلمون 3 مفاتيح للباب الرئيسي ومفتاحين لشقتكم.", "e"},
		{"+", "Please report a lost key on the same day.", "يُرجى الإبلاغ عن أي مفتاح مفقود في اليوم نفسه.", "a"},
		{"h2", "Waste and recycling", "النفايات وإعادة التدوير", "a"},
		{"p", "Paper is collected every Monday, glass every second Thursday.", "يُجمع الورق كل يوم اثنين، ويُجمع الزجاج يوم الخميس كل أسبوعين.", "a"},
		{"+", "The bins are in the yard behind house B.", "توجد الحاويات في الفناء خلف المبنى B.", "a"},
		{"h2", "Repairs", "الإصلاحات", "a"},
		{"p", "If something is broken, write to repairs@millcourt.example.", "إذا تعطّل شيء ما، فاكتبوا إلى repairs@millcourt.example.", "a"},
		{"+", "In an emergency, call 555 0100 at any time.", "في حالات الطوارئ، اتصلوا بالرقم 555 0100 في أي وقت.", "a"},
		{"+", "Quiet hours are from 22:00 to 7:00.", "ساعات الهدوء من 22:00 إلى 7:00.", "a"},
		{"p", "We wish you a good start in your new home.", "نتمنى لكم بداية طيبة في منزلكم الجديد.", "a"},
	}}, now-3*86400)
	if err != nil {
		return err
	}
	// Arabic has a word form for "two keys", so the missing digit was marked as fine
	key, err := a.DB.One("SELECT "+lineCols+lineFrom+"WHERE c.sheet_id=? AND p.pos=6", arabic)
	if err != nil || key == nil {
		return fmt.Errorf("demo letter: %v", err)
	}
	sh, err := a.DB.One("SELECT s.*, t.title AS text_title, t.lang AS source_lang, t.private, t.user_id AS text_owner FROM sheets s JOIN texts t ON t.id=s.text_id WHERE s.id=?", arabic)
	if err != nil {
		return err
	}
	for _, f := range bitext.Check(pair(sh, key, nil)) {
		if _, err := a.DB.Insert("waivers", Row{"workspace_id": ws, "cell_id": key.I("id"), "finding": f.Key(), "user_id": manager, "created_at": now - 2*86400}); err != nil {
			return err
		}
	}
	for _, r := range []Row{
		{"user_id": owner, "body": "“Two keys” has no digit in Arabic. Is that on purpose?", "done": 1, "created_at": now - 2*86400},
		{"user_id": manager, "body": "Yes, the word for keys is in the dual form here.", "done": 1, "created_at": now - 2*86400 + 900},
	} {
		r["workspace_id"], r["passage_id"], r["sheet_id"] = ws, at(letter, 6), arabic
		if _, err := a.DB.Insert("remarks", r); err != nil {
			return err
		}
	}
	for i, d := range []int{45, -2} {
		tok := platform.Token(20)
		note, end := "For the print shop", time.Now().UTC().AddDate(0, 0, d).Truncate(24*time.Hour).Unix()-1
		if i == 1 {
			note = "First reading"
		}
		if _, err := a.DB.Insert("shares", Row{"workspace_id": ws, "sheet_id": arabic, "user_id": manager, "hash": platform.Hash(tok), "sealed": a.Seal(tok), "approved": 1 - i, "note": note, "until": end, "views": 14 - 9*i, "created_at": now - 86400*int64(1+i*4)}); err != nil {
			return err
		}
	}

	if _, _, err := s.plant(ws, editor, editor, editor, demoText{title: "雨の日", lang: "ja", kind: "translation", target: "en", origin: "paste", private: true, lines: []demo{
		{"h1", "雨の日", "A rainy day", "a"},
		{"p", "朝から雨が降っています。", "It has been raining since morning.", "e"},
		{"+", "駅まで歩いて十分かかります。", "It takes ten minutes to walk to the station.", "e"},
		{"+", "傘を忘れたので、走りました。", "I forgot my umbrella, so I ran.", "e"},
		{"+", "でも、喫茶店の窓から見る雨はきれいでした。", "", "-"},
	}}, now-2*86400); err != nil {
		return err
	}

	rules := demoText{title: "House rules of the Lindenhof reading room", lang: "en", kind: "translation", target: "de", origin: "url", address: "https://lindenhof.example/rules", due: day(3), lines: []demo{
		{"h1", "House rules of the Lindenhof reading room", "Hausordnung des Lesesaals im Lindenhof", "a"},
		{"p", "Welcome to the reading room.", "Willkommen im Lesesaal.", "a"},
		{"+", "These rules help everyone to work in peace.", "Diese Regeln helfen allen, in Ruhe zu arbeiten.", "a"},
		{"h2", "Opening hours", "Öffnungszeiten", "a"},
		{"p", "The reading room is open from Tuesday to Saturday, 9:00 to 17:00.", "Der Lesesaal ist dienstags bis samstags von 9:00 bis 17:00 Uhr geöffnet.", "a"},
		{"+", "It is closed on public holidays.", "An Feiertagen ist er geschlossen.", "a"},
		{"h2", "Before you enter", "Vor dem Eintreten", "a"},
		{"li", "Please leave coats, bags and umbrellas in a locker.", "Bitte legen Sie Mäntel, Taschen und Schirme in ein Schließfach.", "a"},
		{"li", "A locker takes a 1 euro coin, which you get back.", "Für das Schließfach brauchen Sie eine Münze zu 1 Euro, die Sie zurückbekommen.", "a"},
		{"li", "Show your library card at the desk.", "Zeigen Sie am Tresen Ihren Bibliotheksausweis.", "a"},
		{"h2", "At your seat", "An Ihrem Platz", "a"},
		{"p", "You may use up to 6 volumes at a time.", "Sie dürfen bis zu 8 Bände gleichzeitig benutzen.", "e"},
		{"+", "Write with a pencil only.", "Schreiben Sie nur mit Bleistift.", "a"},
		{"+", "Photographs without flash are allowed for private study.", "Fotos ohne Blitz sind für private Studien erlaubt.", "e"},
		{"+", "Telephone calls are not possible in the reading room.", "Telefonieren ist im Lesesaal nicht möglich.", "e"},
		{"h2", "Ordering books", "Bücher bestellen", "a"},
		{"p", "Order books online at https://lindenhof.example/order before 14:00 and they are ready the next day.", "Bestellen Sie Bücher bis 14:00 Uhr online unter https://lindenhof.example/order, dann liegen sie am nächsten Tag bereit.", "d"},
		{"+", "Books stay on your shelf for 10 days.", "Die Bücher bleiben 10 Tage in Ihrem Fach.", "d"},
		{"+", "If you need them longer, tell us at the desk.", "", "-"},
		{"h2", "Questions", "Fragen", "a"},
		{"p", "Our staff are happy to help you.", "Das Personal der Bücherei hilft Ihnen gern.", "e"},
		{"+", "You reach us at {phone} or by post.", "Sie erreichen uns unter {phone} oder per Post.", "e"},
		{"+", "Thank you for keeping the room quiet.", "Danke, dass Sie auf Ruhe achten.", "e"},
	}}
	text, sheet, err := s.plant(ws, owner, editor, manager, rules, now-86400)
	if err != nil {
		return err
	}
	if _, err := a.DB.Run("UPDATE sheets SET reviewer_id=?, second=1, brief_id=? WHERE id=?", manager, brief, sheet); err != nil {
		return err
	}
	if _, err := a.DB.Run("UPDATE cells SET assignee_id=? WHERE sheet_id=? AND passage_id IN (SELECT id FROM passages WHERE text_id=? AND pos BETWEEN 12 AND 23)", editor, sheet, text); err != nil {
		return err
	}
	// the library changed its hours and added two sentences
	var ps []bitext.Passage
	for _, l := range rules.lines {
		p := bitext.Passage{Kind: l.kind, Para: len(ps) + 1, Text: l.source}
		if l.kind == "+" {
			p.Kind, p.Para = ps[len(ps)-1].Kind, ps[len(ps)-1].Para
		}
		if p.Text == "The reading room is open from Tuesday to Saturday, 9:00 to 17:00." {
			p.Text = "The reading room is open from Tuesday to Saturday, 9:00 to 18:30."
		}
		ps = append(ps, p)
		switch p.Text {
		case "It is closed on public holidays.":
			ps = append(ps, bitext.Passage{Kind: "p", Para: p.Para, Text: "From 24 December 2026 to 2 January 2027 the whole house is closed."})
		case "If you need them longer, tell us at the desk.":
			ps = append(ps, bitext.Passage{Kind: "p", Para: p.Para, Text: "Old and fragile books are read at the two tables near the window."})
		}
	}
	v := Row{"workspace_id": ws, "text_id": text, "n": 2, "state": "pending", "note": "New hours from December", "user_id": owner, "payload": toJSON(ps), "created_at": now - 7200}
	if v["id"], err = a.DB.Insert("revisions", v); err != nil {
		return err
	}
	t, err := a.DB.One("SELECT * FROM texts WHERE id=?", text)
	if err != nil {
		return err
	}
	if err := s.apply(t, v, owner); err != nil {
		return err
	}
	if _, err := a.DB.Insert("remarks", Row{"workspace_id": ws, "passage_id": a.DB.Int("SELECT id FROM passages WHERE text_id=? AND body LIKE 'You may use%'", text), "sheet_id": sheet, "user_id": manager, "body": "The source says 6 volumes, we write 8. Which one is right?", "created_at": now - 3000}); err != nil {
		return err
	}
	run, err := a.DB.Insert("runs", Row{"workspace_id": ws, "sheet_id": sheet, "user_id": editor, "state": "done", "tokens": 846, "requests": 1, "created_at": now - 80000, "updated_at": now - 79980})
	if err != nil {
		return err
	}
	if _, err := a.DB.Run("INSERT INTO run_items(workspace_id,run_id,cell_id,rev,state) SELECT workspace_id,?,id,0,'done' FROM cells WHERE sheet_id=? AND state='draft'", run, sheet); err != nil {
		return err
	}
	a.Meter(ws, "drafts", 2)
	a.Meter(ws, "texts", 5)
	_ = english
	a.Notify(owner, "Mahin Manager on passage 13: The source says 6 volumes, we write 8. Which one is right?", fmt.Sprintf("/app/texts/%d?sheet=%d&at=13", text, sheet))
	for i, p := range [][3]string{
		{"facing-pages", "Why facing pages still work", "Old bilingual books put the original on the left and the translation on the right. There is a reason for that.\n\nThe eye needs an anchor. When two texts stand in two windows, you scroll twice and search twice. After every jump, the eye looks for the place where it was. Facing pages remove this search: the line you need stands at the same height.\n\nA sentence is a good unit. A paragraph is too long to compare and a word is too short to understand. A sentence can be held in the head. That is why Loanword gives every sentence its own number.\n\nRead first, look second. If you learn a language, cover the right column. Read, guess, then look. In reading mode, the second column can stay hidden until you ask for it."},
		{"checks-by-rules", "What rules find and what they miss", "Rules are good at small things that tired eyes skip.\n\nThey see a 6 that became an 8, a link that lost its last letter, a placeholder that somebody translated and a name that should have stayed as it is.\n\nRules do not know whether a sentence is beautiful or true. They also ask when nothing is wrong: Arabic has a word form for two keys, so the digit 2 disappears for a good reason. In that case, a person marks the note as fine, and it stays away until the numbers change."},
	} {
		if a.DB.Int("SELECT COUNT(*) FROM posts WHERE slug=?", p[0]) == 0 {
			sum, body, _ := strings.Cut(p[2], "\n\n")
			if _, err := a.DB.Insert("posts", Row{"slug": p[0], "title": p[1], "summary": sum, "body": body, "published": 1, "created_at": now - int64(i+1)*4*86400}); err != nil {
				return err
			}
		}
	}
	return nil
}

// starter gives a new workspace a first text that explains itself.
func (s *service) starter(ws, owner int64) error {
	_, _, err := s.plant(ws, owner, owner, owner, demoText{title: "Your first text", lang: "en", kind: "own", target: "en", origin: "paste", lines: []demo{
		{"h1", "Your first text", "This is the second column. It belongs to you.", "e"},
		{"p", "Every text is cut into numbered passages.", "Click here, change something and leave the field. It is saved.", "e"},
		{"+", "The left column always stays as it is.", "", "-"},
		{"p", "Bring in a text of your own under Texts.", "You can paste it, choose a file or give a web address.", "e"},
		{"p", "Delete this text when you do not need it any more.", "", "-"},
	}}, platform.Now())
	return err
}

// Package app contains the product modules.
package app

import "github.com/imranbru99/sider-ai-alternative-source-code/internal/platform"

// Brand is the product description used on every page.
var Brand = platform.Brand{
	Name: "Loanword", Tagline: "Read with a second column",
	Description: "Loanword is a self-hosted place to read and translate side by side. A text is cut into numbered passages; beside each stands a translation, a plain version, an explanation or your own words.",
	Repo:        "https://github.com/imranbru99/sider-ai-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "book", Title: "Two columns, one line", Text: "Every sentence has a number and its counterpart right next to it. The columns cannot drift apart, also not from English to Arabic."},
		{Icon: "check", Title: "Checks that need no model", Text: "Numbers, dates, links, placeholders, fixed words, forbidden words, names and end marks are compared by rules. You see exactly what does not match."},
		{Icon: "brain", Title: "A memory of approved work", Text: "What was approved once is offered again. For similar sentences, the difference is marked word by word."},
		{Icon: "layers", Title: "New version, kept work", Text: "The source changed? See which passages are new, changed or gone. Everything else stays approved."},
		{Icon: "users", Title: "Writing and review", Text: "Hand out passages, leave comments, and ask for a second pair of eyes before anything counts as approved."},
		{Icon: "share", Title: "In and out", Text: "Read txt, md, html, docx, pdf and web pages. Exchange XLIFF and TMX with other tools. Share a reading copy by link with an end date."},
	},
	FAQ: []platform.QA{
		{Q: "Do I need a language model?", A: "No. Import, writing your own column, word lists, memory, checks, review, reading, versions, sharing and exchange files work without one. A connected model can add drafts, rewording and answers with links to passages. Drafts stay drafts until a person takes them over."},
		{Q: "What happens to a model's draft?", A: "It is marked as a draft and is never approved by itself. Each passage comes back with its number and its first words. If something is left out, doubled or swapped, that passage stays empty and you are told."},
		{Q: "Which files can it read?", A: "Plain text, Markdown, HTML, Word (docx) and PDF files that contain text. Scanned pages, protected files and PDFs without letter tables are refused with the reason. Files can have up to 5 MB."},
		{Q: "Can I bring in any web page?", A: "You can bring in public pages that you may use. Loanword does not sign in anywhere, does not go around paywalls, and notes who fetched the page and when. Whether you may translate or share a text depends on its author and your law."},
		{Q: "Who sees my texts?", A: "Texts belong to your workspace. A private text is visible only to the person who brought it in, also not to the owner of the workspace. Marks and questions are always personal. Whoever runs the server can reach the database."},
		{Q: "Is Loanword the same as Sider?", A: "No. It is an independent project with its own code and has no connection to Sider."},
	},
	Plans: []platform.Plan{
		{Key: "free", Name: "Reader", Blurb: "For reading and learning on your own.", Limits: map[string]int64{"texts": 20, "drafts": 300, "seats": 2}, Perks: []string{"20 new texts a month", "300 model passages a month", "All checks and exports", "2 seats"}},
		{Key: "team", Name: "Desk", Blurb: "For a team that translates together.", Price: 1900, Limits: map[string]int64{"texts": 500, "drafts": 20000, "seats": 15}, Perks: []string{"500 new texts a month", "20,000 model passages a month", "Review by a second person", "15 seats"}},
		{Key: "org", Name: "House", Blurb: "For publishers, offices and schools.", Price: 8900, Limits: map[string]int64{"texts": -1, "drafts": -1, "seats": -1}, Perks: []string{"Unlimited texts", "Unlimited model passages", "Unlimited seats", "Everything in Desk"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/texts", Label: "Texts", Icon: "book", Min: "viewer"}, {Href: "/app/work", Label: "My work", Icon: "check", Min: "viewer"}, {Href: "/app/find", Label: "Find", Icon: "search", Min: "viewer"}, {Href: "/app/marks", Label: "Marks", Icon: "bolt", Min: "viewer"},
		{Href: "/app/wordlists", Label: "Word lists", Icon: "list", Min: "viewer"}, {Href: "/app/terms", Label: "Words", Icon: "file", Min: "viewer"}, {Href: "/app/briefs", Label: "Briefs", Icon: "chat", Min: "viewer"}, {Href: "/app/memory", Label: "Memory", Icon: "brain", Min: "viewer"}, {Href: "/app/jobs", Label: "Draft runs", Icon: "cpu", Min: "viewer"}, {Href: "/app/shares", Label: "Shared links", Icon: "share", Min: "editor"},
	},
	Metrics: map[string]string{"texts": "new texts", "drafts": "model passages"},
	About: []string{
		"When you read in a language that is not your own, your eyes jump between a text and a translation, and you lose the line again and again. Old bilingual books solved this: the original on the left page, the translation on the right, line facing line.",
		"Loanword brings that page to your own server. The left column is the text and stays as it is. The right column is yours: a translation, a simpler version, notes or a retelling. Each passage keeps its number, its state and its history.",
	},
	DocsIntro: "Bring in texts, read and write the second column, run the checks and fetch exports from your own programs. Keys reach shared texts only, never private ones.",
}

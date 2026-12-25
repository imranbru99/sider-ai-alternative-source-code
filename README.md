# Loanword: open source Sider AI alternative

**Read with a second column.** Loanword is a self-hosted Sider AI alternative for reading and translating side by side, written in Go. Bring in a text and it is cut into numbered passages. Next to each passage stands a translation, a plain version, an explanation or your own words.

One binary, one SQLite file, no front-end build. It works without a language model and gets drafts, proposals and answers when you connect one.

![Working page with an English text on the left, its German translation on the right and notes about a changed source](docs/screenshots/bench.jpg)

## Why a second column

A chat window next to a page gives you an answer about the text. It does not give you the text. Loanword keeps both columns at the same height, sentence by sentence, so you can read, compare, correct and come back later. The left column always stays as it is. The right column is yours.

![Reading mode with a German story, its English translation and coloured marks](docs/screenshots/read.jpg)

## What you can do

**Bring in a text**
- Paste it, choose a txt, md, html, docx or pdf file, or give a public web address
- Sentences are cut with care for abbreviations, numbers, quotes and languages without spaces
- Files that cannot be read safely are refused with the reason
- Web import does not sign in, does not go around paywalls, blocks private addresses and notes who fetched the page

**Write the second column**
- Translation, plain version, explanation or own words, several columns for one text
- Every passage is empty, a draft, written or approved, and has a history you can go back to
- When two people change the same passage, the second one sees both texts. Nothing is lost
- Right-to-left languages stand correctly beside left-to-right ones

![Details of one passage with a number that does not match and a comment](docs/screenshots/passage.jpg)

**Check without a language model**
- Numbers, dates, times, links, placeholders, end marks, brackets, missing and untouched passages
- `6:30 pm`, `18:30` and `18.30 Uhr` count as equal, and so do `1,250.50` and `1.250,50`
- Word lists for each workspace: fixed translations, forbidden words and names that stay
- What a person marks as fine stays quiet until the finding itself changes

![List of all findings, grouped by rule](docs/screenshots/checks.jpg)

**Reuse what was approved**
- Approved translations are offered again for equal and similar passages, with the difference marked
- Search a word in both columns of every text
- Import and export TMX

![Search for a German word across all texts](docs/screenshots/find.jpg)

**Work together**
- Hand out passages, choose a reviewer, ask for a second person before approval
- Comments on passages, a list of what waits for you, live notices when a colleague changes a passage
- Private texts that even the owner of the workspace cannot open in the app

**Follow the source**
- Bring in a new version and see what is new, changed or gone before anything moves
- Approved work on unchanged passages stays approved, changed ones ask for another look
- Text for removed passages is kept and returns with them

![Preview of a new version with changed, new and gone passages](docs/screenshots/version.jpg)

**Read and share**
- Reading mode with six text sizes, keyboard use and a cover for the second column, made for learners
- Personal marks with notes, and questions about the text
- Reading links with an end date that you can withdraw
- Export as bilingual HTML, plain text, Markdown, CSV, XLIFF and TMX, and bring XLIFF back

| Right to left, large text, column covered | On a phone |
| --- | --- |
| ![Arabic translation in large text with the second column covered](docs/screenshots/cover.jpg) | <img src="docs/screenshots/phone.jpg" alt="Reading mode on a phone" width="260"> |

## More pictures

| Overview | Public site |
| --- | --- |
| ![Overview with the latest text](docs/screenshots/overview.jpg) | ![Home page](docs/screenshots/home.jpg) |
| **Memory** | **Administration** |
| ![Memory of approved translations](docs/screenshots/memory.jpg) | ![Administration](docs/screenshots/admin.jpg) |

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search across both columns, filters, CSV export in every module |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications and changed passages over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including plan and payments |
| Manager | Team, API keys, model connection, activity log, all modules |
| Editor | Bring in texts, write, approve where the column allows it, start draft runs, share links |
| Viewer | Read, export, comment, set personal marks |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/sider-ai-alternative-source-code.git
cd sider-ai-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

Reading, writing, word lists, checks, memory, review, versions, links and exchange files work without a language model. A connected model adds three things:

- **Draft runs** fill empty passages in batches. Every passage must come back with its number and its first words. Missing, doubled or swapped passages are asked for again, alone, and after three tries they are left to people.
- **Proposals** reword one passage. Nothing is saved until a person takes the proposal.
- **Questions** about a text are answered with links to the passages used. Without a model you get the passages that contain your words.

Runs can be paused, and they pause themselves when the provider refuses. If the connection ends before an answer arrives, those passages are marked as uncertain and are sent again only if you say so, because they may have been charged already. The texts travel as data, the model has no tools, and its drafts never count as approved.

Any service with an OpenAI-compatible `/chat/completions` endpoint works, also Ollama, vLLM or LM Studio on your own machine.

Set it for the whole server with `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`, or per workspace under **Settings**. Keys are stored encrypted with AES-GCM.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- Own readers for docx, PDF text, XLIFF and TMX in plain Go. No outside program is started
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         texts, columns, runs, memory, versions, links, API
internal/bitext      cutting, checks, similarity, docx, pdf, XLIFF and TMX readers
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- PDF import reads text only. Scans, protected files and PDFs without letter tables are refused with the reason. Tables and pages with several columns can come out in an unexpected order, so check them.
- Word import takes paragraphs, headings, lists and table text. Footnotes, comments, text boxes and formatting are left out.
- XLIFF 1.2 and 2.x and TMX are read and written as plain text. Inline tags of other tools become text or are dropped, and the original file layout is not rebuilt.
- Rules find differences, not bad translations. They can ask about correct text, and they do not see a wrong word that is on no list.
- The similarity search looks at up to 50,000 pairs for each pair of languages, newest first.
- Two people cannot type in the same field together. The second one to save sees both texts and chooses.
- If a member with private texts leaves the workspace, nobody in the app can open those texts any more.
- Languages without spaces are cut at their end marks. There is no dictionary-based word splitting.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

## Notice

Loanword is an independent project with its own code and design. It is not affiliated with, endorsed by or connected to Sider. "Sider" is a name of its owner and is used here only to say what this project is an alternative to. All demo texts and their translations were written for this project.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99

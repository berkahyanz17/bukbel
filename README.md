# bukbel

Personal money tracker. Reads bank transaction emails from Gmail, parses them, and appends rows to a Google Sheet. A second tab in the sheet summarizes monthly spending with plain formulas.

Single Go binary, stdlib only, run on a schedule by GitHub Actions. No server, no database, no dependencies.

An optional **GitHub Pages dashboard** shows monthly spending, a category breakdown, and recent transactions. The published data is **encrypted**: the page asks for a passphrase and decrypts in your browser (see [Dashboard](#dashboard-github-pages)).

## Flow

```
bank app -> bank emails you -> Gmail filter labels it "bukbel"
                                      |
        GitHub Actions cron  ->  bukbel binary
                                      |
   1. list labeled messages (Gmail REST)
   2. skip Gmail message ids already in the sheet (dedup, no refetch)
      and emails whose DKIM/DMARC check did not pass
   3. parse timestamp / amount / direction / merchant (per-bank regex)
   4. categorize merchant (config/categories.json)
   5. append rows to `transactions`; failures go to `unparsed`;
      OTPs and promos go to `skipped`
                                      |
              `summary` tab (formulas) -> monthly totals
                                      |
   6. `bukbel site`: read sheet -> aggregate JSON -> AES-GCM encrypt
      -> dist/{index.html,data.enc.json} -> GitHub Pages
```

Subcommands: `bukbel sync` (steps 1-5, default) and `bukbel site -out dist` (step 6).

## Roadmap

Built in stages. Each stage is a working, tested state of the repo.

| Update | Contents | Status |
|---|---|---|
| 1 | Foundation: `go.mod`, `model`, `config`, amount parser (`parser/money.go`), `category` rules, `site/crypt.go` (AES-GCM, verified against the page's WebCrypto), `web/embed.go`, CLI skeleton | done |
| 2 | `httpx` (retrying JSON client), `auth` (OAuth refresh, service-account JWT), read-only `gmail` client, `sheets` client, all tested against fake HTTP servers | done |
| 3 | `parser` interface and registry, demo parser, `pipeline` (dedup, `unparsed`, `skipped`, sender authentication check), `bukbel sync` wired up, end-to-end test against fake Google servers | done |
| 4 | BNI (wondr) parser for QRIS payments, from your sample emails (redacted fixtures, plus an HTML check through the real Gmail decoding) | done; more email types when you send samples |
| 5 | `bukbel site` (`site/build.go`: sheet -> payload -> encrypt -> `dist/`), checked in a real browser, first-run checklist | done |

## Directory layout

```
bukbel/
├── CLAUDE.md                     # instructions for Claude Code
├── README.md
├── go.mod                        # module only, zero requires
├── .gitignore
├── .github/
│   └── workflows/
│       └── sync.yml              # cron: sync -> build site -> deploy Pages
├── cmd/
│   └── bukbel/
│       └── main.go               # entrypoint + subcommands: sync (default), site
├── web/
│   ├── index.html                # the dashboard: one file, no deps, no CDN
│   └── embed.go                  # //go:embed index.html
├── config/
│   └── categories.json           # merchant keyword -> category rules
└── internal/
    ├── config/
    │   └── config.go             # env vars -> Config struct, validation
    ├── model/
    │   └── transaction.go        # Transaction struct, Direction enum
    ├── httpx/
    │   └── httpx.go              # JSON over HTTP: retry on 429/5xx, size cap, StatusError
    ├── auth/
    │   ├── auth.go               # TokenSource interface
    │   ├── oauth.go              # Gmail: refresh token -> access token (cached)
    │   └── serviceaccount.go     # Sheets: RS256 JWT -> access token (crypto/rsa)
    ├── gmail/
    │   ├── client.go             # ListIDs, Get (read-only), auth-results flags
    │   └── decode.go             # base64url, multipart walk, charset, HTML -> text
    ├── sheets/
    │   ├── client.go             # ReadColumn, ReadAll, Append (RAW)
    │   └── schema.go             # tab names, header rows, row builders
    ├── parser/
    │   ├── parser.go             # Parser interface, Skip/ErrSkip, registry, Default()
    │   ├── money.go              # locale-aware amount -> int64 minor units
    │   ├── demo.go               # fake bank on a .invalid address: tests and a template
    │   ├── bank_bni.go           # wondr by BNI: QRIS, transfer, top-up, Virtual Account
    │   ├── bank_bni_test.go
    │   └── testdata/
    │       ├── bni_qris_sidebyside.txt   # REDACTED/fictional fixtures
    │       ├── bni_qris_stacked.txt
    │       └── bni_qris.html             # reconstructed layout, fictional data
    ├── category/
    │   ├── category.go           # load rules, first-match-wins
    │   └── category_test.go
    ├── site/
    │   ├── build.go              # sheet rows -> payload -> encrypt -> write dist/
    │   ├── build_test.go         # payload rules, no plaintext in dist/, decrypt round trip
    │   ├── crypt.go              # PBKDF2-SHA256 + AES-256-GCM (stdlib)
    │   └── crypt_test.go         # round trip, wrong passphrase, tamper, fresh IV
    └── pipeline/
        ├── run.go                # orchestration, dedup, auth check, ordering
        ├── run_test.go           # fakes for Gmail and the sheet
        └── e2e_test.go           # real clients against fake Google HTTP servers
```

## Sheet schema

Tab `transactions` (append-only, written only by the program):

| Col | Field | Notes |
|---|---|---|
| A | gmail_id | Gmail's own message id, the dedup key |
| B | timestamp | RFC 3339, in `TZ` |
| C | amount | integer in **hundredths** (2 decimals) for every currency, so IDR 25,000 is stored as 2500000. Written as a number |
| D | currency | e.g. IDR |
| E | direction | `out`, `in` |
| F | merchant | as it appears in the email |
| G | category | from rules, else `uncategorized` |
| H | bank | parser name |

Tab `unparsed`: `gmail_id, received_at, from, subject, error`. Check it now and then. Every email that fails parsing, fails the sender authentication check, or comes from an address with no parser lands here. Nothing is dropped silently.

Tab `skipped`: `gmail_id, received_at, reason`. Emails a parser recognised as not being transactions (OTPs, promos). Recorded only so they are not fetched again.

The program writes the header row itself the first time it writes to an empty tab, so you only need to create the empty tabs.

Tab `summary`: yours, formulas only (`SUMIFS` / pivot over `transactions`). The program never writes to it.

## Dashboard (GitHub Pages)

`web/index.html` is a single static page (inline CSS/JS, no external requests). It shows: spent this month with change vs last month, money in, transaction count, uncategorized count, a 6/12-month column chart with average line and table view, a category breakdown, and the month's transactions. Light/dark theme, keyboard accessible, works on mobile.

Preview it with fake data, no setup needed:

```
cd web && python3 -m http.server 8000     # open http://localhost:8000/?demo
```

### Privacy: read this before enabling Pages

**GitHub Pages sites are public**, even when published from a private repo (private-repo Pages needs a paid plan, and the site URL is still public unless you are on Enterprise Cloud). So bukbel never publishes plaintext:

- `bukbel site` encrypts the payload with **AES-256-GCM**, key derived from `SITE_PASSPHRASE` via **PBKDF2-SHA256, 600,000 iterations**, random salt and IV per build.
- The public site contains only `index.html` and `data.enc.json` (ciphertext). Your browser derives the key and decrypts locally using WebCrypto. The passphrase never leaves the page.
- The ciphertext is downloadable by anyone, so an attacker can guess passphrases offline. **Use a long random passphrase (5+ random words or 20+ random characters).** A short one is not protection. `bukbel site` refuses passphrases under 12 characters.
- Ciphertext size reveals roughly how many transactions you have. Nothing else.
- The unlocked passphrase is kept in `sessionStorage` for the tab only. "Lock" clears it.

If you do not want any of your data on a public URL, skip the dashboard and use the `summary` tab in the sheet.

### Header buttons

Four icon buttons, each with a tooltip:

- **Open sheet**: opens your spreadsheet in a new tab. The link is inside the encrypted payload.
- **Sync now**: runs the `sync` workflow and reloads the data when it finishes (about 1-3 minutes); the icon spins meanwhile. It appears when the site was built by GitHub Actions. The first click asks for a GitHub **fine-grained token** scoped to this repository only, with **Actions: Read and write** and nothing else (create it at `github.com/settings/personal-access-tokens/new`). The token is kept in this browser's `localStorage` and only ever sent to `api.github.com`. A rejected token is forgotten automatically. Without the button you can always use Actions, then Run workflow.
- **Theme**: GitHub light and dark palettes; follows your system until you pick one.
- **Lock**: forgets the passphrase and returns to the lock screen.

### Charts

The monthly chart shows two bars per month: spent (blue) and money in (gold), with a legend. Click a month to select it; its two values are labelled, and hovering shows both. The dashed line is your average monthly spending. The category breakdown covers spending only, because money in is one figure per month and would swamp the shares; income rows are still in the transactions table (category `income`).

### Transactions table

Every column has its own filter: a date range, a merchant search, a category dropdown and a min/max amount. Click a column header to sort, or a category in the breakdown to filter by it. The month picker has an "All months" option to search everything. The counter shows "14 of 41" while filters are active, and the X clears them. On a phone the filters sit behind one Filters button and rows become cards.

### Payload format (`data.enc.json`)

```json
{ "v": 1, "iter": 600000, "salt": "<b64 16 bytes>", "iv": "<b64 12 bytes>", "ct": "<b64 ciphertext+tag>" }
```

Plaintext after decryption:

```json
{
  "v": 1, "generated": "2026-12-21T16:00:00+07:00",
  "currency": "IDR", "scale": 100, "digits": 0,
  "tx": [ { "t": "2026-12-20T14:36:00+07:00", "a": 25000, "d": "out", "m": "KAI Access", "c": "transport" } ],
  "sheet_url": "https://docs.google.com/spreadsheets/d/<id>/edit", "repo": "owner/name"
}
```

`a` is an integer in hundredths, `scale` is the divisor to major units (always 100 from `bukbel site`), `digits` is how many decimals to display (0 for IDR, JPY, KRW, VND, CLP, ISK; otherwise 2). The dashboard shows one currency, the most used one; rows in other currencies are left out and counted in the build log. `d` is `out` or `in`. Months are taken from the first 7 characters of `t`, so timestamps must already be in your `TZ`.

## Setup

1. **Gmail label.** Create a filter: `from:wondr@bni.co.id` -> apply label `bukbel` (and optionally "Also apply to matching conversations" to include the past 30 days).
2. **Google Cloud project.**
   - Enable Gmail API and Sheets API.
   - OAuth consent screen: set publishing status to **In production** (unverified is fine for personal use). In Testing mode refresh tokens expire after 7 days.
   - Create an OAuth client (Desktop), run the consent flow once for scope `gmail.readonly`, keep the refresh token.
   - Create a service account, download its JSON key, and **share the spreadsheet with the service account's email** (Editor).
3. **Spreadsheet.** Create it with tabs `transactions`, `unparsed`, `skipped`, `summary`. Leave the first three empty; headers are added on first write.
4. **GitHub (private repo).** Add Actions secrets:

| Secret | Value |
|---|---|
| `GOOGLE_OAUTH_CLIENT_ID` | OAuth client id |
| `GOOGLE_OAUTH_CLIENT_SECRET` | OAuth client secret |
| `GOOGLE_OAUTH_REFRESH_TOKEN` | refresh token from step 2 |
| `GOOGLE_SA_KEY_JSON` | full service account key JSON |
| `SHEET_ID` | spreadsheet id from its URL |
| `SITE_PASSPHRASE` | long random passphrase for the dashboard (only needed for the site job) |

5. **Pages (optional).** Repo Settings -> Pages -> Source: **GitHub Actions**. The workflow deploys after a sync that added rows, or on manual dispatch.

Optional env: `GMAIL_LABEL` (default `bukbel`), `TZ` (default `Asia/Jakarta`), `LOOKBACK_DAYS` (default `30`, `0` = all mail with the label), `DRY_RUN=1`.

Limits per run: it looks at the newest 1000 labeled emails and processes at most 100 new ones; older ones are picked up on the following runs, so a first backfill drains over a few runs.


## Local config (.env)

For runs on your computer, copy `.env.example` to `.env` and fill it in. bukbel reads `.env` from the folder you run it in; real environment variables override it. Use `GOOGLE_SA_KEY_FILE` for the service account key path (keep that file outside the project). `.env` is gitignored: never commit it. On GitHub Actions use repository secrets instead.


## Manual entries (manual tab)

Income, cash withdrawals (tarik tunai) and anything else that never reaches your email go in a tab named `manual`. Columns A to E are yours, F and G are filled in by bukbel:

| date | amount | type | note | category | status | id |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-25 | 3500000 | in | Gaji freelance | | ok | manual-2-... |
| 28/12/2026 | 200000 | | Tarik tunai ATM | | ok | manual-3-... |

- **date**: `2026-12-28`, `28/12/2026`, or a real Sheets date, optionally with a time (`2026-12-28 14:30`). Day first, never month first. Blank means "when the sync runs". A date without a time is stored as 12:00. Dates in the future or before 2000 are rejected.
- **amount**: a plain number (`50000`), or `1.500.000` / `Rp 50.000,50`. Always positive; the type decides the direction.
- **type**: `in` (also income, masuk) or `out` (also expense, keluar). Blank means `out`. Anything else is an error.
- **note**: shown as the merchant. Blank becomes "manual entry".
- **category**: optional, a dropdown you can also type over. The list (column I of the tab) is the standard categories plus everything in your `categories` tab. Blank means `income` for money in, otherwise your rules decide from the note (`tarik tunai` is `cash`).

The `manual` tab has hints that pop up when you select a cell, notes on the header cells, and a warning before you edit columns F and G. Column I is the list that feeds the category dropdown; do not type in it.

Each run imports new rows into `transactions` (bank column `manual`), so the dashboard and the summary tab include them, and writes `ok` plus an id in columns F and G. A row that cannot be read gets `error: ...` in F and is retried every run, so fix it and it imports on the next sync. Once a row has an id it is never imported again, and editing it afterwards changes nothing; correct the row in `transactions` instead. Cash withdrawals count as money out under `cash`. Cash you later spend is invisible unless you log it here too, which would count it twice, so most people log only the withdrawal.

## Your own category rules (categories tab)

Add a tab named `categories` to the sheet with two columns: `match` and `category` (header row optional). Each run reads it before the rules file, so your rules win. Matching is case-insensitive and by substring, top to bottom.

| match | category |
| --- | --- |
| griya | grocery |
| j house | food |

The same run also fixes old rows: any outgoing transaction whose category is exactly `uncategorized` gets the category your rules now give it. Rows you edited by hand, or that already have a category, are never touched. A missing `categories` tab is fine. The category `income` is reserved, and bad rows are ignored with a warning. With `DRY_RUN=1` the changes print as `RECAT` lines and nothing is written.

## Run

```
go test ./...
DRY_RUN=1 go run ./cmd/bukbel     # reads Gmail and the sheet, prints what it would write, writes nothing
go run ./cmd/bukbel               # real run (needs the env vars above)
```

Schedule lives in `.github/workflows/sync.yml` (default every 30 min, plus manual trigger).

## BNI (wondr) parser

Sender: `wondr@bni.co.id`. Handles four types, all money out, currency `IDR`: **QRIS payments** (merchant = recipient), **transfers** (`Transfer ke <name>`), **e-wallet top-ups** (`Top-up GoPay`) and **Virtual Account payments** (`VA <label>`). The amount is the `Total`, so admin fees count as spending. Date and time (`WIB`/`WITA`/`WIT`) come from the email. The "E-Wallet Quick Access" activation notice goes to the `skipped` tab.

Not handled yet, on purpose: incoming money, and anything else from that address (promos, notices). They are not guessed at: they land in the `unparsed` tab with a short reason, so you see them and can send an example. Once a type is known and boring (an OTP, a promo), a parser can mark it as skipped instead.

The recipient line has the payer's name glued to its end after HTML-to-text conversion (the email puts them in two columns). The parser removes it using the name from the "Hai, <name>" greeting.

**Caveat:** the HTML fixture was reconstructed from a printed copy of a real email, not the raw HTML. Run `DRY_RUN=1 go run ./cmd/bukbel sync` on your real mail and check the `TX` lines (merchant, amount, time) before trusting it. If a merchant comes out wrong, use Gmail's "Show original" on that email and send me the redacted source.

## Adding a bank

1. Save 2-3 real emails into `internal/parser/testdata/` **after redacting** name, account numbers, balances.
2. Add `bank_<name>.go` implementing `Parser` and register it in `parser.go`.
3. Write table-driven tests against the testdata files first.

## Limitations

- Only sees what the bank emails. Cash and non-emailing accounts are invisible.
- Category is inferred from merchant keywords, so expect some `uncategorized` rows to fix by editing `config/categories.json`.
- Bank template changes break parsing. The `unparsed` tab is how you notice.
- GitHub cron can run late. Fine for accounting, not for real-time.
- Keep the repo private. Logs and testdata come from bank emails.
- The dashboard is only as private as your passphrase (see Privacy above).

## First-run checklist

1. Unzip, `go test ./...` (Go 1.24+).
2. Create the Gmail label `bukbel` and a filter that applies it to your bank's emails.
3. Google Cloud: enable Gmail API and Sheets API, publish the OAuth app **In production**, get the refresh token, create the service account, create the sheet with empty tabs `transactions`, `unparsed`, `skipped`, `summary`, and share it with the service account.
4. (Done for BNI QRIS.) Send redacted examples of other BNI email types you want tracked.
5. Local dry run with the env vars set: `DRY_RUN=1 go run ./cmd/bukbel sync`. Check the `TX`, `UNPARSE` and `SKIP` lines.
6. Real run: `go run ./cmd/bukbel sync`, then look at the sheet.
7. Build the `summary` tab formulas (the timestamp column is text like `2026-12-20T14:36:00+07:00`, so the month is `LEFT(B2,7)`).
8. Push to a **private** repo, add the secrets, trigger the `sync` workflow by hand once.
9. Optional dashboard: set `SITE_PASSPHRASE` (long and random), Settings -> Pages -> Source: GitHub Actions, run the workflow again.

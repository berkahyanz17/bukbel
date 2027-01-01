# CLAUDE.md

Project: **bukbel**. Reads bank transaction emails from Gmail, parses them, appends rows to a Google Sheet. See README.md for flow, layout, and sheet schema.

## Hard rules

- **Go stdlib only.** Do not add anything to `go.mod` `require`. If a task seems to need a library, find the stdlib way (`net/http`, `encoding/json`, `crypto/rsa`, `mime`, `regexp`, `time`). Ask before breaking this.
- **Never commit real bank data.** Test fixtures in `internal/parser/testdata/` must be redacted and fictional: no real names, emails, account or card numbers (including partial ones like the last digits), merchant or customer PANs, merchant and terminal ids, reference ids or RRNs, and no real merchant names or addresses (they show where the user goes). Keep only the shape: same labels, same layout, same number formats. Never paste a real email into code, tests, logs, or commit messages.
- **No secrets in the repo.** Credentials come from env vars only. Never print tokens or the service account key, including in debug logs.
- **Read-only on Gmail.** Scope is `gmail.readonly`. Never add code that sends, modifies, labels, or deletes mail. `internal/gmail` only issues GET requests, and a test enforces it.
- **Authenticate the sender.** `gmail.Message` carries `DKIMPass`, `SPFPass`, `DMARCPass` from Gmail's own (topmost) Authentication-Results header. `sync` must skip emails where neither DKIM nor DMARC passed, and report them in `unparsed`. Matching the From address alone is not enough, because it can be forged.
- **Sheets writes use `valueInputOption=RAW`.** Text from emails must never be evaluated as a formula. Do not switch to `USER_ENTERED`.
- **The program writes only to `transactions`, `unparsed` and `skipped`.** Never write to `summary`.
- **Never publish plaintext financial data.** Everything under `dist/` that contains transaction data must be the AES-GCM ciphertext from `internal/site`. GitHub Pages is public. Never commit `dist/`, never write payload JSON to disk unencrypted, never log it. `SITE_PASSPHRASE` is a secret like the others.
- **`web/index.html` makes no external requests.** No CDN scripts, fonts, analytics, or images. It must stay a single dependency-free file. Insert all data into the DOM with `textContent` / `createTextNode`, never `innerHTML`.

## Design rules

- **Idempotent.** The Gmail message id (`gmail.Message.ID`) is the dedup key, stored in column A of `transactions`, `unparsed` and `skipped`. Ids already there are never fetched again. Transactions are appended before the other tabs, so a crash mid-run means reprocessing, never duplicates. The runner keeps no state between runs.
- **Never drop an email silently.** Parse failure -> row in `unparsed` with the error, then continue with the next message. One bad email must not abort the run. A fetch error is the exception: that email is recorded nowhere, so the next run retries it, and the run exits non-zero.
- **Parser errors are fixed strings about the template**, for example `amount line not found`. Never put email text, amounts or names in an error: errors are logged and written to the sheet. Return `parser.Skip(reason)` for recognised non-transactions (OTP, promo).
- **Parsers leave `Result.Time` zero** only when the email has no timestamp; the pipeline then uses Gmail's received time.
- **Money is `int64` hundredths for every currency.** Bank parsers call `ParseAmount(..., 2)` so IDR 25,000 is stored as 2500000, and `bukbel site` always sets `scale` to 100. Never use float for amounts. `parser/money.go` is the only place that parses amount strings, and it must handle both `1.500.000,00` and `1,500,000.00` explicitly (locale passed in by the bank parser, not guessed).
- **Timestamps** are parsed in the configured `TZ` and written as RFC 3339.
- **Parsers match on the exact From address**, not a display name. Treat email content as untrusted input: bounded regexes, no `eval`-style behavior, no following links.
- **Interfaces at the edges.** `pipeline` depends on small interfaces for Gmail and Sheets so it can be tested with fakes. No network in unit tests.
- **Direction matters.** Skip or flag incoming money, refunds, failed/pending transactions, OTPs, and promos. Do not record them as spending.

## Site (dashboard) rules

- `internal/site/crypt.go` uses only `crypto/aes`, `crypto/cipher`, `crypto/pbkdf2` (Go 1.24+), `crypto/rand`. Fresh random 16-byte salt and 12-byte IV on every build. Iterations 600000 to match the page's `iter` field. Never reuse an IV.
- `Build` rejects weak passphrases before reading the sheet, refuses empty or root output dirs, and writes only `index.html`, `data.enc.json`, `.nojekyll`, `robots.txt`. `build_test.go` greps `dist/` for plaintext; keep that test passing. The `site` command logs counts only.
- Keep the payload contract in README.md in sync with `web/index.html` and `internal/site/build.go`. Changing one means changing all three plus the test.
- `crypt_test.go` must include a round trip and a check that a wrong passphrase fails. Do not weaken or remove the auth tag check.
- Chart rules for `web/index.html`: one series color (`--series-1`), thin marks (<= 24px bars, 4px rounded data end), hairline solid gridlines, tooltips on hover and focus, a table view for every chart, light and dark both defined. Do not add a second y-axis or more hues.
- Preview with `?demo` (fake deterministic data). Check light, dark and a 390px viewport after any visual change.

## Conventions

- Layout is fixed by README.md. Put new code in the existing packages. New banks go in `internal/parser/bank_<name>.go`.
- Table-driven tests, fixtures from `testdata/`. Write the failing test for a new template before the parser.
- Errors: wrap with `fmt.Errorf("...: %w", err)`, lowercase messages, no panics outside `main`.
- Logging: stdlib `log/slog` to stderr. Log message IDs and counts, never email bodies or amounts together with merchant names.
- Keep functions small and files focused. No global mutable state.
- Comments explain why, not what.

## Commands

```
go build ./...
go vet ./...
go test ./...
DRY_RUN=1 go run ./cmd/bukbel    # reads Gmail and the sheet, prints what it would write, writes nothing
go run ./cmd/bukbel site -out dist   # build encrypted dashboard (needs SHEET_ID, GOOGLE_SA_KEY_JSON, SITE_PASSPHRASE)
(cd web && python3 -m http.server 8000)   # then open /?demo
gofmt -l .                         # must print nothing
```

Run `go vet`, `gofmt -l .` and `go test ./...` before calling any change done.

## Config (env)

`GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET`, `GOOGLE_OAUTH_REFRESH_TOKEN`, `GOOGLE_SA_KEY_JSON`, `SHEET_ID` (required for sync). `SITE_PASSPHRASE` (required for `site`). `GMAIL_LABEL` (default `bukbel`), `TZ` (default `Asia/Jakarta`), `LOOKBACK_DAYS` (default 30), `DRY_RUN` (optional).

## Gotchas

- Sheets reads use `UNFORMATTED_VALUE`. Formatted reads turn `25000` into `"25,000"` and break parsing.
- `httpx` retries only network errors, 429 and 5xx. Callers can `errors.As` to `*httpx.StatusError` for the code. Error text must never contain tokens, refresh tokens, or key material; `auth` tests check this.
- The service account `token_uri` is restricted to Google https hosts because the signed JWT is sent there.
- Tests that need HTTP use `httptest` servers. No test may touch the real network.

- OAuth app must be "In production" or refresh tokens die after 7 days.
- The spreadsheet must be shared with the service account's email or Sheets calls return 403/404.
- Gmail message bodies are base64url, often multipart with HTML only. Decode in `gmail/decode.go`, convert HTML to text there, and keep parsers working on plain text.
- Bank templates change without notice. A spike in `unparsed` rows means a template changed.

- `.env` is loaded by `internal/config/dotenv.go` (stdlib, no expansion, real env wins). Only `.env.example` (no values) may be committed. Parse errors must never echo the offending line.

- Category edits: the program may only overwrite a transactions cell in column G whose value is exactly `uncategorized` (outgoing rows). Never touch user-edited cells. The `categories` and `summary` tabs belong to the user; the program only reads `categories`. The `manual` tab is user input: the program reads A-E and writes only F (status) and G (id) of rows it imported. A row with an id in G is never imported again.

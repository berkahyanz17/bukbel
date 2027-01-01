package sheets

import (
	"strings"
	"time"
	"unicode/utf8"

	"bukbel/internal/model"
)

// Tab names. The program appends to Transactions, Unparsed and Skipped, and
// only edits the category cell of uncategorized transactions. The Summary
// and Categories tabs belong to the user.
const (
	TabTransactions = "transactions"
	TabUnparsed     = "unparsed"
	TabSkipped      = "skipped"
	TabCategories   = "categories" // user-owned: match, category
	TabManual       = "manual"     // user-owned input: money that never reaches your email
)

// ManualHeader is the header row of the manual tab. You fill columns A-E;
// the program writes F (status) and G (id) when it has imported a row.
var ManualHeader = []any{"date", "amount", "type", "note", "category", "status", "id"}

// TransactionsHeader is the header row of the transactions tab.
var TransactionsHeader = []any{"gmail_id", "timestamp", "amount", "currency", "direction", "merchant", "category", "bank"}

// UnparsedHeader is the header row of the unparsed tab.
var UnparsedHeader = []any{"gmail_id", "received_at", "from", "subject", "error"}

// SkippedHeader is the header row of the skipped tab (emails recognised as
// not being transactions, such as OTPs and promotions).
var SkippedHeader = []any{"gmail_id", "received_at", "reason"}

const maxCell = 200

// TransactionRow renders a transaction as a sheet row. Column A must stay
// the message id: dedup reads it.
func TransactionRow(tx model.Transaction) []any {
	return []any{
		tx.GmailID,
		tx.Time.Format(time.RFC3339),
		tx.Amount,
		tx.Currency,
		string(tx.Direction),
		clip(tx.Merchant),
		tx.Category,
		tx.Bank,
	}
}

// UnparsedRow renders a failed email as a sheet row.
func UnparsedRow(messageID string, received time.Time, from, subject, errMsg string) []any {
	return []any{messageID, received.Format(time.RFC3339), clip(from), clip(subject), clip(errMsg)}
}

// SkippedRow renders a recognised non-transaction email as a sheet row.
func SkippedRow(gmailID string, received time.Time, reason string) []any {
	return []any{gmailID, received.Format(time.RFC3339), clip(reason)}
}

// clip bounds text taken from emails so one huge field cannot bloat a cell.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxCell {
		return s
	}
	cut := s[:maxCell]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

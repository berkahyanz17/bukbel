// Package model holds the types shared between packages.
package model

import "time"

// Direction says whether money left or entered the account.
type Direction string

const (
	Out Direction = "out"
	In  Direction = "in"
)

// Transaction is one parsed bank email.
type Transaction struct {
	GmailID   string    // Gmail's own message id, the dedup key
	Time      time.Time // already in the configured TZ
	Amount    int64     // always positive, in minor units; Direction carries the sign
	Currency  string    // e.g. "IDR"
	Direction Direction
	Merchant  string
	Category  string
	Bank      string // name of the parser that produced it
}

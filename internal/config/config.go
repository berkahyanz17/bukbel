// Package config reads settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	defaultLabel = "bukbel"
	defaultTZ    = "Asia/Jakarta"

	defaultLookbackDays = 30
	maxLookbackDays     = 3650
)

// Config holds everything read from the environment.
type Config struct {
	OAuthClientID         string
	OAuthClientSecret     string
	OAuthRefreshToken     string
	ServiceAccountKey     string // full JSON key
	ServiceAccountKeyFile string // path to the JSON key, used when the JSON itself is unset
	SheetID               string
	GmailLabel            string
	Location              *time.Location
	DryRun                bool
	SitePassphrase        string
	LookbackDays          int // only emails newer than this are considered; 0 = all
}

// Load reads the environment through getenv (os.Getenv in production).
// It only fails on malformed optional values; use ValidateSync or
// ValidateSite to check that the required ones are present.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		OAuthClientID:         getenv("GOOGLE_OAUTH_CLIENT_ID"),
		OAuthClientSecret:     getenv("GOOGLE_OAUTH_CLIENT_SECRET"),
		OAuthRefreshToken:     getenv("GOOGLE_OAUTH_REFRESH_TOKEN"),
		ServiceAccountKey:     getenv("GOOGLE_SA_KEY_JSON"),
		ServiceAccountKeyFile: getenv("GOOGLE_SA_KEY_FILE"),
		SheetID:               getenv("SHEET_ID"),
		GmailLabel:            getenv("GMAIL_LABEL"),
		SitePassphrase:        getenv("SITE_PASSPHRASE"),
		DryRun:                truthy(getenv("DRY_RUN")),
	}
	if c.GmailLabel == "" {
		c.GmailLabel = defaultLabel
	}
	tz := getenv("TZ")
	if tz == "" {
		tz = defaultTZ
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Config{}, fmt.Errorf("load TZ %q: %w", tz, err)
	}
	c.Location = loc

	c.LookbackDays = defaultLookbackDays
	if v := strings.TrimSpace(getenv("LOOKBACK_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxLookbackDays {
			return Config{}, fmt.Errorf("LOOKBACK_DAYS must be an integer from 0 to %d", maxLookbackDays)
		}
		c.LookbackDays = n
	}
	return c, nil
}

// ValidateSync checks the settings needed by `bukbel sync`.
func (c Config) ValidateSync() error {
	return missing(map[string]string{
		"GOOGLE_OAUTH_CLIENT_ID":                   c.OAuthClientID,
		"GOOGLE_OAUTH_CLIENT_SECRET":               c.OAuthClientSecret,
		"GOOGLE_OAUTH_REFRESH_TOKEN":               c.OAuthRefreshToken,
		"GOOGLE_SA_KEY_JSON or GOOGLE_SA_KEY_FILE": c.ServiceAccountKey,
		"SHEET_ID": c.SheetID,
	})
}

// ValidateSite checks the settings needed by `bukbel site`.
func (c Config) ValidateSite() error {
	return missing(map[string]string{
		"GOOGLE_SA_KEY_JSON or GOOGLE_SA_KEY_FILE": c.ServiceAccountKey,
		"SHEET_ID":        c.SheetID,
		"SITE_PASSPHRASE": c.SitePassphrase,
	})
}

func missing(vals map[string]string) error {
	var names []string
	for k, v := range vals {
		if strings.TrimSpace(v) == "" {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sortStrings(names)
	return errors.New("missing required env: " + strings.Join(names, ", "))
}

// sortStrings is a tiny insertion sort so error text is stable without
// importing sort for three or four names.
func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

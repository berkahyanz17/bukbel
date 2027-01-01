// Command bukbel syncs bank emails into a Google Sheet and builds the
// encrypted dashboard.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"time"

	"bukbel/internal/auth"
	"bukbel/internal/category"
	"bukbel/internal/config"
	"bukbel/internal/gmail"
	"bukbel/internal/httpx"
	"bukbel/internal/parser"
	"bukbel/internal/pipeline"
	"bukbel/internal/sheets"
	"bukbel/internal/site"
	"bukbel/web"
)

const (
	sheetsScope = "https://www.googleapis.com/auth/spreadsheets"
	runTimeout  = 10 * time.Minute
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], log); err != nil {
		log.Error("failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, log *slog.Logger) error {
	cmd := "sync"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	if err := config.LoadDotEnv(".env", os.LookupEnv, os.Setenv); err != nil {
		return err
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	if err := cfg.ResolveKeyFile(os.ReadFile); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	switch cmd {
	case "sync":
		return runSync(ctx, cfg, args, log)
	case "site":
		return runSite(ctx, cfg, args, log)
	default:
		return fmt.Errorf("unknown command %q (use sync or site)", cmd)
	}
}

func runSync(ctx context.Context, cfg config.Config, args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	catPath := fs.String("categories", "config/categories.json", "category rules file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Even a dry run reads Gmail and the sheet, so credentials are required.
	if err := cfg.ValidateSync(); err != nil {
		return err
	}

	f, err := os.Open(*catPath)
	if err != nil {
		return fmt.Errorf("open category rules: %w", err)
	}
	cats, err := category.Load(f)
	f.Close()
	if err != nil {
		return err
	}
	parsers, err := parser.Default()
	if err != nil {
		return err
	}

	doer := httpx.Default()
	sa, err := auth.NewServiceAccount([]byte(cfg.ServiceAccountKey), sheetsScope)
	if err != nil {
		return err
	}
	sa.Doer = doer
	oauth := &auth.OAuth{
		ClientID: cfg.OAuthClientID, ClientSecret: cfg.OAuthClientSecret,
		RefreshToken: cfg.OAuthRefreshToken, Doer: doer,
	}
	p := &pipeline.Pipeline{
		Mail:    &gmail.Client{Doer: doer, Tokens: oauth},
		Store:   &sheets.Client{Doer: doer, Tokens: sa, SheetID: cfg.SheetID},
		Parsers: parsers,
		Cats:    cats,
		Label:   cfg.GmailLabel, Lookback: cfg.LookbackDays,
		Loc: cfg.Location, DryRun: cfg.DryRun, Log: log,
	}
	if cfg.DryRun {
		p.Out = os.Stdout
	}

	res, runErr := p.Run(ctx)
	// Written even when the run failed part-way: rows may already be in the sheet.
	// "added" also counts manual and re-categorized rows, so the dashboard rebuilds for them.
	if err := githubOutput("added", strconv.Itoa(res.Added+res.Recategorized+res.Manual)); err != nil {
		log.Warn("could not write GITHUB_OUTPUT", "err", err)
	}
	return runErr
}

// githubOutput appends name=value to the file named by $GITHUB_OUTPUT, if set.
func githubOutput(name, value string) error {
	path := os.Getenv("GITHUB_OUTPUT")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s=%s\n", name, value)
	return err
}

func runSite(ctx context.Context, cfg config.Config, args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("site", flag.ContinueOnError)
	out := fs.String("out", "dist", "output directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cfg.ValidateSite(); err != nil {
		return err
	}
	sa, err := auth.NewServiceAccount([]byte(cfg.ServiceAccountKey), sheetsScope)
	if err != nil {
		return err
	}
	doer := httpx.Default()
	sa.Doer = doer
	rd := &sheets.Client{Doer: doer, Tokens: sa, SheetID: cfg.SheetID}
	st, err := site.Build(ctx, rd, *out, cfg.SitePassphrase, time.Now().In(cfg.Location), web.IndexHTML, site.WithSheetURL(cfg.SheetID),
		site.WithRepo(os.Getenv("GITHUB_REPOSITORY")))
	if err != nil {
		return err
	}
	// counts only: no amounts, merchants or dates
	log.Info("site built", "out", *out, "rows", st.Rows, "included", st.Included,
		"bad_rows", st.BadRows, "other_currency", st.OtherCurrency, "currency", st.Currency)
	if st.BadRows > 0 {
		log.Warn("some rows could not be read and were left out", "count", st.BadRows)
	}
	return nil
}

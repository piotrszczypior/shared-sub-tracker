package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"shared-sub-tracker/internal/bank"
	"shared-sub-tracker/internal/config"
	"shared-sub-tracker/internal/matcher"
	"shared-sub-tracker/internal/notifier"
)

const (
	ModeRemind     = "remind"
	ModeAlertAdmin = "alert-admin"
	ModeDump       = "dump"
	ModeAuth       = "auth"
)

type Options struct {
	Mode             string
	DryRun           bool
	Disabled         bool
	Month            string
	ConfigPath       string
	ExplicitConfig   bool
	MessagesPath     string
	ExplicitMessages bool
	RedirectURL      string
	ASPSP            string
	Country          string
	AuthCode         string
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer, now func() time.Time, httpClient *http.Client) int {
	if err := config.LoadDotEnv(".env"); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	opts, err := parseFlags(args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	settings := config.LoadSettings()
	if opts.Disabled || settings.Disabled {
		fmt.Fprintf(stderr, "mode=%s disabled=true skipped=true\n", opts.Mode)
		return 0
	}

	if opts.Mode == ModeAuth {
		return runAuth(ctx, opts, settings, os.Stdin, stdout, stderr, now, httpClient)
	}

	startDate, endDate, monthLabel, err := matcher.DateRange(opts.Month, now())
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	if err := settings.ValidateBank(); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	var cfg *config.Config
	var messages config.Messages
	if opts.Mode != ModeDump {
		cfg, err = config.Load(opts.ConfigPath, opts.ExplicitConfig, settings.MembersConfigYAML)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		messages, err = config.LoadMessages(opts.MessagesPath, opts.ExplicitMessages, settings.MessagesConfigYAML)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := settings.ValidateAdminPhone(); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if !opts.DryRun {
			if err := settings.ValidateGist(); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
	}

	privateKeyPEM, err := settings.ResolveEnableBankingPrivateKey()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	bankClient, err := bank.NewClient(
		settings.EnableBankingBaseURL,
		settings.EnableBankingAppID,
		privateKeyPEM,
		httpClient,
		now,
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: initialize bank client: %v\n", err)
		return 1
	}

	booked, err := bankClient.FetchBookedTransactions(ctx, settings.AccountUID, startDate, endDate)
	if err != nil {
		if consentErr, ok := bank.IsConsentExpired(err); ok {
			return handleConsentExpired(ctx, opts, settings, messages, consentErr, stdout, stderr, httpClient)
		}
		fmt.Fprintf(stderr, "error: fetch bank transactions: %v\n", err)
		return 1
	}

	incoming := matcher.FilterIncoming(booked, startDate, endDate)

	switch opts.Mode {
	case ModeDump:
		return runDump(incoming, monthLabel, stdout, stderr)
	case ModeRemind:
		report := matcher.Evaluate(cfg.Members, incoming, monthLabel)
		reminders := notifier.BuildMemberReminders(report.Month, report.Unpaid, messages)
		return deliverReminders(ctx, opts, settings, report, reminders, stdout, stderr, httpClient)
	case ModeAlertAdmin:
		report := matcher.Evaluate(cfg.Members, incoming, monthLabel)
		reminders := notifier.BuildAdminAlert(settings.AdminPhone, report.Month, report.Unpaid, messages)
		return deliverReminders(ctx, opts, settings, report, reminders, stdout, stderr, httpClient)
	default:
		fmt.Fprintf(stderr, "error: unsupported mode %q\n", opts.Mode)
		return 2
	}
}

func parseFlags(args []string, stderr io.Writer) (Options, error) {
	fs := flag.NewFlagSet("shared-sub-tracker", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var opts Options
	fs.StringVar(&opts.Mode, "mode", "", "Execution mode: remind, alert-admin, dump, or auth")
	fs.BoolVar(&opts.DryRun, "dry-run", false, "Run matching logic and print payload without updating the Gist")
	fs.BoolVar(&opts.Disabled, "disabled", false, "Disable execution and exit without calling external APIs")
	fs.StringVar(&opts.Month, "month", "", "Target month override in YYYY-MM format")
	fs.StringVar(&opts.ConfigPath, "config", "config.yaml", "Path to members configuration YAML file")
	fs.StringVar(&opts.MessagesPath, "messages", "messages.yaml", "Path to message templates YAML file")
	fs.StringVar(&opts.RedirectURL, "redirect-url", "", "Redirect URL configured in Enable Banking (for --mode auth)")
	fs.StringVar(&opts.ASPSP, "aspsp", "Revolut", "Bank ASPSP name (for --mode auth)")
	fs.StringVar(&opts.Country, "country", "PL", "Bank ASPSP country code (for --mode auth)")
	fs.StringVar(&opts.AuthCode, "code", "", "Authorization code or full redirect URL (for --mode auth)")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config":
			opts.ExplicitConfig = true
		case "messages":
			opts.ExplicitMessages = true
		}
	})

	switch opts.Mode {
	case ModeRemind, ModeAlertAdmin, ModeDump, ModeAuth:
		return opts, nil
	case "":
		return opts, fmt.Errorf("--mode is required (remind, alert-admin, dump, or auth)")
	default:
		return opts, fmt.Errorf("invalid --mode %q: must be remind, alert-admin, dump, or auth", opts.Mode)
	}
}

func runAuth(
	ctx context.Context,
	opts Options,
	settings config.Settings,
	stdin io.Reader,
	stdout, stderr io.Writer,
	now func() time.Time,
	httpClient *http.Client,
) int {
	if err := settings.ValidateAuth(); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	privateKeyPEM, err := settings.ResolveEnableBankingPrivateKey()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	bankClient, err := bank.NewClient(
		settings.EnableBankingBaseURL,
		settings.EnableBankingAppID,
		privateKeyPEM,
		httpClient,
		now,
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: initialize bank client: %v\n", err)
		return 1
	}

	code := extractAuthCode(opts.AuthCode)
	if code == "" {
		redirectURL := strings.TrimSpace(opts.RedirectURL)
		if redirectURL == "" {
			redirectURL = settings.EnableBankingRedirectURL
		}
		if redirectURL == "" {
			redirectURL = "http://localhost:8080/callback"
		}

		authURL, err := bankClient.StartAuthorization(ctx, opts.ASPSP, opts.Country, redirectURL)
		if err != nil {
			fmt.Fprintf(stderr, "error: start authorization: %v\n", err)
			return 1
		}

		fmt.Fprintf(stderr, "Open this URL in your browser and authorize %s (%s):\n%s\n\nPaste the full redirect URL (or just the code parameter) and press Enter: ", opts.ASPSP, opts.Country, authURL)
		reader := bufio.NewReader(stdin)
		line, err := reader.ReadString('\n')
		if err != nil && len(strings.TrimSpace(line)) == 0 {
			fmt.Fprintf(stderr, "error: read authorization code: %v\n", err)
			return 1
		}
		code = extractAuthCode(line)
		if code == "" {
			fmt.Fprintf(stderr, "error: empty authorization code\n")
			return 1
		}
	}

	sessionID, accounts, err := bankClient.CreateSession(ctx, code)
	if err != nil {
		fmt.Fprintf(stderr, "error: create session: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "session_id: %s\n", sessionID)
	for _, acc := range accounts {
		fmt.Fprintf(stdout, "ACCOUNT_UID=%s  currency=%s  iban=%s  name=%s\n", acc.UID, acc.Currency, acc.AccountID.IBAN, acc.Name)
	}
	return 0
}

func extractAuthCode(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, err := url.Parse(trimmed); err == nil {
		if q := strings.TrimSpace(parsed.Query().Get("code")); q != "" {
			return q
		}
	}
	return trimmed
}

func handleConsentExpired(
	ctx context.Context,
	opts Options,
	settings config.Settings,
	messages config.Messages,
	consentErr *bank.ConsentExpiredError,
	stdout, stderr io.Writer,
	httpClient *http.Client,
) int {
	fmt.Fprintf(stderr, "urgent: %v\n", consentErr)

	if settings.AdminPhone == "" {
		fmt.Fprintf(stderr, "error: ADMIN_PHONE not configured; cannot prepare consent expiration alert\n")
		return 1
	}
	if messages.ConsentExpired == "" {
		fmt.Fprintf(stderr, "error: consent_expired message template not configured; cannot prepare consent expiration alert\n")
		return 1
	}

	alert := notifier.BuildConsentExpiredAlert(settings.AdminPhone, consentErr.StatusCode, messages)
	if opts.DryRun {
		if err := writeRemindersJSON(stdout, alert); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "dry_run=true consent_alert_prepared=true\n")
		return 1
	}

	if err := settings.ValidateGist(); err != nil {
		fmt.Fprintf(stderr, "error: cannot publish consent expiration alert: %v\n", err)
		return 1
	}

	gistClient := notifier.NewGistClient(
		settings.GitHubAPIBaseURL,
		settings.GistID,
		settings.GistToken,
		settings.GistFilename,
		httpClient,
	)
	if err := gistClient.Publish(ctx, alert); err != nil {
		fmt.Fprintf(stderr, "error: publish consent expiration alert: %v\n", err)
		return 1
	}

	fmt.Fprintf(stderr, "consent_alert_published=true\n")
	return 1
}

func runDump(incoming []bank.Transaction, monthLabel string, stdout, stderr io.Writer) int {
	rawList := make([]json.RawMessage, 0, len(incoming))
	for _, tx := range incoming {
		if len(tx.Raw) > 0 {
			rawList = append(rawList, tx.Raw)
			continue
		}
		encoded, err := json.Marshal(tx)
		if err != nil {
			fmt.Fprintf(stderr, "error: marshal transaction: %v\n", err)
			return 1
		}
		rawList = append(rawList, encoded)
	}

	output, err := json.MarshalIndent(rawList, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "error: marshal dump output: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(output))
	fmt.Fprintf(stderr, "mode=dump month=%s incoming_transactions=%d\n", monthLabel, len(rawList))
	return 0
}

func deliverReminders(
	ctx context.Context,
	opts Options,
	settings config.Settings,
	report matcher.Report,
	reminders []notifier.Reminder,
	stdout, stderr io.Writer,
	httpClient *http.Client,
) int {
	if opts.DryRun {
		if err := writeRemindersJSON(stdout, reminders); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(
			stderr,
			"mode=%s month=%s dry_run=true paid=%d unpaid=%d reminders=%d\n",
			opts.Mode,
			report.Month,
			len(report.Paid),
			len(report.Unpaid),
			len(reminders),
		)
		return 0
	}

	gistClient := notifier.NewGistClient(
		settings.GitHubAPIBaseURL,
		settings.GistID,
		settings.GistToken,
		settings.GistFilename,
		httpClient,
	)
	if err := gistClient.Publish(ctx, reminders); err != nil {
		fmt.Fprintf(stderr, "error: publish reminders to gist: %v\n", err)
		return 1
	}

	fmt.Fprintf(
		stderr,
		"mode=%s month=%s dry_run=false paid=%d unpaid=%d reminders=%d gist_updated=true\n",
		opts.Mode,
		report.Month,
		len(report.Paid),
		len(report.Unpaid),
		len(reminders),
	)
	return 0
}

func writeRemindersJSON(w io.Writer, reminders []notifier.Reminder) error {
	payload, err := notifier.MarshalReminders(reminders)
	if err != nil {
		return fmt.Errorf("marshal reminders: %w", err)
	}
	_, err = fmt.Fprintln(w, string(payload))
	return err
}

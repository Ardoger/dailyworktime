package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/store"
)

const adminUsage = "usage: dailyworktime admin create --email X | list | reset-password --email X | " +
	"set-telegram EMAIL TELEGRAM_USER_ID\n" +
	"the password is read from stdin (a prompt without echo on a terminal), never from the arguments"

// passwordReader returns the new password; confirm asks twice on a terminal.
type passwordReader func(confirm bool) (string, error)

// adminArgs is a parsed admin command line.
type adminArgs struct {
	sub            string
	email          string
	telegramUserID int64
}

func parseAdminArgs(args []string) (adminArgs, error) {
	if len(args) == 0 {
		return adminArgs{}, errors.New(adminUsage)
	}
	a := adminArgs{sub: args[0]}
	if a.sub == "set-telegram" {
		// Positional: set-telegram EMAIL TELEGRAM_USER_ID.
		if len(args) != 3 || strings.TrimSpace(args[1]) == "" {
			return adminArgs{}, errors.New(adminUsage)
		}
		id, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || id <= 0 {
			return adminArgs{}, errors.New("TELEGRAM_USER_ID must be a positive number (the id the bot sees, not the @username)")
		}
		a.email, a.telegramUserID = args[1], id
		return a, nil
	}
	fs := flag.NewFlagSet("admin "+a.sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch a.sub {
	case "create", "reset-password":
		fs.StringVar(&a.email, "email", "", "admin email")
	case "list":
	default:
		return adminArgs{}, fmt.Errorf("unknown admin command %q\n%s", a.sub, adminUsage)
	}
	if err := fs.Parse(args[1:]); err != nil {
		// Never echo the arguments: someone may have typed a password there.
		return adminArgs{}, errors.New(adminUsage)
	}
	if fs.NArg() > 0 || (a.sub != "list" && strings.TrimSpace(a.email) == "") {
		return adminArgs{}, errors.New(adminUsage)
	}
	return a, nil
}

func runAdmin(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	a, err := parseAdminArgs(args)
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	return adminMain(ctx, store.New(pool), a, stdinPassword(os.Stdin, os.Stderr), stdout)
}

// adminMain runs a parsed admin command. Each change is written to the audit
// log without an admin id (it comes from the server console).
func adminMain(ctx context.Context, st *store.Store, a adminArgs, readPassword passwordReader, stdout io.Writer) error {
	svc := auth.New(st)
	switch a.sub {
	case "list":
		admins, err := st.ListAdmins(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tEMAIL\tTELEGRAM\tCREATED")
		for _, ad := range admins {
			tg := "-"
			if ad.TelegramUserID != nil {
				tg = strconv.FormatInt(*ad.TelegramUserID, 10)
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", ad.ID, ad.Email, tg, ad.CreatedAt.UTC().Format(time.RFC3339))
		}
		return tw.Flush()

	case "create":
		password, err := readPassword(true)
		if err != nil {
			return err
		}
		ad, err := svc.CreateAdmin(ctx, a.email, password)
		if errors.Is(err, store.ErrDuplicate) {
			return errors.New("an admin with that email already exists")
		}
		if err != nil {
			return err
		}
		if err := st.RecordAudit(ctx, store.AuditEntry{Action: "admin.create", Target: ad.Email}); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "admin %d created: %s\n", ad.ID, ad.Email)
		return err

	case "reset-password":
		password, err := readPassword(true)
		if err != nil {
			return err
		}
		ad, err := svc.ResetAdminPassword(ctx, a.email, password)
		if errors.Is(err, store.ErrNotFound) {
			return errors.New("no admin with that email")
		}
		if err != nil {
			return err
		}
		if err := st.RecordAudit(ctx, store.AuditEntry{Action: "admin.reset_password", Target: ad.Email}); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "password of admin %d changed; its sessions were closed\n", ad.ID)
		return err

	case "set-telegram":
		email, err := auth.NormalizeEmail(a.email)
		if err != nil {
			return errors.New("invalid email")
		}
		ad, err := st.SetAdminTelegramUser(ctx, email, a.telegramUserID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return errors.New("no admin with that email")
		case errors.Is(err, store.ErrDuplicate):
			return errors.New("another admin already has that Telegram user")
		case err != nil:
			return err
		}
		if err := st.RecordAudit(ctx, store.AuditEntry{
			Action: "admin.set_telegram", Target: ad.Email, Detail: map[string]any{"telegram_user_id": a.telegramUserID},
		}); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "admin %d (%s) now uses Telegram user %d\n", ad.ID, ad.Email, a.telegramUserID)
		return err
	}
	return errors.New(adminUsage)
}

// stdinPassword prompts without echo when in is a terminal and otherwise
// reads the first line (for scripts: printf '%s\n' "$PW" | dailyworktime ...).
func stdinPassword(in *os.File, prompt io.Writer) passwordReader {
	return func(confirm bool) (string, error) {
		fd := int(in.Fd()) // #nosec G115 -- a file descriptor fits in an int
		if !term.IsTerminal(fd) {
			return readPasswordLine(in)
		}
		ask := func(label string) (string, error) {
			fmt.Fprint(prompt, label)
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(prompt)
			return string(b), err
		}
		p, err := ask("New password: ")
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if confirm {
			again, err := ask("Repeat it: ")
			if err != nil {
				return "", fmt.Errorf("read password: %w", err)
			}
			if again != p {
				return "", errors.New("the passwords do not match")
			}
		}
		return p, nil
	}
}

// readPasswordLine reads one line of at most 4 KiB.
func readPasswordLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 4<<10)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read password: %w", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("no password on stdin")
	}
	return line, nil
}

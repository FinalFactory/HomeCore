package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/db"
)

func runAuthCLI(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printAuthCLIUsage()
		return 0
	}

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = "postgres://homecore:homecore@localhost:5432/homecore?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, databaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect postgres: %v\n", err)
		return 1
	}
	defer pool.Close()

	svc := auth.NewService(pool)

	switch args[0] {
	case "list-users":
		users, err := svc.ListUsers(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "list users: %v\n", err)
			return 1
		}
		if len(users) == 0 {
			fmt.Println("No users registered yet (first-run setup is open).")
			return 0
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "USERNAME\tDISPLAY NAME\tROLE\tPASSWORD\tPASSKEYS\tCREATED")
		for _, u := range users {
			pw := "no"
			if u.HasPassword {
				pw = "yes"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n",
				u.Username, u.DisplayName, u.Role, pw, u.PasskeyCount, u.CreatedAt.Format(time.RFC3339))
		}
		_ = tw.Flush()
		return 0

	case "reset-passkey", "recovery-token":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		username := fs.String("username", "", "username to recover (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*username) == "" {
			fmt.Fprintln(os.Stderr, "error: --username is required (run 'homecore auth list-users' to see usernames)")
			return 2
		}
		tok, u, err := svc.CreateRecoveryToken(ctx, *username)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create recovery token: %v\n", err)
			return 1
		}
		baseURL := firstAllowedOrigin()
		fmt.Printf("One-time passkey recovery token created for %s (%s) — valid for 15 minutes:\n\n", u.DisplayName, u.Username)
		if baseURL != "" {
			fmt.Printf("  %s/?recovery=%s\n\n", baseURL, tok)
		} else {
			fmt.Printf("  ?recovery=%s\n\n", tok)
		}
		fmt.Println("Open this link in your browser to register a new Passkey (and optionally clear lost passkeys).")
		return 0

	case "reset-password":
		fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
		username := fs.String("username", "", "username to reset (required)")
		password := fs.String("password", "", "new password (leave empty to auto-generate a strong temporary password)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*username) == "" {
			fmt.Fprintln(os.Stderr, "error: --username is required")
			return 2
		}
		pw, err := svc.ResetPasswordByUsername(ctx, *username, *password)
		if err != nil {
			fmt.Fprintf(os.Stderr, "reset password: %v\n", err)
			return 1
		}
		fmt.Printf("Password updated for %q and all existing sessions revoked.\n", strings.ToLower(strings.TrimSpace(*username)))
		if *password == "" {
			fmt.Printf("Temporary password: %s\n", pw)
		}
		return 0

	case "clear-passkeys":
		fs := flag.NewFlagSet("clear-passkeys", flag.ContinueOnError)
		username := fs.String("username", "", "username whose passkeys should be removed (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*username) == "" {
			fmt.Fprintln(os.Stderr, "error: --username is required")
			return 2
		}
		n, err := svc.ClearPasskeysByUsername(ctx, *username)
		if err != nil {
			fmt.Fprintf(os.Stderr, "clear passkeys: %v\n", err)
			return 1
		}
		fmt.Printf("Removed %d passkey(s) for %q and revoked all active sessions.\n", n, strings.ToLower(strings.TrimSpace(*username)))
		fmt.Println("Tip: run 'homecore auth reset-passkey --username <user>' or 'reset-password' to regain access.")
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown auth command %q\n\n", args[0])
		printAuthCLIUsage()
		return 2
	}
}

func firstAllowedOrigin() string {
	for _, part := range strings.Split(os.Getenv("HOMECORE_ALLOWED_ORIGINS"), ",") {
		p := strings.TrimRight(strings.TrimSpace(part), "/")
		if p != "" {
			return p
		}
	}
	return ""
}

func printAuthCLIUsage() {
	fmt.Println(`HomeCore Auth & Recovery CLI

Usage:
  homecore auth list-users
  homecore auth reset-passkey  --username <user>
  homecore auth reset-password --username <user> [--password <new-password>]
  homecore auth clear-passkeys --username <user>

Examples (inside Docker):
  docker exec -it homecore-core-1 /app/homecore auth list-users
  docker exec -it homecore-core-1 /app/homecore auth reset-passkey --username florian`)
}

package gotail

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/gotailhq/gotails/core/auth"
	"github.com/gotailhq/gotails/core/page"
	"github.com/gotailhq/gotails/core/rbac"
	"github.com/gotailhq/gotails/core/search"
)

// SetupFunc builds the application for one command invocation: register page
// types and snippets, create the App, run any app-specific setup (seeding,
// data migrations), and return the App. It runs once per command, so every
// command operates on the real application database and models.
type SetupFunc func(cfg Config) (*App, error)

// LoadConfig reads config.yaml from the working directory (or ./config)
// with environment-variable overrides: DATABASE_URL, SITE_NAME, SECRET_KEY,
// MEDIA_DIR, BASE_URL. A missing file is fine; defaults apply.
func LoadConfig() Config {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yaml")
	v.AddConfigPath(".")
	v.AddConfigPath("config")
	_ = v.ReadInConfig() // missing file is fine; env vars still apply

	v.SetEnvPrefix("")
	v.AutomaticEnv()
	v.BindEnv("database_url", "DATABASE_URL")
	v.BindEnv("site_name", "SITE_NAME")
	v.BindEnv("secret_key", "SECRET_KEY")
	v.BindEnv("media_dir", "MEDIA_DIR")
	v.BindEnv("base_url", "BASE_URL")

	cfg := Config{
		DatabaseURL: v.GetString("database_url"),
		SiteName:    v.GetString("site_name"),
		SecretKey:   v.GetString("secret_key"),
		MediaDir:    v.GetString("media_dir"),
		BaseURL:     v.GetString("base_url"),
	}
	if cfg.SiteName == "" {
		cfg.SiteName = "GoTail"
	}
	return cfg
}

// RunCLI dispatches GoTail subcommands for a project's main package — the
// Go equivalent of Django's manage.py. A project's main.go calls RunCLI with
// a setup function that registers its page types and snippets; every command
// then runs against that application:
//
//	runserver [--addr :8080]  start the server (default when no subcommand)
//	createsuperuser          create an admin account (--email/--password/...)
//	rebuildindex             rebuild the search index
//	check                   validate config, database and permissions
//	shell                    interactive SQL REPL
func RunCLI(setup SetupFunc) error {
	root := &cobra.Command{
		Use:          "gotail",
		Short:        "GoTail CMS command-line tool",
		SilenceUsage: true,
	}

	var addr string
	runServer := &cobra.Command{
		Use:   "runserver",
		Short: "Start the development server",
		RunE: func(cmd *cobra.Command, args []string) error {
			app, done, err := buildApp(setup)
			if err != nil {
				return err
			}
			defer done()
			app.SetupAdmin()
			app.SetupSite()
			fmt.Fprintf(cmd.OutOrStdout(), "GoTail %s listening on %s (admin at /admin/)\n", app.cfg.SiteName, addr)
			return app.Run(addr)
		},
	}
	runServer.Flags().StringVar(&addr, "addr", ":8080", "listen address")

	var (
		suEmail    string
		suPassword string
		suFirst    string
		suLast     string
	)
	superuser := &cobra.Command{
		Use:   "createsuperuser",
		Short: "Create an admin (superuser) account",
		RunE: func(cmd *cobra.Command, args []string) error {
			in := bufio.NewScanner(os.Stdin)
			ask := func(prompt string) string {
				fmt.Fprintf(cmd.OutOrStdout(), "%s", prompt)
				if !in.Scan() {
					return ""
				}
				return strings.TrimSpace(in.Text())
			}
			email := suEmail
			if email == "" {
				email = ask("Email: ")
			}
			password := suPassword
			if password == "" {
				password = ask("Password: ")
			}
			first := suFirst
			if first == "" {
				first = ask("First name: ")
			}
			last := suLast
			if last == "" {
				last = ask("Last name: ")
			}
			if email == "" || password == "" {
				return fmt.Errorf("email and password are required")
			}
			app, done, err := buildApp(setup)
			if err != nil {
				return err
			}
			defer done()
			user, err := auth.CreateSuperuser(app.DB(), email, password, first, last)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "created superuser %s (id %d)\n", user.Email, user.ID)
			return nil
		},
	}
	superuser.Flags().StringVar(&suEmail, "email", "", "email address")
	superuser.Flags().StringVar(&suPassword, "password", "", "password")
	superuser.Flags().StringVar(&suFirst, "first-name", "", "first name")
	superuser.Flags().StringVar(&suLast, "last-name", "", "last name")

	rebuildIndex := &cobra.Command{
		Use:   "rebuildindex",
		Short: "Rebuild the search index",
		RunE: func(cmd *cobra.Command, args []string) error {
			app, done, err := buildApp(setup)
			if err != nil {
				return err
			}
			defer done()
			b := search.NewPortableBackend(app.DB())
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := b.RebuildIndex(ctx); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "search index rebuilt")
			return nil
		},
	}

	check := &cobra.Command{
		Use:   "check",
		Short: "Validate configuration, database connectivity and permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := LoadConfig()
			fmt.Fprintf(cmd.OutOrStdout(), "config: site=%q database=%q\n", cfg.SiteName, orDefault(cfg.DatabaseURL, ":memory:"))
			app, done, err := buildApp(setup)
			if err != nil {
				return fmt.Errorf("database check failed: %w", err)
			}
			defer done()
			db := app.DB()
			var users, superusers int64
			_ = db.Model(&auth.User{}).Count(&users).Error
			_ = db.Model(&auth.User{}).Where("is_superuser = ?", true).Count(&superusers).Error
			fmt.Fprintf(cmd.OutOrStdout(), "database: connected (users=%d, superusers=%d)\n", users, superusers)
			if _, err := rbac.NewEnforcer(); err != nil {
				return fmt.Errorf("rbac check failed: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "permissions: enforcer ready (%d core permissions)\n", len(rbac.AllPermissions))
			var count int64
			_ = db.Model(&page.BasePage{}).Where("path = ?", "root").Count(&count).Error
			if count == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "warning: no root page; start the server once to initialize the tree")
			}
			fmt.Fprintln(cmd.OutOrStdout(), "check passed")
			return nil
		},
	}

	shell := &cobra.Command{
		Use:   "shell",
		Short: "Interactive SQL REPL against the configured database",
		RunE: func(cmd *cobra.Command, args []string) error {
			app, done, err := buildApp(setup)
			if err != nil {
				return err
			}
			defer done()
			db := app.DB()
			fmt.Fprintln(cmd.OutOrStdout(), "GoTail SQL shell (type .quit to exit)")
			scanner := bufio.NewScanner(os.Stdin)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == ".quit" || line == "" {
					continue
				}
				res := db.Exec(line)
				if res.Error != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "error: %v\n", res.Error)
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "ok (%d rows affected)\n", res.RowsAffected)
			}
			return scanner.Err()
		},
	}

	root.AddCommand(runServer, superuser, rebuildIndex, check, shell)

	if len(os.Args) <= 1 {
		os.Args = append(os.Args, "runserver")
	}
	return root.Execute()
}

// buildApp loads the config and builds the application via setup.
func buildApp(setup SetupFunc) (*App, func(), error) {
	app, err := setup(LoadConfig())
	if err != nil {
		return nil, nil, err
	}
	return app, func() { _ = app.Close() }, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

package main

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/spf13/cobra"

	"gotail"
	"gotail/core/page"
)

var serveAddr string

var serveCmd = &cobra.Command{
	Use:   "runserver",
	Short: "Start the development server",
	RunE:  runServe,
}

func init() {
	serveCmd.Flags().StringVar(&serveAddr, "addr", ":8080", "listen address")
	rootCmd.AddCommand(serveCmd)
}

func runServe(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}

	// The CLI binary has no application page types of its own; register the
	// built-in default so SetupSite always succeeds. Application binaries
	// (scaffolded by `gotail init`) register their own types instead.
	if err := registerDefaultPageType(); err != nil {
		return err
	}

	app, err := gotail.New(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = app.Close() }()

	app.SetupAdmin()
	app.SetupSite()

	fmt.Fprintf(cmd.OutOrStdout(), "GoTail %s listening on %s (admin at /admin/)\n", cfg.SiteName, serveAddr)
	return app.Run(serveAddr)
}

// registerDefaultPageType registers a minimal built-in page type when none is
// registered yet. It exists so `gotail runserver` works out of the box; real
// applications always register their own types (which take precedence since
// registration happens before SetupSite in app mains). It also writes the
// starter template file once, so the site has a file to serve.
func registerDefaultPageType() error {
	if len(page.AllPageTypes()) > 0 {
		return nil
	}
	page.RegisterPageType(&defaultPage{})
	log.Print("no page types registered; using the built-in default page type")

	const path = "templates/default_page.html"
	if err := os.MkdirAll("templates", 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(path, []byte(defaultPageTemplateHTML), 0o644); err != nil {
			return err
		}
		log.Print("wrote " + path)
	}
	return nil
}

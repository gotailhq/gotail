package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"gotail/core/auth"
	"gotail/core/page"
	"gotail/core/rbac"
	"gotail/core/search"
)

// ---------------------------------------------------------------- build

var buildOut string

var buildCmd = &cobra.Command{
	Use:   "build",
	Short: "Build the production binary of the current project",
	RunE:  runBuild,
}

func init() {
	buildCmd.Flags().StringVar(&buildOut, "o", "gotail", "output binary name")
	rootCmd.AddCommand(buildCmd)
}

func runBuild(cmd *cobra.Command, args []string) error {
	c := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", buildOut, ".")
	c.Stdout = cmd.OutOrStdout()
	c.Stderr = cmd.ErrOrStderr()
	if err := c.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "built %s\n", buildOut)
	return nil
}

// ---------------------------------------------------------------- shell

var shellCmd = &cobra.Command{
	Use:   "shell",
	Short: "Interactive SQL REPL against the configured database",
	RunE:  runShell,
}

func init() { rootCmd.AddCommand(shellCmd) }

func runShell(cmd *cobra.Command, args []string) error {
	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	fmt.Fprintln(cmd.OutOrStdout(), "GoTail SQL shell (type .quit to exit)")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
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
}

// ---------------------------------------------------------------- collectstatic

var staticSrc string

var collectstaticCmd = &cobra.Command{
	Use:   "collectstatic",
	Short: "Copy ./static assets into the served media/static directory",
	RunE:  runCollectstatic,
}

func init() {
	collectstaticCmd.Flags().StringVar(&staticSrc, "src", "static", "source directory")
	rootCmd.AddCommand(collectstaticCmd)
}

func runCollectstatic(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}
	dest := filepath.Join(cfg.MediaDir, "static")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	count, err := copyTree(staticSrc, dest)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "copied %d files to %s\n", count, dest)
	return nil
}

func copyTree(src, dest string) (int, error) {
	info, err := os.Stat(src)
	if err != nil {
		return 0, fmt.Errorf("source %q not found", src)
	}
	n := 0
	if !info.IsDir() {
		data, err := os.ReadFile(src)
		if err != nil {
			return 0, err
		}
		if err := os.WriteFile(filepath.Join(dest, filepath.Base(src)), data, 0o644); err != nil {
			return 0, err
		}
		return 1, nil
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		subN, err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dest, e.Name()))
		if err != nil {
			return n, err
		}
		n += subN
	}
	return n, nil
}

// ---------------------------------------------------------------- rebuildindex

var rebuildindexCmd = &cobra.Command{
	Use:   "rebuildindex",
	Short: "Rebuild the search index",
	RunE:  runRebuildindex,
}

func init() { rootCmd.AddCommand(rebuildindexCmd) }

func runRebuildindex(cmd *cobra.Command, args []string) error {
	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	b := search.NewPortableBackend(db)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := b.RebuildIndex(ctx); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "search index rebuilt")
	return nil
}

// ---------------------------------------------------------------- check

var checkCmd = &cobra.Command{
	Use:   "check",
	Short: "Validate configuration, database connectivity and permissions",
	RunE:  runCheck,
}

func init() { rootCmd.AddCommand(checkCmd) }

func runCheck(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "config: site=%q database=%q\n", cfg.SiteName, orDefault(cfg.DatabaseURL, ":memory:"))

	db, err := openAppDB(cmd)
	if err != nil {
		return fmt.Errorf("database check failed: %w", err)
	}
	defer closeDB(db)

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
		fmt.Fprintln(cmd.OutOrStdout(), "warning: no root page; run `gotail migrate up` and start the server once")
	}
	fmt.Fprintln(cmd.OutOrStdout(), "check passed")
	return nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

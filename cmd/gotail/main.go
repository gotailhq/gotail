// Command gotail is the GoTail CLI: init, migrate,
// createsuperuser, runserver, build, shell, collectstatic, rebuildindex and
// check. Configuration comes from a local config file (gotail.yaml or
// config.yaml) with environment-variable overrides (DATABASE_URL, SITE_NAME,
// SECRET_KEY, MEDIA_DIR, BASE_URL).
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"gotail"
)

var rootCmd = &cobra.Command{
	Use:   "gotail",
	Short: "GoTail CMS command-line tool",
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// loadConfig reads the viper config and returns a gotail.Config.
func loadConfig(cmd *cobra.Command) (gotail.Config, error) {
	v := viper.New()
	v.SetConfigName("gotail")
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

	cfg := gotail.Config{
		DatabaseURL: v.GetString("database_url"),
		SiteName:    v.GetString("site_name"),
		SecretKey:   v.GetString("secret_key"),
		MediaDir:    v.GetString("media_dir"),
		BaseURL:     v.GetString("base_url"),
	}
	if cfg.SiteName == "" {
		cfg.SiteName = "GoTail"
	}
	return cfg, nil
}

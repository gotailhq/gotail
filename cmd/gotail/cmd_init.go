package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init [name]",
	Short: "Scaffold a new GoTail project",
	Args:  cobra.ExactArgs(1),
	RunE:  runInit,
}

func runInit(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := os.MkdirAll(name, 0o755); err != nil {
		return err
	}
	files := map[string]string{
		"config.yaml":                      configTemplate,
		"go.mod":                           goModTemplate(name),
		"main.go":                          mainTemplate(name),
		filepath.Join("models", "page.go"): pageTemplate,
		filepath.Join("templates", "home_page.html"): homePageHTML,
	}
	for path, content := range files {
		full := filepath.Join(name, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", full)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "\nNext steps:\n  cd %s\n  go mod tidy\n  gotail migrate up\n  gotail createsuperuser\n  gotail runserver\n", name)
	return nil
}

const configTemplate = `# GoTail configuration (env vars DATABASE_URL, SITE_NAME, SECRET_KEY override).
database_url: ":memory:"
site_name: "My Site"
secret_key: "change-me"
media_dir: "media"
base_url: ""
`

func goModTemplate(name string) string {
	return fmt.Sprintf(`module %s

go 1.26.0

require gotail v0.0.0
replace gotail => ../
`, name)
}

func mainTemplate(name string) string {
	return fmt.Sprintf(`package main

import (
	"log"
	"os"

	"gotail"
	"gotail/core/page"
	"%[1]s/models"
)

func main() {
	app, err := gotail.New(gotail.Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		SiteName:    "My Site",
		SecretKey:   os.Getenv("SECRET_KEY"),
	})
	if err != nil {
		log.Fatal(err)
	}

	page.RegisterPageType(&models.HomePage{})

	app.SetupAdmin()
	app.SetupSite()

	addr := "localhost:8080"
	if a := os.Getenv("ADDR"); a != "" {
		addr = a
	}
	log.Fatal(app.Run(addr))
}
`, name)
}

const bt = "`"

const pageTemplate = `package models

import (
	"gotail/core/page"
)

type HomePage struct {
	page.BasePage ` + bt + `gorm:"embedded"` + bt + `
	Body          string ` + bt + `json:"body" gorm:"size:2000;index"` + bt + `
}

func (p HomePage) ContentType() string          { return "models.HomePage" }
func (p HomePage) TemplatePath() string 		{ return "templates/home_page.html" }
func (p HomePage) AllowedParentTypes() []string { return nil }
func (p HomePage) AllowedChildTypes() []string  { return nil }
// GetBasePage exposes the embedded BasePage to the core code; PageInterface cannot access fields directly.
func (p *HomePage) GetBasePage() *page.BasePage { return &p.BasePage }
`

// homePageHTML is the example public template: plain HTML with {{ }} actions,
// executed with the page as data.
const homePageHTML = `<html>
<head><title>{{.Title}}</title></head>
<body>
<p>{{.Body}}</p>
</body>
</html>
`

func init() { rootCmd.AddCommand(initCmd) }

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runGlobalUtility dispatches the commands that operate on the current
// directory without needing the application's registered models: build and
// collectstatic. All other commands are delegated to the project.
func runGlobalUtility(args []string) error {
	switch args[0] {
	case "build":
		return runBuild(args[1:])
	case "collectstatic":
		return runCollectstatic(args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// ---------------------------------------------------------------- build

var buildOut string

func runBuild(args []string) error {
	out := "gotail"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o", "--o":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		case "-o=":
			out = args[i][3:]
		}
	}
	c := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", out, ".")
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	fmt.Fprintf(os.Stdout, "built %s\n", out)
	return nil
}

// ---------------------------------------------------------------- collectstatic

var staticSrc string

func runCollectstatic(args []string) error {
	src := "static"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-src", "--src":
			if i+1 < len(args) {
				src = args[i+1]
				i++
			}
		case "-src=":
			src = args[i][5:]
		}
	}

	dest := filepath.Join(mediaDirFromConfig(), "static")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	count, err := copyTree(src, dest)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "copied %d files to %s\n", count, dest)
	return nil
}

// mediaDirFromConfig reads the media_dir key from config.yaml in the working
// directory (simple "key: value" lines); defaults to "media".
func mediaDirFromConfig() string {
	data, err := os.ReadFile("config.yaml")
	if err != nil {
		return "media"
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "media_dir:") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "media_dir:"))
			v = strings.Trim(v, `"'`)
			if v != "" {
				return v
			}
		}
	}
	return "media"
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

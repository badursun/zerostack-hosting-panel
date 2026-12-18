// Command configdoc writes the generated configuration reference and .env.example from the
// tags in internal/config/config.go (the single source of truth).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

func main() {
	out := flag.String("out", "deploy/CONFIGURATION.md", "path of the generated configuration reference")
	envOut := flag.String("env-out", "", "optional path of the generated .env.example")
	flag.Parse()
	if err := write(*out, config.Markdown()); err != nil {
		fmt.Fprintln(os.Stderr, "configdoc:", err)
		os.Exit(1)
	}
	if *envOut != "" {
		if err := write(*envOut, config.EnvExample()); err != nil {
			fmt.Fprintln(os.Stderr, "configdoc:", err)
			os.Exit(1)
		}
	}
}

func write(path, content string) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

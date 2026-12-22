package main

import (
	"fmt"
	"github.com/mcp-runtime/cully/internal/app"
	"io"
	"os"
)

var version = "dev"

func run(args []string, output io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: cully-data [serve|migrate|reindex|health|version]")
	}
	var err error
	switch command {
	case "version", "--version":
		fmt.Fprintln(output, "cully-data", version)
	case "health":
		err = app.Health()
	case "serve", "migrate", "reindex":
		err = app.Data(command)
	default:
		err = fmt.Errorf("usage: cully-data [serve|migrate|reindex|health|version]")
	}
	return err
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

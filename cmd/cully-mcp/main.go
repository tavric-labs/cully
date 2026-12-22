package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/mcp-runtime/cully/internal/app"
)

var version = "dev"

func run(args []string, output io.Writer) (int, error) {
	flags := flag.NewFlagSet("cully-mcp", flag.ContinueOnError)
	flags.SetOutput(output)
	oauth := flags.Bool("oauth", false, "enable OAuth bearer validation (requires issuer, resource and JWKS configuration)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, err
	}
	if len(flags.Args()) != 0 {
		return 2, fmt.Errorf("cully-mcp: unexpected arguments")
	}
	if err := app.MCP(version, *oauth); err != nil {
		return 1, err
	}
	return 0, nil
}
func main() {
	code, err := run(os.Args[1:], os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if code != 0 {
		os.Exit(code)
	}
}

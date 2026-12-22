package main

import (
	"os"

	"github.com/aisdlcdev/aisdlc-cli/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

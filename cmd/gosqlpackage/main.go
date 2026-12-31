// Command gosqlpackage works with DACPAC and BACPAC packages, with the command
// line of Microsoft's sqlpackage.
package main

import (
	"context"
	"os"

	"github.com/radix29/gosqlpackage/internal/cli"
)

func main() {
	os.Exit(cli.Main(context.Background(), os.Args[1:],
		cli.Env{Stdin: os.Stdin, Getenv: os.Getenv, ReadFile: os.ReadFile}, os.Stdout, os.Stderr))
}

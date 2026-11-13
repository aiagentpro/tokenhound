// Command tokenhound finds leaked AI keys before attackers do.
package main

import (
	"os"

	"github.com/aiagentpro/tokenhound/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}

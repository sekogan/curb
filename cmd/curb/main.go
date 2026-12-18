// Command curb starts an AI coding tool in a podman container.
package main

import (
	"os"

	"github.com/sekogan/curb/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }

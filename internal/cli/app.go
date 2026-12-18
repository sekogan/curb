// Package cli is the curb command line. It is the composition root of curb.
package cli

import "fmt"

// version is the version of curb.
const version = "2.0.0"

// Main runs curb with the command-line arguments args. It returns the exit code.
func Main(args []string) int {
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println("curb", version)
	}
	return 0
}

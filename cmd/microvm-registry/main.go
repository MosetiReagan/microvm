package main

import (
	"fmt"
	"os"

	"github.com/microvm-registry/microvm-registry/internal/cliapp"
)

func main() {
	if err := cliapp.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "microvm-registry:", err)
		os.Exit(1)
	}
}

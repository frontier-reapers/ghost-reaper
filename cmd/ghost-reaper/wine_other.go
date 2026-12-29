//go:build !linux

package main

import (
	"fmt"
	"io"

	"github.com/frontier-reapers/go-ghostprotocol"
)

func newWineLauncher() (func(ghostprotocol.ResolvedCLI) (string, error), func()) {
	return func(cli ghostprotocol.ResolvedCLI) (string, error) { return cli.Path, nil }, func() {}
}

func runWineCLI(_ []string, stderr io.Writer) int {
	fmt.Fprintln(stderr, "Ghost Protocol Wine launcher is only available on Linux")
	return 2
}

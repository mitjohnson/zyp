package main

import (
	"fmt"

	"os"
	"zyp/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "zyp:", err)
		os.Exit(1)
	}
}

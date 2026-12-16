package main

import (
	"log"

	"os"
	"zyp/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
}

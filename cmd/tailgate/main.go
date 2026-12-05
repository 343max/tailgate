package main

import (
	"os"

	"github.com/343max/tailgate/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}

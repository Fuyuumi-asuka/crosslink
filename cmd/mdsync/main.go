package main

import (
	"os"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}

package main

import (
	"os"

	"github.com/Fuyuumi-asuka/crosslink/internal/cli"
)

func main() {
	rt := cli.Defaults()
	rt.Args = os.Args[1:]
	os.Exit(cli.Main(rt))
}

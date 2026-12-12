// reel 🎣: reel in a Helm release, fast.
package main

import (
	"os"

	"github.com/bhat-ganesh/reel/internal/cli"
)

var version = "dev" // set by goreleaser

func main() { os.Exit(cli.Execute(version)) }

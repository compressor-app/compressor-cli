// cmpsr is the command line for Compressor (https://compressor.app).
package main

import (
	"os"

	"github.com/compressor-app/compressor-cli/internal/cli"

	// Certificate authorities for systems that have none of their own, such as
	// an empty container. The system's own are used wherever they exist.
	_ "golang.org/x/crypto/x509roots/fallback"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}

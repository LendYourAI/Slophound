package main

import (
	"os"

	"github.com/LendYourAI/slophound/internal/cli"
)

func main() {
	app := cli.NewApp(os.Stdout, os.Stderr)
	os.Exit(app.Run(os.Args[1:]))
}

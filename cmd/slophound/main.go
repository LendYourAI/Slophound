package main

import (
	"os"

	"github.com/LendYourAI/slophound/internal/cli"
	"github.com/LendYourAI/slophound/internal/upgrade"
)

func main() {
	upgrade.CleanupSelfOldBinary()
	app := cli.NewApp(os.Stdout, os.Stderr)
	os.Exit(app.Run(os.Args[1:]))
}

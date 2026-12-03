package all

import (
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/githubactions"
	"github.com/LendYourAI/slophound/internal/packs/golang"
	"github.com/LendYourAI/slophound/internal/packs/phpvanilla"
	"github.com/LendYourAI/slophound/internal/packs/python"
	"github.com/LendYourAI/slophound/internal/packs/rust"
	"github.com/LendYourAI/slophound/internal/packs/sqlmigrations"
	"github.com/LendYourAI/slophound/internal/packs/typescript"
)

// DefaultRegistry returns a Registry preloaded with all built-in Go-native language packs.
func DefaultRegistry() *packs.Registry {
	reg := packs.NewRegistry(
		typescript.New(),
		python.New(),
		golang.New(),
		rust.New(),
		phpvanilla.New(),
		sqlmigrations.New(),
		githubactions.New(),
	)
	reg.RegisterAlias("golang", "go")
	reg.RegisterAlias("phpvanilla", "php-vanilla")
	reg.RegisterAlias("sql", "sql-migrations")
	reg.RegisterAlias("gha", "github-actions")
	return reg
}

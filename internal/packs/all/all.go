package all

import (
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/golang"
	"github.com/LendYourAI/slophound/internal/packs/python"
	"github.com/LendYourAI/slophound/internal/packs/rust"
	"github.com/LendYourAI/slophound/internal/packs/typescript"
)

// DefaultRegistry returns a Registry preloaded with all built-in Go-native language packs.
func DefaultRegistry() *packs.Registry {
	reg := packs.NewRegistry(
		typescript.New(),
		python.New(),
		golang.New(),
		rust.New(),
	)
	reg.RegisterAlias("golang", "go")
	return reg
}

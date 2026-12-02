package assets

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound"
)

// ReadFile returns the bytes of an embedded asset by slash-separated path.
func ReadFile(name string) ([]byte, error) {
	cleaned := cleanAssetPath(name)
	if cleaned == "" || cleaned == "." {
		return nil, fmt.Errorf("assets: invalid asset path %q", name)
	}
	return slophound.EmbeddedAssets.ReadFile(cleaned)
}

// Walk traverses embedded files starting at root using forward-slash paths.
func Walk(root string, fn fs.WalkDirFunc) error {
	cleaned := cleanAssetPath(root)
	if cleaned == "" {
		cleaned = "."
	}
	return fs.WalkDir(slophound.EmbeddedAssets, cleaned, fn)
}

// ListSkills returns sorted paths of all embedded core and stack-pack skill files.
func ListSkills() ([]string, error) {
	core, err := listFilesUnder("skills")
	if err != nil {
		return nil, err
	}
	pack, err := listFilesUnder("packs/php-vanilla/skills")
	if err != nil {
		return nil, err
	}
	all := append(core, pack...)
	sort.Strings(all)
	return all, nil
}

// ListPersonas returns sorted paths of all embedded cognitive persona files.
func ListPersonas() ([]string, error) {
	return listFilesUnder("personas")
}

// ListIDE returns sorted paths of all embedded IDE rule and hook templates.
func ListIDE() ([]string, error) {
	return listFilesUnder("internal/assets/ide")
}

// ListClaudeAgents returns sorted paths of all embedded Claude agent shims.
func ListClaudeAgents() ([]string, error) {
	return listFilesUnder(".claude/agents")
}

func listFilesUnder(root string) ([]string, error) {
	var out []string
	err := Walk(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		out = append(out, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func cleanAssetPath(name string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.TrimPrefix(norm, "/")
	if norm == "" {
		return ""
	}
	return path.Clean(norm)
}

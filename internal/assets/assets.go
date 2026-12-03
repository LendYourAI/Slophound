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
	return slophound.EmbeddedAssets.ReadFile(canonicalAssetPath(cleaned))
}

// Walk traverses embedded files starting at root using forward-slash paths.
func Walk(root string, fn fs.WalkDirFunc) error {
	cleaned := cleanAssetPath(root)
	if cleaned == "" {
		cleaned = "."
	}
	return fs.WalkDir(slophound.EmbeddedAssets, canonicalAssetPath(cleaned), fn)
}

// ListSkills returns sorted paths of all embedded core and stack-pack skill files.
func ListSkills() ([]string, error) {
	core, err := listFilesUnder(".agents/skills")
	if err != nil {
		return nil, err
	}
	pack, err := listFilesUnder("packs")
	if err != nil {
		return nil, err
	}
	all := append([]string(nil), core...)
	for _, p := range pack {
		if strings.Contains(p, "/skills/") {
			all = append(all, p)
		}
	}
	sort.Strings(all)
	return all, nil
}

// ListPackSkills returns sorted embedded skill paths for a single named pack directory.
func ListPackSkills(packDir string) ([]string, error) {
	packDir = strings.Trim(strings.ReplaceAll(strings.TrimSpace(packDir), "\\", "/"), "/")
	if packDir == "" {
		return nil, nil
	}
	all, err := listFilesUnder("packs")
	if err != nil {
		return nil, err
	}
	prefix := "packs/" + packDir + "/skills/"
	var out []string
	for _, p := range all {
		if strings.HasPrefix(p, prefix) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ListPersonas returns sorted paths of all embedded cognitive persona files.
func ListPersonas() ([]string, error) {
	return listFilesUnder(".agents/personas")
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

// CanonicalAssetPath maps legacy alias asset paths (skills/, personas/, and
// deduplicated templates/github/ paths) to their single embedded source path.
func CanonicalAssetPath(name string) string {
	cleaned := cleanAssetPath(name)
	if cleaned == "" || cleaned == "." {
		return ""
	}
	return canonicalAssetPath(cleaned)
}

func canonicalAssetPath(cleaned string) string {
	switch {
	case cleaned == "skills":
		return ".agents/skills"
	case strings.HasPrefix(cleaned, "skills/"):
		return ".agents/" + cleaned
	case cleaned == "personas":
		return ".agents/personas"
	case strings.HasPrefix(cleaned, "personas/"):
		return ".agents/" + cleaned
	case cleaned == "templates/github/pull_request_template.md":
		return ".github/pull_request_template.md"
	case cleaned == "templates/github/ISSUE_TEMPLATE":
		return ".github/ISSUE_TEMPLATE"
	case strings.HasPrefix(cleaned, "templates/github/ISSUE_TEMPLATE/"):
		return ".github/ISSUE_TEMPLATE/" + strings.TrimPrefix(cleaned, "templates/github/ISSUE_TEMPLATE/")
	default:
		return cleaned
	}
}

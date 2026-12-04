package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
)

const (
	// ActiveTaskVersion is the schema version for .slophound/active-task.json.
	ActiveTaskVersion = 1
	// ActiveTaskRelPath is the repository-relative path of the local active-task file.
	ActiveTaskRelPath = ".slophound/active-task.json"
)

// ActiveTask binds a claimed GitHub issue contract to a local workspace branch.
type ActiveTask struct {
	Version            int      `json:"version"`
	Issue              int      `json:"issue"`
	Title              string   `json:"title"`
	Repo               string   `json:"repo,omitempty"`
	Branch             string   `json:"branch"`
	AllowedPaths       []string `json:"allowed_paths"`
	ProtectedPaths     []string `json:"protected_paths"`
	AcceptanceCriteria []string `json:"acceptance_criteria,omitempty"`
	ClaimedAt          string   `json:"claimed_at,omitempty"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
}

var (
	contractHeadingRe = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*$`)
	contractFenceRe   = regexp.MustCompile(`^(\x60{3,}|~{3,})(.*)$`)
	contractKeyRe     = regexp.MustCompile(`^(?:\*\*([A-Za-z_ ]+?)(?::\*\*|\*\*\s*:)|([A-Za-z_ ]+)\s*:)\s*(.*)$`)
	contractCheckRe   = regexp.MustCompile(`^[-*]\s+\[[xX ]\]\s*`)
	contractBulletRe  = regexp.MustCompile(`^[-*]\s+`)
	contractNumRe     = regexp.MustCompile(`^\d+\.\s+`)
)

// ParseIssueContract extracts allowed_paths, protected_paths, and acceptance_criteria
// from a GitHub Issue Markdown body supporting Issue Forms, YAML bullets, and inline lists.
func ParseIssueContract(body string) (allowedPaths, protectedPaths, acceptanceCriteria []string) {
	allowedPaths = make([]string, 0)
	protectedPaths = make([]string, 0)
	acceptanceCriteria = make([]string, 0)

	seenAllowed := make(map[string]bool)
	seenProtected := make(map[string]bool)
	seenCriteria := make(map[string]bool)

	addGlob := func(target string, raw string) {
		item := cleanGlobToken(raw)
		if item == "" {
			return
		}
		if target == "allowed_paths" {
			if !seenAllowed[item] {
				seenAllowed[item] = true
				allowedPaths = append(allowedPaths, item)
			}
		} else if target == "protected_paths" {
			if !seenProtected[item] {
				seenProtected[item] = true
				protectedPaths = append(protectedPaths, item)
			}
		}
	}

	addCriterion := func(raw string) {
		item := stripTaskListPrefix(raw)
		if item == "" || isTaskPlaceholder(item) {
			return
		}
		if !seenCriteria[item] {
			seenCriteria[item] = true
			acceptanceCriteria = append(acceptanceCriteria, item)
		}
	}

	norm := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	var headingSection, keySection string
	inFence := false
	var fenceChar byte
	fenceLen := 0
	fenceAllowGlob := false

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)

		if inFence {
			if isTaskFenceClose(trimmed, fenceChar, fenceLen) {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				fenceAllowGlob = false
				continue
			}
			if fenceAllowGlob && (headingSection == "allowed_paths" || headingSection == "protected_paths") {
				addGlob(headingSection, trimmed)
			}
			continue
		}

		if fm := contractFenceRe.FindStringSubmatch(trimmed); fm != nil {
			inFence = true
			fenceChar = fm[1][0]
			fenceLen = len(fm[1])
			info := strings.ToLower(strings.TrimSpace(fm[2]))
			fenceAllowGlob = (headingSection == "allowed_paths" || headingSection == "protected_paths") &&
				(info == "" || info == "yaml" || info == "yml" || info == "text" || info == "txt")
			continue
		}

		if hm := contractHeadingRe.FindStringSubmatch(trimmed); hm != nil {
			headingSection = normalizeTaskHeading(hm[1])
			keySection = ""
			continue
		}

		// Detect inline or YAML-style key lines (including `- allowed_paths:`).
		noBullet := stripTaskListPrefix(trimmed)
		if km := contractKeyRe.FindStringSubmatch(noBullet); km != nil {
			rawKey := km[1]
			if rawKey == "" {
				rawKey = km[2]
			}
			if field, known := normalizeContractKey(rawKey); known {
				val := strings.TrimSpace(km[3])
				switch field {
				case "allowed_paths", "protected_paths":
					if val == "" {
						keySection = field
					} else {
						for _, item := range splitInlineGlobList(val) {
							addGlob(field, item)
						}
						keySection = ""
					}
				case "acceptance_criteria":
					if val == "" {
						keySection = field
					} else {
						for _, item := range splitInlineTextList(val) {
							addCriterion(item)
						}
						keySection = ""
					}
				default:
					keySection = ""
				}
				continue
			}
		}

		if trimmed == "" {
			continue
		}

		if keySection != "" {
			isIndented := strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t")
			isListItem := contractCheckRe.MatchString(trimmed) || contractBulletRe.MatchString(trimmed) || contractNumRe.MatchString(trimmed)
			if !isIndented && !isListItem {
				keySection = ""
			}
		}

		target := keySection
		if target == "" {
			target = headingSection
		}
		if target == "" {
			continue
		}

		switch target {
		case "allowed_paths", "protected_paths":
			addGlob(target, trimmed)
		case "acceptance_criteria":
			addCriterion(trimmed)
		}
	}

	return allowedPaths, protectedPaths, acceptanceCriteria
}

// WriteActiveTask atomically writes task to <repoDir>/.slophound/active-task.json with symlink confinement.
func WriteActiveTask(repoDir string, task ActiveTask) error {
	if task.Version == 0 {
		task.Version = ActiveTaskVersion
	}
	if task.AllowedPaths == nil {
		task.AllowedPaths = []string{}
	}
	if task.ProtectedPaths == nil {
		task.ProtectedPaths = []string{}
	}
	if err := config.ValidateGlobList(task.AllowedPaths, "allowed_paths"); err != nil {
		return err
	}
	if err := config.ValidateGlobList(task.ProtectedPaths, "protected_paths"); err != nil {
		return err
	}

	_, filePath, err := resolveActiveTaskPaths(repoDir, true)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return fmt.Errorf("encode active task: %w", err)
	}
	data = append(data, '\n')
	return contract.WriteFileAtomic(filePath, data, 0o644)
}

// LoadActiveTask reads <repoDir>/.slophound/active-task.json with symlink confinement.
// Returns (zero, false, nil) when the file or .slophound directory does not exist.
func LoadActiveTask(repoDir string) (ActiveTask, bool, error) {
	_, filePath, err := resolveActiveTaskPaths(repoDir, false)
	if err != nil {
		if os.IsNotExist(err) {
			return ActiveTask{}, false, nil
		}
		return ActiveTask{}, false, err
	}

	if _, statErr := os.Lstat(filePath); statErr != nil {
		if os.IsNotExist(statErr) {
			return ActiveTask{}, false, nil
		}
		return ActiveTask{}, false, statErr
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return ActiveTask{}, false, fmt.Errorf("read %s: %w", ActiveTaskRelPath, err)
	}
	var task ActiveTask
	if err := json.Unmarshal(raw, &task); err != nil {
		return ActiveTask{}, false, fmt.Errorf("invalid %s: %w", ActiveTaskRelPath, err)
	}
	if err := config.ValidateGlobList(task.AllowedPaths, "allowed_paths"); err != nil {
		return ActiveTask{}, false, err
	}
	if err := config.ValidateGlobList(task.ProtectedPaths, "protected_paths"); err != nil {
		return ActiveTask{}, false, err
	}
	return task, true, nil
}

func writeClaimedActiveTask(deps Deps, repo string, iss Issue, branchName string, now time.Time) error {
	return writeClaimedActiveTaskAt(deps.WorkDir, repo, iss, branchName, now)
}

func writeClaimedActiveTaskAt(targetDir, repo string, iss Issue, branchName string, now time.Time) error {
	allowed, protected, criteria := ParseIssueContract(iss.Body)
	ts := now.UTC().Format(time.RFC3339)
	return WriteActiveTask(targetDir, ActiveTask{
		Version:            ActiveTaskVersion,
		Issue:              iss.Number,
		Title:              iss.Title,
		Repo:               repo,
		Branch:             branchName,
		AllowedPaths:       allowed,
		ProtectedPaths:     protected,
		AcceptanceCriteria: criteria,
		ClaimedAt:          ts,
		UpdatedAt:          ts,
	})
}

func resolveActiveTaskPaths(repoDir string, createDir bool) (string, string, error) {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !rootInfo.IsDir() {
		return "", "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}

	slopDir := filepath.Join(dir, ".slophound")
	info, err := os.Lstat(slopDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
		if !createDir {
			return "", "", err
		}
		if mkErr := os.MkdirAll(slopDir, 0o755); mkErr != nil {
			return "", "", fmt.Errorf("create %s: %w", slopDir, mkErr)
		}
		info, err = os.Lstat(slopDir)
		if err != nil {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink directory: %s", slopDir)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", slopDir)
	}
	slopReal, err := filepath.EvalSymlinks(slopDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s: %w", slopDir, err)
	}
	if !isWithinTaskRoot(rootReal, slopReal) {
		return "", "", fmt.Errorf("%s resolves outside repository root", slopDir)
	}

	filePath := filepath.Join(slopDir, "active-task.json")
	if fInfo, fErr := os.Lstat(filePath); fErr == nil {
		if fInfo.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("refusing symlink file: %s", ActiveTaskRelPath)
		}
		if fInfo.IsDir() {
			return "", "", fmt.Errorf("%s is a directory", ActiveTaskRelPath)
		}
		fileReal, evalErr := filepath.EvalSymlinks(filePath)
		if evalErr != nil {
			return "", "", fmt.Errorf("resolve %s: %w", ActiveTaskRelPath, evalErr)
		}
		if !isWithinTaskRoot(rootReal, fileReal) {
			return "", "", fmt.Errorf("%s resolves outside repository root", ActiveTaskRelPath)
		}
	} else if !os.IsNotExist(fErr) {
		return "", "", fmt.Errorf("stat %s: %w", ActiveTaskRelPath, fErr)
	}

	return slopDir, filePath, nil
}

func isWithinTaskRoot(rootReal, candidateReal string) bool {
	ca := filepath.Clean(rootReal)
	cb := filepath.Clean(candidateReal)
	if runtime.GOOS == "windows" && strings.EqualFold(ca, cb) {
		return true
	}
	if ca == cb {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isTaskFenceClose(trimmed string, fenceChar byte, fenceLen int) bool {
	if len(trimmed) < fenceLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != fenceChar {
			return false
		}
	}
	return true
}

func normalizeTaskHeading(raw string) string {
	s := strings.TrimSuffix(strings.TrimSpace(raw), ":")
	s = strings.ToLower(strings.ReplaceAll(s, "_", " "))
	s = strings.Join(strings.Fields(s), " ")
	switch s {
	case "allowed paths":
		return "allowed_paths"
	case "protected paths":
		return "protected_paths"
	case "acceptance criteria":
		return "acceptance_criteria"
	default:
		return ""
	}
}

func normalizeContractKey(raw string) (string, bool) {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", " "))
	s = strings.Join(strings.Fields(s), " ")
	switch s {
	case "allowed paths":
		return "allowed_paths", true
	case "protected paths":
		return "protected_paths", true
	case "acceptance criteria":
		return "acceptance_criteria", true
	case "held paths", "required checks", "invariants", "objective", "expected outcome", "work category", "priority", "task dependencies", "revision", "id":
		return s, true
	default:
		return "", false
	}
}

func stripTaskListPrefix(line string) string {
	s := strings.TrimSpace(line)
	s = contractCheckRe.ReplaceAllString(s, "")
	s = contractBulletRe.ReplaceAllString(s, "")
	s = contractNumRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func cleanGlobToken(raw string) string {
	s := stripTaskListPrefix(raw)
	for len(s) >= 2 {
		if (s[0] == '`' && s[len(s)-1] == '`') ||
			(s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		break
	}
	if isTaskPlaceholder(s) || s == "[]" {
		return ""
	}
	return s
}

func splitInlineGlobList(val string) []string {
	s := strings.TrimSpace(val)
	if isTaskPlaceholder(s) || s == "[]" {
		return nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if tok := cleanGlobToken(p); tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

func splitInlineTextList(val string) []string {
	s := strings.TrimSpace(val)
	if isTaskPlaceholder(s) || s == "[]" {
		return nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[1 : len(s)-1])
		parts := strings.Split(s, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			tok := strings.TrimSpace(p)
			tok = strings.Trim(tok, `"'`)
			if tok != "" && !isTaskPlaceholder(tok) {
				out = append(out, tok)
			}
		}
		return out
	}
	return []string{s}
}

func isTaskPlaceholder(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	return t == "" || t == "_no response_" || t == "no response" || t == "none" || t == "n/a" || t == "null"
}

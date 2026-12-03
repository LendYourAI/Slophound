package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	h1Re         = regexp.MustCompile(`^#\s+(.+?)\s*$`)
	h3Re         = regexp.MustCompile(`^###\s+(.+?)\s*$`)
	fenceOpenRe  = regexp.MustCompile(`^(\x60{3,}|~{3,})`)
	mdCheckRe    = regexp.MustCompile(`^[-*]\s+\[[xX ]\]\s*`)
	mdBulletRe   = regexp.MustCompile(`^[-*]\s+`)
	mdNumRe      = regexp.MustCompile(`^\d+\.\s+`)
	intSignedRe  = regexp.MustCompile(`^-?\d+$`)
	posIntStrRe  = regexp.MustCompile(`^[1-9]\d*$`)
	depSplitRe   = regexp.MustCompile(`[,\n]+`)
	pathRegex    = regexp.MustCompile(`^[A-Za-z0-9._/*-]+$`)
	checkRegex   = regexp.MustCompile(`^[A-Za-z0-9 ._/()-]+$`)
	invKeyPrefix = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*:\s*(.*)$`)
)

var headingMap = map[string]string{
	"work category":       "work_category",
	"priority (0-9)":      "priority",
	"priority":            "priority",
	"objective":           "objective",
	"expected outcome":    "expected_outcome",
	"acceptance criteria": "acceptance_criteria",
	"invariants":          "invariants",
	"allowed paths":       "allowed_paths",
	"protected paths":     "protected_paths",
	"held paths":          "held_paths",
	"required checks":     "required_checks",
	"task dependencies":   "task_dependencies",
	"revision":            "revision",
	"id":                  "id",
}

var allowedCategories = map[string]bool{
	"general":  true,
	"backend":  true,
	"frontend": true,
	"cli":      true,
	"security": true,
	"docs":     true,
	"ci":       true,
}

var knownContractFields = map[string]bool{
	"id":                  true,
	"title":               true,
	"objective":           true,
	"expected_outcome":    true,
	"acceptance_criteria": true,
	"invariants":          true,
	"allowed_paths":       true,
	"protected_paths":     true,
	"held_paths":          true,
	"required_checks":     true,
	"work_category":       true,
	"priority":            true,
	"task_dependencies":   true,
	"revision":            true,
}

var requiredContractFields = []string{
	"title",
	"objective",
	"expected_outcome",
	"acceptance_criteria",
	"invariants",
	"allowed_paths",
	"required_checks",
	"work_category",
}

// RunCLI dispatches `slophound contract <subcommand>` and returns exit code 0, 1, or 2.

// InvKey extracts the canonical invariant ID prefix (e.g. "I1") or full string.
func InvKey(item any) string {
	if m, ok := item.(map[string]any); ok {
		return strings.TrimSpace(fmt.Sprint(m["id"]))
	}
	s := strings.TrimSpace(fmt.Sprint(item))
	if m := invKeyPrefix.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return s
}

// InvDisplay formats an invariant item for human-readable diagnostics.
func InvDisplay(item any) string {
	if m, ok := item.(map[string]any); ok {
		id := strings.TrimSpace(fmt.Sprint(m["id"]))
		desc := ""
		if d, exists := m["description"]; exists && d != nil {
			desc = strings.TrimSpace(fmt.Sprint(d))
		}
		if desc != "" {
			return id + ": " + desc
		}
		return id
	}
	return strings.TrimSpace(fmt.Sprint(item))
}

// WriteFileAtomic writes data via a temporary file in the destination directory and renames it.
func WriteFileAtomic(destPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".slophound-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func decodeJSONObject(raw, sourceName string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON: %w", sourceName, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s: contract JSON must be an object", sourceName)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data after JSON object", sourceName)
	}
	return obj, nil
}

func cloneWithDefaults(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+3)
	for k, v := range m {
		out[k] = v
	}
	if _, ok := out["priority"]; !ok {
		out["priority"] = 0
	}
	if _, ok := out["task_dependencies"]; !ok {
		out["task_dependencies"] = []any{}
	}
	if _, ok := out["revision"]; !ok {
		out["revision"] = 1
	}
	return out
}

func readInput(inFile string, stdin io.Reader, stderr io.Writer, prefix string) (string, string, int) {
	if inFile == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "%s: read stdin: %v\n", prefix, err)
			return "", "", 2
		}
		return string(b), "<stdin>", 0
	}
	info, err := os.Stat(inFile)
	if err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "%s: file not found: %s\n", prefix, inFile)
		return "", "", 2
	}
	b, err := os.ReadFile(inFile)
	if err != nil {
		fmt.Fprintf(stderr, "%s: read %s: %v\n", prefix, inFile, err)
		return "", "", 2
	}
	return string(b), inFile, 0
}

func encodePrettyJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func stripMarkdownItem(line string) string {
	s := strings.TrimSpace(line)
	s = mdCheckRe.ReplaceAllString(s, "")
	s = mdBulletRe.ReplaceAllString(s, "")
	s = mdNumRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func stripGlobLine(line string) string {
	s := stripMarkdownItem(line)
	if len(s) >= 2 && strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func isPlaceholder(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	return t == "" || t == "_no response_" || t == "no response"
}

func toAnySlice(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

func toStringSlice(v any) ([]string, bool) {
	switch arr := v.(type) {
	case []string:
		return arr, true
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		s := n.String()
		if !intSignedRe.MatchString(s) {
			return 0, false
		}
		val, err := strconv.Atoi(s)
		return val, err == nil
	case float64:
		if float64(int(n)) == n {
			return int(n), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func normNodeID(raw string) string {
	return strings.TrimLeft(strings.TrimSpace(raw), "#")
}

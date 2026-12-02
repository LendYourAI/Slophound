package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LendYourAI/slophound/internal/config"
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
func RunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "parse":
		return runParse(args[1:], stdin, stdout, stderr)
	case "validate":
		return runValidate(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "slophound contract: unknown subcommand: %s\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runParse(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var inFile, titleOv, idOv, outFile string
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printUsage(stdout)
				return 0
			case arg == "--title":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract parse: --title requires a value")
					return 2
				}
				titleOv = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--title="):
				titleOv = strings.TrimPrefix(arg, "--title=")
				continue
			case arg == "--id":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract parse: --id requires a value")
					return 2
				}
				idOv = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--id="):
				idOv = strings.TrimPrefix(arg, "--id=")
				continue
			case arg == "--out":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract parse: --out requires a value")
					return 2
				}
				outFile = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--out="):
				outFile = strings.TrimPrefix(arg, "--out=")
				continue
			case arg == "-":
				// Positional stdin marker.
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(stderr, "slophound contract parse: unknown option: %s\n", arg)
				return 2
			}
		}

		if inFile != "" {
			fmt.Fprintf(stderr, "slophound contract parse: unexpected argument: %s\n", arg)
			return 2
		}
		inFile = arg
	}

	if inFile == "" {
		fmt.Fprintln(stderr, "slophound contract parse: input file or - is required")
		return 2
	}

	raw, srcName, code := readInput(inFile, stdin, stderr, "slophound contract parse")
	if code != 0 {
		return code
	}

	contractMap, err := ParseText(raw, titleOv, idOv, srcName)
	if err != nil {
		fmt.Fprintf(stderr, "slophound contract parse: %v\n", err)
		return 1
	}

	encoded, err := encodePrettyJSON(contractMap)
	if err != nil {
		fmt.Fprintf(stderr, "slophound contract parse: %v\n", err)
		return 2
	}

	if outFile != "" {
		if err := WriteFileAtomic(outFile, encoded, 0o644); err != nil {
			fmt.Fprintf(stderr, "slophound contract parse: write %s: %v\n", outFile, err)
			return 2
		}
		return 0
	}

	_, _ = stdout.Write(encoded)
	return 0
}

func runValidate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var inFile, titleOv, idOv, dagPath string
	repoDir := "."
	var cliProtected []string
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printUsage(stdout)
				return 0
			case arg == "--title":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract validate: --title requires a value")
					return 2
				}
				titleOv = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--title="):
				titleOv = strings.TrimPrefix(arg, "--title=")
				continue
			case arg == "--id":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract validate: --id requires a value")
					return 2
				}
				idOv = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--id="):
				idOv = strings.TrimPrefix(arg, "--id=")
				continue
			case arg == "--dag":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract validate: --dag requires a value")
					return 2
				}
				dagPath = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--dag="):
				dagPath = strings.TrimPrefix(arg, "--dag=")
				continue
			case arg == "--repo-dir":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract validate: --repo-dir requires a value")
					return 2
				}
				repoDir = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--repo-dir="):
				repoDir = strings.TrimPrefix(arg, "--repo-dir=")
				continue
			case arg == "--protected":
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "slophound contract validate: --protected requires a value")
					return 2
				}
				if strings.TrimSpace(args[i+1]) != "" {
					cliProtected = append(cliProtected, args[i+1])
				}
				i++
				continue
			case strings.HasPrefix(arg, "--protected="):
				v := strings.TrimPrefix(arg, "--protected=")
				if strings.TrimSpace(v) != "" {
					cliProtected = append(cliProtected, v)
				}
				continue
			case arg == "-":
				// Positional stdin marker.
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(stderr, "slophound contract validate: unknown option: %s\n", arg)
				return 2
			}
		}

		if inFile != "" {
			fmt.Fprintf(stderr, "slophound contract validate: unexpected argument: %s\n", arg)
			return 2
		}
		inFile = arg
	}

	if inFile == "" && dagPath == "" {
		fmt.Fprintln(stderr, "slophound contract validate: <file-or-dash> or --dag is required")
		return 2
	}

	extraProtected := append([]string(nil), cliProtected...)
	cfgPath := filepath.Join(repoDir, ".slophound.json")
	if info, err := os.Stat(cfgPath); err == nil && !info.IsDir() {
		cfg, err := config.Load(repoDir)
		if err != nil {
			fmt.Fprintf(stderr, "slophound contract validate: %v\n", err)
			return 2
		}
		extraProtected = append(extraProtected, cfg.ProtectedPaths...)
	}

	var targetContract map[string]any
	var allContracts []map[string]any

	if inFile != "" {
		raw, srcName, code := readInput(inFile, stdin, stderr, "slophound contract validate")
		if code != 0 {
			return code
		}
		c, err := ParseText(raw, titleOv, idOv, srcName)
		if err != nil {
			fmt.Fprintf(stderr, "slophound contract validate: %v\n", err)
			return 1
		}
		errs := ValidateContract(c, extraProtected)
		if len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "slophound contract: %s\n", e)
			}
			return 1
		}
		targetContract = c
		allContracts = append(allContracts, c)
	}

	if dagPath != "" {
		dagNodes, err := LoadDAGContracts(dagPath, titleOv, idOv)
		if err != nil {
			fmt.Fprintf(stderr, "slophound contract validate: %v\n", err)
			return 2
		}

		seenIDs := make(map[string]bool)
		if targetContract != nil {
			if rawID, ok := targetContract["id"]; ok {
				seenIDs[normNodeID(fmt.Sprint(rawID))] = true
			}
		}

		for _, node := range dagNodes {
			nid := ""
			if rawID, ok := node.Contract["id"]; ok {
				nid = normNodeID(fmt.Sprint(rawID))
			}
			if targetContract != nil && nid != "" && seenIDs[nid] {
				continue
			}
			errs := ValidateContract(node.Contract, extraProtected)
			if len(errs) > 0 {
				for _, e := range errs {
					fmt.Fprintf(stderr, "slophound contract (%s): %s\n", node.Source, e)
				}
				return 1
			}
			allContracts = append(allContracts, node.Contract)
			if nid != "" {
				seenIDs[nid] = true
			}
		}
	}

	if cycle := DetectDAGCycle(allContracts); len(cycle) > 0 {
		fmt.Fprintf(stderr, "slophound contract: DAG cycle detected: %s\n", strings.Join(cycle, " -> "))
		return 1
	}

	if dagPath != "" {
		fmt.Fprintf(stdout, "slophound contract: valid (%d node(s), acyclic DAG)\n", len(allContracts))
	} else {
		fmt.Fprintln(stdout, "slophound contract: valid")
	}
	return 0
}

// ParseText parses either JSON or GitHub Issue Form Markdown into a normalized contract map.
func ParseText(raw, titleOverride, idOverride, sourceName string) (map[string]any, error) {
	raw = strings.TrimPrefix(raw, "\xef\xbb\xbf")
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		obj, err := decodeJSONObject(raw, sourceName)
		if err != nil {
			return nil, err
		}
		if titleOverride != "" {
			obj["title"] = titleOverride
		}
		if idOverride != "" {
			if posIntStrRe.MatchString(idOverride) {
				if n, err := strconv.Atoi(idOverride); err == nil {
					obj["id"] = n
				} else {
					obj["id"] = idOverride
				}
			} else {
				obj["id"] = idOverride
			}
		}
		if _, ok := obj["priority"]; !ok {
			obj["priority"] = 0
		}
		if _, ok := obj["task_dependencies"]; !ok {
			obj["task_dependencies"] = []any{}
		}
		if _, ok := obj["revision"]; !ok {
			obj["revision"] = 1
		}
		return obj, nil
	}
	return ParseMarkdown(raw, titleOverride, idOverride), nil
}

// ParseMarkdown parses GitHub Issue Form Markdown with fenced code-block awareness.
func ParseMarkdown(raw, titleOverride, idOverride string) map[string]any {
	lines := strings.Split(raw, "\n")
	detectedTitle := ""
	sections := make(map[string][]string)
	var currentKey string
	var buf []string

	inFence := false
	var fenceChar byte
	fenceLen := 0

	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)

		if inFence {
			if isFenceClose(trimmed, fenceChar, fenceLen) {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
			if currentKey != "" {
				buf = append(buf, line)
			}
			continue
		}

		if m := fenceOpenRe.FindStringSubmatch(trimmed); m != nil {
			inFence = true
			fenceChar = m[1][0]
			fenceLen = len(m[1])
			if currentKey != "" {
				buf = append(buf, line)
			}
			continue
		}

		if m := h3Re.FindStringSubmatch(line); m != nil {
			if currentKey != "" {
				sections[currentKey] = append([]string(nil), buf...)
			}
			key := strings.ToLower(strings.TrimSpace(m[1]))
			currentKey = headingMap[key]
			buf = buf[:0]
			continue
		}

		if currentKey == "" {
			if m := h1Re.FindStringSubmatch(line); m != nil && detectedTitle == "" {
				detectedTitle = strings.TrimSpace(m[1])
			}
			continue
		}
		buf = append(buf, line)
	}
	if currentKey != "" {
		sections[currentKey] = append([]string(nil), buf...)
	}

	sectionText := func(key string) string {
		rawLines := sections[key]
		joined := strings.TrimSpace(strings.Join(rawLines, "\n"))
		if isPlaceholder(joined) {
			return ""
		}
		return joined
	}

	sectionItems := func(key string, globMode bool) []string {
		out := make([]string, 0)
		for _, r := range sections[key] {
			st := strings.TrimSpace(r)
			if st == "" || isPlaceholder(st) {
				continue
			}
			var item string
			if globMode {
				item = stripGlobLine(st)
			} else {
				item = stripMarkdownItem(st)
			}
			if item != "" && !isPlaceholder(item) {
				out = append(out, item)
			}
		}
		return out
	}

	title := detectedTitle
	if strings.TrimSpace(titleOverride) != "" {
		title = strings.TrimSpace(titleOverride)
	}

	workCategory := ""
	if wc := sectionText("work_category"); wc != "" {
		workCategory = strings.TrimSpace(strings.Split(wc, "\n")[0])
	}

	var priority any = 0
	if pr := strings.TrimSpace(sectionText("priority")); pr != "" {
		if intSignedRe.MatchString(pr) {
			if n, err := strconv.Atoi(pr); err == nil {
				priority = n
			} else {
				priority = pr
			}
		} else {
			priority = pr
		}
	}

	var revision any = 1
	if rv := strings.TrimSpace(sectionText("revision")); rv != "" {
		if intSignedRe.MatchString(rv) {
			if n, err := strconv.Atoi(rv); err == nil {
				revision = n
			} else {
				revision = rv
			}
		} else {
			revision = rv
		}
	}

	reqChecks := make([]any, 0)
	for _, item := range sectionItems("required_checks", true) {
		low := strings.ToLower(item)
		if low == "none" || low == "n/a" {
			continue
		}
		reqChecks = append(reqChecks, item)
	}

	deps := make([]any, 0)
	if depsRaw := sectionText("task_dependencies"); depsRaw != "" {
		low := strings.ToLower(strings.TrimSpace(depsRaw))
		if low != "none" && low != "n/a" && low != "null" {
			for _, part := range depSplitRe.Split(depsRaw, -1) {
				tok := stripMarkdownItem(part)
				tLow := strings.ToLower(tok)
				if tok != "" && tLow != "none" && tLow != "n/a" && tLow != "_no response_" {
					deps = append(deps, tok)
				}
			}
		}
	}

	contract := map[string]any{
		"title":               title,
		"objective":           sectionText("objective"),
		"expected_outcome":    sectionText("expected_outcome"),
		"acceptance_criteria": toAnySlice(sectionItems("acceptance_criteria", false)),
		"invariants":          toAnySlice(sectionItems("invariants", false)),
		"allowed_paths":       toAnySlice(sectionItems("allowed_paths", true)),
		"required_checks":     reqChecks,
		"work_category":       workCategory,
		"priority":            priority,
		"task_dependencies":   deps,
		"revision":            revision,
	}

	if _, ok := sections["protected_paths"]; ok {
		contract["protected_paths"] = toAnySlice(sectionItems("protected_paths", true))
	}
	if _, ok := sections["held_paths"]; ok {
		contract["held_paths"] = toAnySlice(sectionItems("held_paths", true))
	}

	idVal := strings.TrimSpace(idOverride)
	if idVal == "" {
		idVal = sectionText("id")
	}
	if idVal != "" {
		if posIntStrRe.MatchString(idVal) {
			if n, err := strconv.Atoi(idVal); err == nil {
				contract["id"] = n
			} else {
				contract["id"] = idVal
			}
		} else {
			contract["id"] = idVal
		}
	}

	return contract
}

func isFenceClose(trimmed string, fenceChar byte, fenceLen int) bool {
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

// ValidateContract validates schema rules, path safety, and allowed_paths vs protected_paths overlaps.
func ValidateContract(c map[string]any, extraProtected []string) []string {
	var errs []string

	for _, req := range requiredContractFields {
		if _, ok := c[req]; !ok {
			errs = append(errs, fmt.Sprintf("contract.%s: missing required field", req))
		}
	}

	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		if !knownContractFields[k] {
			errs = append(errs, fmt.Sprintf("contract.%s: additional property not allowed", k))
			continue
		}
		v := c[k]
		switch k {
		case "id":
			if !isValidIDOrDep(v) {
				errs = append(errs, "contract.id: does not match any allowed schema variant")
			}
		case "title":
			errs = append(errs, validateString(v, "contract.title", 1, 200, nil, nil)...)
		case "objective":
			errs = append(errs, validateString(v, "contract.objective", 1, 0, nil, nil)...)
		case "expected_outcome":
			errs = append(errs, validateString(v, "contract.expected_outcome", 1, 0, nil, nil)...)
		case "acceptance_criteria":
			errs = append(errs, validateStringArray(v, "contract.acceptance_criteria", 1, 1, 0, nil)...)
		case "invariants":
			errs = append(errs, validateInvariants(v)...)
		case "allowed_paths":
			errs = append(errs, validateStringArray(v, "contract.allowed_paths", 1, 1, 200, pathRegex)...)
		case "protected_paths":
			errs = append(errs, validateStringArray(v, "contract.protected_paths", 0, 1, 200, pathRegex)...)
		case "held_paths":
			errs = append(errs, validateStringArray(v, "contract.held_paths", 0, 1, 200, pathRegex)...)
		case "required_checks":
			errs = append(errs, validateStringArray(v, "contract.required_checks", 0, 1, 100, checkRegex)...)
		case "work_category":
			errs = append(errs, validateString(v, "contract.work_category", 0, 0, allowedCategories, nil)...)
		case "priority":
			maxNine := 9
			errs = append(errs, validateInteger(v, "contract.priority", 0, &maxNine)...)
		case "task_dependencies":
			arr, ok := v.([]any)
			if !ok {
				errs = append(errs, "contract.task_dependencies: expected array")
			} else {
				for idx, item := range arr {
					if !isValidIDOrDep(item) {
						errs = append(errs, fmt.Sprintf("contract.task_dependencies[%d]: does not match any allowed schema variant", idx))
					}
				}
			}
		case "revision":
			errs = append(errs, validateInteger(v, "contract.revision", 1, nil)...)
		}
	}

	for _, field := range []string{"allowed_paths", "protected_paths", "held_paths"} {
		if arr, ok := toStringSlice(c[field]); ok {
			errs = append(errs, validatePathSafety(arr, field)...)
		}
	}
	errs = append(errs, validatePathSafety(extraProtected, "protected_paths")...)

	if len(errs) > 0 {
		return errs
	}

	protected := make([]string, 0, len(extraProtected))
	seenProt := make(map[string]bool)
	for _, p := range extraProtected {
		if !seenProt[p] {
			seenProt[p] = true
			protected = append(protected, p)
		}
	}
	if contractProt, ok := toStringSlice(c["protected_paths"]); ok {
		for _, p := range contractProt {
			if !seenProt[p] {
				seenProt[p] = true
				protected = append(protected, p)
			}
		}
	}

	if allowed, ok := toStringSlice(c["allowed_paths"]); ok {
		for _, allowedG := range allowed {
			for _, protG := range protected {
				if GlobsOverlap(allowedG, protG) {
					errs = append(errs, fmt.Sprintf("allowed_paths (%s) overlaps protected_paths (%s)", allowedG, protG))
				}
			}
		}
	}

	return errs
}

// DAGNode links a parsed contract to its source label for validation errors.
type DAGNode struct {
	Source   string
	Contract map[string]any
}

// LoadDAGContracts loads a directory of .json/.md contracts or a JSON/MD DAG file.
func LoadDAGContracts(dagPath, titleOverride, idOverride string) ([]DAGNode, error) {
	info, err := os.Stat(dagPath)
	if err != nil {
		return nil, fmt.Errorf("--dag path not found: %s", dagPath)
	}

	if info.IsDir() {
		entries, err := os.ReadDir(dagPath)
		if err != nil {
			return nil, err
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".json" || ext == ".md" {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		nodes := make([]DAGNode, 0, len(names))
		for _, fname := range names {
			fpath := filepath.Join(dagPath, fname)
			b, err := os.ReadFile(fpath)
			if err != nil {
				return nil, err
			}
			c, err := ParseText(string(b), "", "", fname)
			if err != nil {
				return nil, err
			}
			if _, ok := c["id"]; !ok {
				c["id"] = strings.TrimSuffix(fname, filepath.Ext(fname))
			}
			nodes = append(nodes, DAGNode{Source: fpath, Contract: c})
		}
		return nodes, nil
	}

	b, err := os.ReadFile(dagPath)
	if err != nil {
		return nil, err
	}
	raw := string(b)
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "{") {
		c, err := ParseText(raw, titleOverride, idOverride, dagPath)
		if err != nil {
			return nil, err
		}
		if _, ok := c["id"]; !ok {
			base := filepath.Base(dagPath)
			c["id"] = strings.TrimSuffix(base, filepath.Ext(base))
		}
		return []DAGNode{{Source: dagPath, Contract: c}}, nil
	}

	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON: %w", dagPath, err)
	}

	switch v := root.(type) {
	case []any:
		nodes := make([]DAGNode, 0, len(v))
		for idx, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s[%d]: DAG entry must be a JSON object", dagPath, idx)
			}
			c := cloneWithDefaults(m)
			if _, ok := c["id"]; !ok {
				c["id"] = strconv.Itoa(idx + 1)
			}
			nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s[%d]", dagPath, idx), Contract: c})
		}
		return nodes, nil
	case map[string]any:
		if tasksRaw, hasTasks := v["tasks"]; hasTasks {
			if tasksArr, ok := tasksRaw.([]any); ok {
				nodes := make([]DAGNode, 0, len(tasksArr))
				for idx, item := range tasksArr {
					m, ok := item.(map[string]any)
					if !ok {
						return nil, fmt.Errorf("%s.tasks[%d]: DAG entry must be a JSON object", dagPath, idx)
					}
					c := cloneWithDefaults(m)
					if _, ok := c["id"]; !ok {
						c["id"] = strconv.Itoa(idx + 1)
					}
					nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s.tasks[%d]", dagPath, idx), Contract: c})
				}
				return nodes, nil
			}
		}
		if _, hasTitle := v["title"]; hasTitle {
			if _, hasObj := v["objective"]; hasObj {
				c := cloneWithDefaults(v)
				if _, ok := c["id"]; !ok {
					base := filepath.Base(dagPath)
					c["id"] = strings.TrimSuffix(base, filepath.Ext(base))
				}
				return []DAGNode{{Source: dagPath, Contract: c}}, nil
			}
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		nodes := make([]DAGNode, 0, len(keys))
		for _, k := range keys {
			m, ok := v[k].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s.%s: DAG entry must be an object", dagPath, k)
			}
			c := cloneWithDefaults(m)
			if _, ok := c["id"]; !ok {
				c["id"] = k
			}
			nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s.%s", dagPath, k), Contract: c})
		}
		return nodes, nil
	default:
		return nil, fmt.Errorf("%s: unsupported DAG JSON root type", dagPath)
	}
}

// DetectDAGCycle checks task_dependencies for cycles using 3-color DFS (allowing diamond DAGs)
// and returns the exact cycle path if found.
func DetectDAGCycle(contracts []map[string]any) []string {
	graph := make(map[string][]string)
	display := make(map[string]string)

	for _, c := range contracts {
		rawIDVal, ok := c["id"]
		if !ok {
			continue
		}
		rawID := strings.TrimSpace(fmt.Sprint(rawIDVal))
		nid := normNodeID(rawID)
		if _, exists := display[nid]; !exists {
			display[nid] = rawID
		}
		var deps []string
		if depsRaw, ok := c["task_dependencies"].([]any); ok {
			for _, d := range depsRaw {
				dn := normNodeID(fmt.Sprint(d))
				if dn != "" {
					deps = append(deps, dn)
				}
			}
		} else if depsStr, ok := c["task_dependencies"].([]string); ok {
			for _, d := range depsStr {
				dn := normNodeID(d)
				if dn != "" {
					deps = append(deps, dn)
				}
			}
		}
		graph[nid] = deps
	}

	keys := make([]string, 0, len(graph))
	for k := range graph {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, nid := range keys {
		for _, dep := range graph[nid] {
			if dep == nid {
				lbl := display[nid]
				return []string{lbl, lbl}
			}
		}
	}

	state := make(map[string]int, len(graph)) // 0=unvisited, 1=visiting, 2=visited
	var stack []string

	var dfs func(u string) []string
	dfs = func(u string) []string {
		state[u] = 1
		stack = append(stack, u)
		for _, v := range graph[u] {
			if _, exists := graph[v]; !exists {
				continue
			}
			switch state[v] {
			case 1:
				idx := 0
				for i, x := range stack {
					if x == v {
						idx = i
						break
					}
				}
				cyc := make([]string, 0, len(stack)-idx+1)
				for _, x := range stack[idx:] {
					cyc = append(cyc, display[x])
				}
				cyc = append(cyc, display[v])
				return cyc
			case 0:
				if res := dfs(v); len(res) > 0 {
					return res
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[u] = 2
		return nil
	}

	for _, nid := range keys {
		if state[nid] == 0 {
			if res := dfs(nid); len(res) > 0 {
				return res
			}
		}
	}
	return nil
}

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

func isValidIDOrDep(v any) bool {
	if s, ok := v.(string); ok {
		ln := utf8.RuneCountInString(s)
		return ln >= 1 && ln <= 128
	}
	n, ok := asInt(v)
	return ok && n >= 1
}

func validateString(v any, path string, minLen, maxLen int, enum map[string]bool, pat *regexp.Regexp) []string {
	s, ok := v.(string)
	if !ok {
		return []string{fmt.Sprintf("%s: expected string", path)}
	}
	var errs []string
	ln := utf8.RuneCountInString(s)
	if minLen > 0 && ln < minLen {
		errs = append(errs, fmt.Sprintf("%s: string shorter than minLength %d", path, minLen))
	}
	if maxLen > 0 && ln > maxLen {
		errs = append(errs, fmt.Sprintf("%s: string exceeds maxLength %d", path, maxLen))
	}
	if enum != nil && !enum[s] {
		errs = append(errs, fmt.Sprintf("%s: value %q not in allowed enum", path, s))
	}
	if pat != nil && !pat.MatchString(s) {
		errs = append(errs, fmt.Sprintf("%s: value %q fails pattern %s", path, s, pat.String()))
	}
	return errs
}

func validateInteger(v any, path string, minVal int, maxVal *int) []string {
	n, ok := asInt(v)
	if !ok {
		return []string{fmt.Sprintf("%s: expected integer", path)}
	}
	var errs []string
	if n < minVal {
		errs = append(errs, fmt.Sprintf("%s: integer %d below minimum %d", path, n, minVal))
	}
	if maxVal != nil && n > *maxVal {
		errs = append(errs, fmt.Sprintf("%s: integer %d above maximum %d", path, n, *maxVal))
	}
	return errs
}

func validateStringArray(v any, path string, minItems, minLen, maxLen int, pat *regexp.Regexp) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{fmt.Sprintf("%s: expected array", path)}
	}
	var errs []string
	if minItems > 0 && len(arr) < minItems {
		errs = append(errs, fmt.Sprintf("%s: array has fewer than %d items", path, minItems))
	}
	for idx, item := range arr {
		errs = append(errs, validateString(item, fmt.Sprintf("%s[%d]", path, idx), minLen, maxLen, nil, pat)...)
	}
	return errs
}

func validateInvariants(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{"contract.invariants: expected array"}
	}
	var errs []string
	for idx, item := range arr {
		p := fmt.Sprintf("contract.invariants[%d]", idx)
		if s, isStr := item.(string); isStr {
			if utf8.RuneCountInString(s) < 1 {
				errs = append(errs, fmt.Sprintf("%s: does not match any allowed schema variant", p))
			}
			continue
		}
		if obj, isObj := item.(map[string]any); isObj {
			valid := true
			for k := range obj {
				if k != "id" && k != "description" {
					valid = false
					break
				}
			}
			idStr, hasID := obj["id"].(string)
			descStr, hasDesc := obj["description"].(string)
			idLen := utf8.RuneCountInString(idStr)
			if !hasID || !hasDesc || idLen < 1 || idLen > 64 || utf8.RuneCountInString(descStr) < 1 {
				valid = false
			}
			if !valid {
				errs = append(errs, fmt.Sprintf("%s: does not match any allowed schema variant", p))
			}
			continue
		}
		errs = append(errs, fmt.Sprintf("%s: does not match any allowed schema variant", p))
	}
	return errs
}

func validatePathSafety(globs []string, fieldName string) []string {
	var errs []string
	for _, g := range globs {
		if strings.HasPrefix(g, "/") || strings.HasPrefix(g, "\\") {
			errs = append(errs, fmt.Sprintf("%s: leading / forbidden in %q", fieldName, g))
		}
		norm := strings.ReplaceAll(g, "\\", "/")
		for _, seg := range strings.Split(norm, "/") {
			if seg == ".." {
				errs = append(errs, fmt.Sprintf("%s: .. traversal forbidden in %q", fieldName, g))
				break
			}
		}
	}
	return errs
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

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound contract <subcommand> [options]

Subcommands:
  parse <file-or-dash> [--title <title>] [--id <id>] [--out <json>]
      Parse a JSON contract or GitHub Issue Form Markdown into canonical contract JSON.
  validate [<file-or-dash>] [--title <title>] [--id <id>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]...
      Validate contract schema, path traversal/overlaps, and dependency DAG cycles.
`)
}

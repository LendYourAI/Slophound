package contract

import (
	"strconv"
	"strings"
)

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

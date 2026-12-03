package syncer

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

func findAgentsMarkerSpan(content string) (beginIdx, endIdx int, ok bool) {
	idxBegin := strings.Index(content, agentsMarkerBegin)
	idxStart := strings.Index(content, agentsMarkerStart)
	beginLen := 0
	switch {
	case idxBegin >= 0 && (idxStart < 0 || idxBegin <= idxStart):
		beginIdx = idxBegin
		beginLen = len(agentsMarkerBegin)
	case idxStart >= 0:
		beginIdx = idxStart
		beginLen = len(agentsMarkerStart)
	default:
		return 0, 0, false
	}
	rest := content[beginIdx+beginLen:]
	endRel := strings.Index(rest, agentsMarkerEnd)
	if endRel < 0 {
		return 0, 0, false
	}
	endIdx = beginIdx + beginLen + endRel + len(agentsMarkerEnd)
	return beginIdx, endIdx, true
}

func stripAgentsMarkerBlock(content string) (cleaned string, changed bool, empty bool) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	beginIdx, endIdx, ok := findAgentsMarkerSpan(norm)
	if !ok {
		return content, false, false
	}
	before := strings.TrimRight(norm[:beginIdx], "\n")
	after := strings.TrimLeft(norm[endIdx:], "\n")
	switch {
	case before == "" && after == "":
		cleaned = ""
	case before == "":
		cleaned = strings.TrimRight(after, "\n") + "\n"
	case after == "":
		cleaned = before + "\n"
	default:
		cleaned = before + "\n\n" + strings.TrimRight(after, "\n") + "\n"
	}
	trimmed := strings.TrimSpace(cleaned)
	empty = trimmed == "" || trimmed == "# AGENTS.md"
	return cleaned, true, empty
}

func upsertAiderConfigFile(targetDir, rootReal string) error {
	rel := ".aider.conf.yml"
	if err := assertNoSymlinkAncestors(targetDir, rootReal, rel); err != nil {
		return err
	}
	dst := filepath.Join(targetDir, rel)
	existingBytes, err := os.ReadFile(dst)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existing := ""
	if err == nil {
		existing = string(existingBytes)
	}
	updated := upsertAiderReadEntry(existing)
	if err == nil && updated == strings.ReplaceAll(existing, "\r\n", "\n") {
		return nil
	}
	return contract.WriteFileAtomic(dst, []byte(updated), 0o644)
}

func upsertAiderReadEntry(existing string) string {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	if strings.TrimSpace(norm) == "" {
		return "read:\n  - AGENTS.md\n"
	}
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		if !isTopLevelYAMLKey(ln, "read") {
			continue
		}
		afterColon := strings.TrimSpace(strings.SplitN(ln, ":", 2)[1])
		valPart, commentPart := splitYAMLComment(afterColon)
		if valPart == "" {
			indent := "  "
			lastItem := i
			for j := i + 1; j < len(lines); j++ {
				sub := lines[j]
				tr := strings.TrimSpace(sub)
				if tr == "" || strings.HasPrefix(tr, "#") {
					continue
				}
				if sub[0] != ' ' && sub[0] != '\t' {
					break
				}
				if itemVal, ok := parseYAMLListItem(tr); ok {
					indent = sub[:len(sub)-len(strings.TrimLeft(sub, " \t"))]
					lastItem = j
					if itemVal == "AGENTS.md" {
						return norm
					}
				}
			}
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:lastItem+1]...)
			out = append(out, indent+"- AGENTS.md")
			out = append(out, lines[lastItem+1:]...)
			return strings.Join(out, "\n") + "\n"
		}
		if strings.HasPrefix(valPart, "[") && strings.HasSuffix(valPart, "]") {
			items := parseFlowList(valPart)
			for _, it := range items {
				if it == "AGENTS.md" {
					return norm
				}
			}
			items = append(items, "AGENTS.md")
			lines[i] = "read: [" + strings.Join(items, ", ") + "]" + commentPart
			return strings.Join(lines, "\n") + "\n"
		}
		scalar := unquoteYAML(valPart)
		if scalar == "AGENTS.md" {
			return norm
		}
		out := make([]string, 0, len(lines)+2)
		out = append(out, lines[:i]...)
		out = append(out, "read:"+commentPart, "  - "+scalar, "  - AGENTS.md")
		out = append(out, lines[i+1:]...)
		return strings.Join(out, "\n") + "\n"
	}

	return strings.TrimRight(norm, "\n") + "\n\nread:\n  - AGENTS.md\n"
}

func removeAiderReadEntry(existing string) (string, bool, bool) {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if !isTopLevelYAMLKey(lines[i], "read") {
			continue
		}
		afterColon := strings.TrimSpace(strings.SplitN(lines[i], ":", 2)[1])
		valPart, commentPart := splitYAMLComment(afterColon)
		if valPart == "" {
			endBlock := i + 1
			var keptBlock []string
			removed := false
			for j := i + 1; j < len(lines); j++ {
				sub := lines[j]
				tr := strings.TrimSpace(sub)
				if tr != "" && !strings.HasPrefix(tr, "#") && sub[0] != ' ' && sub[0] != '\t' {
					break
				}
				endBlock = j + 1
				if itemVal, ok := parseYAMLListItem(tr); ok && itemVal == "AGENTS.md" {
					removed = true
					continue
				}
				keptBlock = append(keptBlock, sub)
			}
			if !removed {
				return existing, false, false
			}
			hasRemainingItem := false
			for _, kl := range keptBlock {
				if _, ok := parseYAMLListItem(strings.TrimSpace(kl)); ok {
					hasRemainingItem = true
					break
				}
			}
			out := make([]string, 0, len(lines))
			out = append(out, lines[:i]...)
			if hasRemainingItem {
				out = append(out, lines[i])
				out = append(out, keptBlock...)
			}
			out = append(out, lines[endBlock:]...)
			joined := strings.TrimSpace(strings.Join(out, "\n"))
			if joined == "" {
				return "", true, true
			}
			return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n", true, false
		}
		if strings.HasPrefix(valPart, "[") && strings.HasSuffix(valPart, "]") {
			items := parseFlowList(valPart)
			var kept []string
			removed := false
			for _, it := range items {
				if it == "AGENTS.md" {
					removed = true
					continue
				}
				kept = append(kept, it)
			}
			if !removed {
				return existing, false, false
			}
			out := make([]string, 0, len(lines))
			out = append(out, lines[:i]...)
			if len(kept) > 0 {
				out = append(out, "read: ["+strings.Join(kept, ", ")+"]"+commentPart)
			}
			out = append(out, lines[i+1:]...)
			joined := strings.TrimSpace(strings.Join(out, "\n"))
			if joined == "" {
				return "", true, true
			}
			return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n", true, false
		}
		if unquoteYAML(valPart) == "AGENTS.md" {
			out := append([]string(nil), lines[:i]...)
			out = append(out, lines[i+1:]...)
			joined := strings.TrimSpace(strings.Join(out, "\n"))
			if joined == "" {
				return "", true, true
			}
			return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n", true, false
		}
		return existing, false, false
	}
	return existing, false, false
}

func isTopLevelYAMLKey(line, key string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(line, "#") {
		return false
	}
	return strings.HasPrefix(line, key+":")
}

func splitYAMLComment(s string) (val, comment string) {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "#") {
		return "", " " + trimmed
	}
	if idx := strings.Index(trimmed, " #"); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx]), trimmed[idx:]
	}
	return trimmed, ""
}

func parseYAMLListItem(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "- ") && trimmed != "-" {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
	val, _ := splitYAMLComment(rest)
	return unquoteYAML(val), true
}

func parseFlowList(raw string) []string {
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(inner, ",") {
		v := unquoteYAML(strings.TrimSpace(part))
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

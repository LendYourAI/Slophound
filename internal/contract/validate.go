package contract

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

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

package phpvanilla

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/packs"
	"strings"
)

func checkPolicyFirst(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	modulesDir := strings.Trim(cfg.ModulesDir, "/")
	domainSubdir := strings.Trim(cfg.DomainSubdir, "/")
	contractsSubdir := strings.Trim(cfg.ContractsSubdir, "/")
	if modulesDir == "" || domainSubdir == "" {
		return nil
	}

	files := sc.findFiles([]string{modulesDir}, []string{"php"}, false)
	domainNeedle := "/" + domainSubdir + "/"
	contractsNeedle := "/" + contractsSubdir + "/"
	var findings []packs.Finding

	for _, relPath := range files {
		if !strings.Contains(relPath, domainNeedle) || strings.Contains(relPath, contractsNeedle) {
			continue
		}
		if pathMatchesAnyPrefix(relPath, cfg.Owners.PolicyExemptionDirs) {
			continue
		}
		inspectPolicyFile(sc.tokenize(relPath), relPath, cfg.Policy, &findings)
	}
	return findings
}

func inspectPolicyFile(tokens []Token, relPath string, policy PolicyConfig, findings *[]packs.Finding) {
	currentClass := ""
	braceDepth := 0
	classBraceDepth := -1

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}

		if tok.Text == "{" || tok.Kind == TokCurlyOpen || tok.Kind == TokDollarOpenCurly {
			braceDepth++
			continue
		}
		if tok.Text == "}" {
			if classBraceDepth >= 0 && braceDepth == classBraceDepth {
				currentClass = ""
				classBraceDepth = -1
			}
			if braceDepth > 0 {
				braceDepth--
			}
			continue
		}

		if tok.Kind == TokClass {
			prevIdx := PrevSignificantIndex(tokens, i)
			if prevIdx >= 0 && (tokens[prevIdx].Kind == TokDoubleColon || tokens[prevIdx].Kind == TokNew) {
				continue
			}
			nameIdx := NextSignificantIndex(tokens, i)
			if nameIdx >= 0 && tokens[nameIdx].Kind == TokIdent {
				currentClass = tokens[nameIdx].Text
				classBraceDepth = braceDepth + 1
			}
			continue
		}

		if currentClass == "" || tok.Kind != TokFunction || braceDepth != classBraceDepth {
			continue
		}

		methodIdx := NextSignificantIndex(tokens, i)
		if methodIdx < 0 || tokens[methodIdx].Kind != TokIdent {
			continue
		}
		methodName := tokens[methodIdx].Text
		if !isPublicMethod(tokens, i) {
			continue
		}

		isServiceClass := endsWithAny(currentClass, policy.ServiceSuffixes)
		mustCheck := strings.EqualFold(methodName, "handle") ||
			(isServiceClass && startsWithAnyFold(methodName, policy.MutatingMethodPrefixes))
		if !mustCheck {
			continue
		}

		parenIdx := NextSignificantIndex(tokens, methodIdx)
		if parenIdx < 0 || tokens[parenIdx].Text != "(" {
			continue
		}
		args, closeIdx, ok := ExtractCallArguments(tokens, parenIdx)
		if !ok {
			continue
		}

		if !firstParamIsActor(args, policy.ActorClass) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "policy-first",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("%s::%s() must accept %s as its first parameter", currentClass, methodName, policy.ActorClass),
			})
			continue
		}

		bodyOpenIdx := findMethodBodyOpen(tokens, closeIdx+1)
		if bodyOpenIdx < 0 {
			continue
		}

		if !firstStatementAuthorizes(tokens, bodyOpenIdx) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "policy-first",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("%s::%s() must call $this->*policy*->authorize*(...) as its first statement", currentClass, methodName),
			})
		}
	}
}

func isPublicMethod(tokens []Token, fnIndex int) bool {
	i := PrevSignificantIndex(tokens, fnIndex)
	for i >= 0 {
		switch tokens[i].Kind {
		case TokPrivate, TokProtected:
			return false
		case TokPublic:
			return true
		case TokStatic, TokFinal, TokAbstract:
			i = PrevSignificantIndex(tokens, i)
			continue
		default:
			return true
		}
	}
	return true
}

func firstParamIsActor(args [][]Token, actorClass string) bool {
	if len(args) == 0 {
		return false
	}
	for _, tok := range args[0] {
		if tok.Kind == TokVariable {
			break
		}
		if tok.Kind == TokIdent || tok.Kind == TokNameQualified || tok.Kind == TokNameFullyQualified {
			trimmed := strings.TrimLeft(tok.Text, "\\")
			parts := strings.Split(trimmed, "\\")
			if parts[len(parts)-1] == actorClass {
				return true
			}
		}
	}
	return false
}

func findMethodBodyOpen(tokens []Token, afterParenIdx int) int {
	for i := afterParenIdx; i < len(tokens); i++ {
		if tokens[i].Text == ";" {
			return -1
		}
		if tokens[i].Text == "{" {
			return i
		}
	}
	return -1
}

func firstStatementAuthorizes(tokens []Token, bodyOpenIdx int) bool {
	var stmt []Token
	for i := bodyOpenIdx + 1; i < len(tokens); i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}
		if tok.Text == ";" || tok.Text == "}" {
			break
		}
		stmt = append(stmt, tok)
		if len(stmt) >= 12 {
			break
		}
	}
	if len(stmt) < 6 {
		return false
	}
	return stmt[0].Kind == TokVariable &&
		stmt[0].Text == "$this" &&
		stmt[1].Kind == TokObjectOperator &&
		stmt[2].Kind == TokIdent &&
		strings.Contains(strings.ToLower(stmt[2].Text), "policy") &&
		stmt[3].Kind == TokObjectOperator &&
		stmt[4].Kind == TokIdent &&
		strings.HasPrefix(strings.ToLower(stmt[4].Text), "authorize") &&
		stmt[5].Text == "("
}

func endsWithAny(val string, suffixes []string) bool {
	for _, s := range suffixes {
		if s != "" && strings.HasSuffix(val, s) {
			return true
		}
	}
	return false
}

func startsWithAnyFold(val string, prefixes []string) bool {
	low := strings.ToLower(val)
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(low, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

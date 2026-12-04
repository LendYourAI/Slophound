package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/LendYourAI/slophound/internal/rules"
)

type rulesReport struct {
	Count int          `json:"count"`
	Rules []rules.Rule `json:"rules"`
}

func (a *App) runRules(args []string) int {
	var pack, category string
	format := "text"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printRulesUsage(a.Stdout)
			return 0
		case arg == "--pack":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound rules: --pack requires a value")
				return 2
			}
			pack = args[i+1]
			i++
		case strings.HasPrefix(arg, "--pack="):
			pack = strings.TrimPrefix(arg, "--pack=")
		case arg == "--category":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound rules: --category requires a value")
				return 2
			}
			category = args[i+1]
			i++
		case strings.HasPrefix(arg, "--category="):
			category = strings.TrimPrefix(arg, "--category=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound rules: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(a.Stderr, "slophound rules: unknown option: %s\n", arg)
			return 2
		default:
			fmt.Fprintf(a.Stderr, "slophound rules: unexpected argument: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound rules: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	matched := rules.Filter(pack, category)
	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, rulesReport{
			Count: len(matched),
			Rules: matched,
		}); err != nil {
			fmt.Fprintf(a.Stderr, "slophound rules: %v\n", err)
			return 2
		}
		return 0
	}

	if len(matched) == 0 {
		fmt.Fprintln(a.Stdout, "No rules matched.")
		return 0
	}

	tw := tabwriter.NewWriter(a.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tPACK\tCATEGORY\tSEVERITY\tTITLE")
	for _, r := range matched {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.ID, r.Pack, r.Category, r.Severity, r.Title)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(a.Stderr, "slophound rules: %v\n", err)
		return 2
	}
	fmt.Fprintf(a.Stdout, "\nShowing %d rule(s). Run 'slophound explain <RULE-ID>' for details.\n", len(matched))
	return 0
}

func (a *App) runExplain(args []string) int {
	var ruleID string
	format := "text"
	endOfFlags := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfFlags {
			switch {
			case arg == "--":
				endOfFlags = true
				continue
			case arg == "-h" || arg == "--help":
				printExplainUsage(a.Stdout)
				return 0
			case arg == "--format":
				if i+1 >= len(args) {
					fmt.Fprintln(a.Stderr, "slophound explain: --format requires a value")
					return 2
				}
				format = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--format="):
				format = strings.TrimPrefix(arg, "--format=")
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(a.Stderr, "slophound explain: unknown option: %s\n", arg)
				return 2
			}
		}
		if ruleID != "" {
			fmt.Fprintf(a.Stderr, "slophound explain: unexpected argument: %s\n", arg)
			return 2
		}
		ruleID = arg
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound explain: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	if strings.TrimSpace(ruleID) == "" {
		fmt.Fprintln(a.Stderr, "slophound explain: <RULE-ID> is required")
		printExplainUsage(a.Stderr)
		return 2
	}

	r, ok := rules.Lookup(ruleID)
	if !ok {
		fmt.Fprintf(a.Stderr, "slophound explain: unknown rule %q (run 'slophound rules' to list available rules)\n", ruleID)
		return 2
	}

	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, r); err != nil {
			fmt.Fprintf(a.Stderr, "slophound explain: %v\n", err)
			return 2
		}
		return 0
	}

	fmt.Fprintf(a.Stdout, "Rule:              %s\n", r.ID)
	fmt.Fprintf(a.Stdout, "Title:             %s\n", r.Title)
	fmt.Fprintf(a.Stdout, "Pack:              %s\n", r.Pack)
	fmt.Fprintf(a.Stdout, "Category:          %s\n", r.Category)
	fmt.Fprintf(a.Stdout, "Severity:          %s\n", r.Severity)
	fmt.Fprintf(a.Stdout, "Security Severity: %s\n", r.SecuritySeverity)
	fmt.Fprintf(a.Stdout, "\nRationale:\n%s\n", indentLines(r.Rationale, "  "))
	fmt.Fprintf(a.Stdout, "\nBad Example:\n%s\n", indentLines(r.BadExample, "  "))
	fmt.Fprintf(a.Stdout, "\nGood Example:\n%s\n", indentLines(r.GoodExample, "  "))
	return 0
}

func writeIndentedJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func indentLines(text, prefix string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func printRulesUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound rules [options]

List built-in Slophound guardrail rules from the central catalog.

Options:
  --pack <name>        Filter by pack (universal, go, typescript, python, rust, php-vanilla, sql-migrations, github-actions, plan)
  --category <name>    Filter by category (diff, security, slop, supply-chain, architecture, database, ci, plan, config)
  --format <text|json> Output format (default 'text')
  -h, --help           Show rules usage
`)
}

func printExplainUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound explain <RULE-ID> [options]

Show rationale, severity, pack, and Bad-vs-Good examples for a rule ID.

Options:
  --format <text|json> Output format (default 'text')
  -h, --help           Show explain usage
`)
}

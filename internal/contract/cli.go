package contract

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"io"
	"os"
	"path/filepath"
	"strings"
)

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

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound contract <subcommand> [options]

Subcommands:
  parse <file-or-dash> [--title <title>] [--id <id>] [--out <json>]
      Parse a JSON contract or GitHub Issue Form Markdown into canonical contract JSON.
  validate [<file-or-dash>] [--title <title>] [--id <id>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]...
      Validate contract schema, path traversal/overlaps, and dependency DAG cycles.
`)
}

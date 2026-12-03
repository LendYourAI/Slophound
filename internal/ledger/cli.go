package ledger

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/contract"
	"io"
	"strings"
)

// RunCLI dispatches `slophound verify <init|record|check>` and returns exit code 0, 1, or 2.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	return RunCLIWithDir(".", args, stdout, stderr)
}

// RunCLIWithDir dispatches `slophound verify` resolving relative default paths against workDir.
func RunCLIWithDir(workDir string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "init":
		return runInit(workDir, args[1:], stdout, stderr)
	case "record":
		return runRecord(workDir, args[1:], stdout, stderr)
	case "check":
		return runCheck(workDir, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "slophound verify: unknown subcommand: %s\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runInit(workDir string, args []string, stdout, stderr io.Writer) int {
	ledgerPath := DefaultLedgerFile
	var contractPath, titleOv string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUsage(stdout)
			return 0
		case arg == "--ledger":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify init: --ledger requires a value")
				return 2
			}
			ledgerPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--ledger="):
			ledgerPath = strings.TrimPrefix(arg, "--ledger=")
		case arg == "--contract":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify init: --contract requires a value")
				return 2
			}
			contractPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--contract="):
			contractPath = strings.TrimPrefix(arg, "--contract=")
		case arg == "--title":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify init: --title requires a value")
				return 2
			}
			titleOv = args[i+1]
			i++
		case strings.HasPrefix(arg, "--title="):
			titleOv = strings.TrimPrefix(arg, "--title=")
		default:
			fmt.Fprintf(stderr, "slophound verify init: unknown option: %s\n", arg)
			return 2
		}
	}

	resolvedLedger := resolvePath(workDir, ledgerPath)
	resolvedContract := ""
	if contractPath != "" {
		resolvedContract = resolvePath(workDir, contractPath)
	}

	contractInvs := make([]ContractInvariant, 0)
	var contractPtr *string
	if contractPath != "" {
		cPtr := contractPath
		contractPtr = &cPtr
		invs, code := loadContractInvariants(resolvedContract, titleOv, stderr, "slophound verify init")
		if code != 0 {
			return code
		}
		contractInvs = invs
	}

	ledger := Ledger{
		Version:            1,
		ContractPath:       contractPtr,
		ContractInvariants: contractInvs,
		Blocks:             map[string]BlockRecord{},
		InvariantTests:     map[string][]string{},
	}
	if err := writeLedger(resolvedLedger, ledger); err != nil {
		fmt.Fprintf(stderr, "slophound verify init: %v\n", err)
		return 2
	}

	fmt.Fprintf(stdout, "slophound verify: initialized ledger at %s\n", ledgerPath)
	return 0
}

func runRecord(workDir string, args []string, stdout, stderr io.Writer) int {
	ledgerPath := DefaultLedgerFile
	var blockName, stateTxt, transTxt, preTxt, postTxt, failTxt string
	var invItems, testItems []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUsage(stdout)
			return 0
		case arg == "--ledger":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --ledger requires a value")
				return 2
			}
			ledgerPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--ledger="):
			ledgerPath = strings.TrimPrefix(arg, "--ledger=")
		case arg == "--block":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --block requires a value")
				return 2
			}
			blockName = args[i+1]
			i++
		case strings.HasPrefix(arg, "--block="):
			blockName = strings.TrimPrefix(arg, "--block=")
		case arg == "--state":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --state requires a value")
				return 2
			}
			stateTxt = args[i+1]
			i++
		case strings.HasPrefix(arg, "--state="):
			stateTxt = strings.TrimPrefix(arg, "--state=")
		case arg == "--transitions":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --transitions requires a value")
				return 2
			}
			transTxt = args[i+1]
			i++
		case strings.HasPrefix(arg, "--transitions="):
			transTxt = strings.TrimPrefix(arg, "--transitions=")
		case arg == "--preconditions":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --preconditions requires a value")
				return 2
			}
			preTxt = args[i+1]
			i++
		case strings.HasPrefix(arg, "--preconditions="):
			preTxt = strings.TrimPrefix(arg, "--preconditions=")
		case arg == "--postconditions":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --postconditions requires a value")
				return 2
			}
			postTxt = args[i+1]
			i++
		case strings.HasPrefix(arg, "--postconditions="):
			postTxt = strings.TrimPrefix(arg, "--postconditions=")
		case arg == "--failure-modes":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --failure-modes requires a value")
				return 2
			}
			failTxt = args[i+1]
			i++
		case strings.HasPrefix(arg, "--failure-modes="):
			failTxt = strings.TrimPrefix(arg, "--failure-modes=")
		case arg == "--invariants":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --invariants requires a value")
				return 2
			}
			for _, part := range strings.Split(args[i+1], ",") {
				if p := strings.TrimSpace(part); p != "" {
					invItems = append(invItems, p)
				}
			}
			i++
		case strings.HasPrefix(arg, "--invariants="):
			for _, part := range strings.Split(strings.TrimPrefix(arg, "--invariants="), ",") {
				if p := strings.TrimSpace(part); p != "" {
					invItems = append(invItems, p)
				}
			}
		case arg == "--test":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify record: --test requires a value")
				return 2
			}
			if t := strings.TrimSpace(args[i+1]); t != "" {
				testItems = append(testItems, t)
			}
			i++
		case strings.HasPrefix(arg, "--test="):
			if t := strings.TrimSpace(strings.TrimPrefix(arg, "--test=")); t != "" {
				testItems = append(testItems, t)
			}
		default:
			fmt.Fprintf(stderr, "slophound verify record: unknown option: %s\n", arg)
			return 2
		}
	}

	if blockName == "" || stateTxt == "" || preTxt == "" || postTxt == "" || failTxt == "" || len(invItems) == 0 || len(testItems) == 0 {
		fmt.Fprintln(stderr, "slophound verify record: --block, --state, --preconditions, --postconditions, --invariants, --failure-modes, and --test are required")
		return 2
	}

	resolvedLedger := resolvePath(workDir, ledgerPath)
	ledger, code := readLedger(resolvedLedger, stderr, "slophound verify record", true)
	if code != 0 {
		return code
	}

	var invKeys []string
	seenKey := make(map[string]bool)
	for _, rawI := range invItems {
		k := contract.InvKey(rawI)
		if k != "" && !seenKey[k] {
			seenKey[k] = true
			invKeys = append(invKeys, k)
		}
	}
	if len(invKeys) == 0 || len(testItems) == 0 {
		fmt.Fprintln(stderr, "slophound verify record: at least one invariant and one test are required")
		return 2
	}

	existing := ledger.Blocks[blockName]
	mergedInvs := appendUnique(existing.Invariants, invKeys)
	mergedTests := appendUnique(existing.Tests, testItems)

	ledger.Blocks[blockName] = BlockRecord{
		State:          stateTxt,
		Transitions:    transTxt,
		Preconditions:  preTxt,
		Postconditions: postTxt,
		Invariants:     mergedInvs,
		FailureModes:   failTxt,
		Tests:          mergedTests,
	}

	if ledger.InvariantTests == nil {
		ledger.InvariantTests = make(map[string][]string)
	}
	for _, k := range invKeys {
		ledger.InvariantTests[k] = appendUnique(ledger.InvariantTests[k], testItems)
	}

	if err := writeLedger(resolvedLedger, ledger); err != nil {
		fmt.Fprintf(stderr, "slophound verify record: %v\n", err)
		return 2
	}

	fmt.Fprintf(stdout, "slophound verify: recorded block %s\n", blockName)
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound verify <subcommand> [options]

Subcommands:
  init [--ledger <file>] [--contract <file>] [--title <title>]
      Initialize a block verification ledger (default .slophound-ledger.json).
  record [--ledger <file>] --block <name> --state <text> --preconditions <text> --postconditions <text> --invariants <csv-or-repeated> --failure-modes <text> --test <test-name> [--transitions <text>]
      Record a verified block specification and map its invariants to passing test names.
  check [--ledger <file>] [--contract <file>] [--title <title>]
      Verify all recorded block and contract invariants map to at least one passing test.
`)
}

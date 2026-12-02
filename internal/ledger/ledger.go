package ledger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

// ContractInvariant records a declared invariant from a linked task contract.
type ContractInvariant struct {
	Key     string `json:"key"`
	Display string `json:"display"`
}

// BlockRecord tracks the six formal specification properties and passing tests for one block.
type BlockRecord struct {
	State          string   `json:"state"`
	Transitions    string   `json:"transitions"`
	Preconditions  string   `json:"preconditions"`
	Postconditions string   `json:"postconditions"`
	Invariants     []string `json:"invariants"`
	FailureModes   string   `json:"failure_modes"`
	Tests          []string `json:"tests"`
}

// Ledger stores block specifications and invariant-to-test verification mappings.
type Ledger struct {
	Version            int                    `json:"version"`
	ContractPath       *string                `json:"contract_path"`
	ContractInvariants []ContractInvariant    `json:"contract_invariants"`
	Blocks             map[string]BlockRecord `json:"blocks"`
	InvariantTests     map[string][]string    `json:"invariant_tests"`
}

// DefaultLedgerFile is the default ledger path in a repository.
const DefaultLedgerFile = ".slophound-ledger.json"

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

func runCheck(workDir string, args []string, stdout, stderr io.Writer) int {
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
				fmt.Fprintln(stderr, "slophound verify check: --ledger requires a value")
				return 2
			}
			ledgerPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--ledger="):
			ledgerPath = strings.TrimPrefix(arg, "--ledger=")
		case arg == "--contract":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify check: --contract requires a value")
				return 2
			}
			contractPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--contract="):
			contractPath = strings.TrimPrefix(arg, "--contract=")
		case arg == "--title":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound verify check: --title requires a value")
				return 2
			}
			titleOv = args[i+1]
			i++
		case strings.HasPrefix(arg, "--title="):
			titleOv = strings.TrimPrefix(arg, "--title=")
		default:
			fmt.Fprintf(stderr, "slophound verify check: unknown option: %s\n", arg)
			return 2
		}
	}

	resolvedLedger := resolvePath(workDir, ledgerPath)
	ledger, code := readLedger(resolvedLedger, stderr, "slophound verify check", false)
	if code != 0 {
		return code
	}

	if len(ledger.Blocks) == 0 {
		fmt.Fprintln(stderr, "slophound verify check: no verification blocks recorded in ledger")
		return 1
	}

	var failures []string
	var declaredOrder []string
	declaredDisplay := make(map[string]string)

	addDeclared := func(key, disp string) {
		if key != "" {
			if _, exists := declaredDisplay[key]; !exists {
				declaredOrder = append(declaredOrder, key)
				declaredDisplay[key] = disp
			}
		}
	}

	blockNames := make([]string, 0, len(ledger.Blocks))
	for bname := range ledger.Blocks {
		blockNames = append(blockNames, bname)
	}
	sort.Strings(blockNames)

	for _, bname := range blockNames {
		b := ledger.Blocks[bname]
		if strings.TrimSpace(b.State) == "" {
			failures = append(failures, fmt.Sprintf("block %s: missing state", bname))
		}
		if strings.TrimSpace(b.Preconditions) == "" {
			failures = append(failures, fmt.Sprintf("block %s: missing preconditions", bname))
		}
		if strings.TrimSpace(b.Postconditions) == "" {
			failures = append(failures, fmt.Sprintf("block %s: missing postconditions", bname))
		}
		if strings.TrimSpace(b.FailureModes) == "" {
			failures = append(failures, fmt.Sprintf("block %s: missing failure_modes", bname))
		}
		if len(b.Invariants) == 0 {
			failures = append(failures, fmt.Sprintf("block %s: no invariants declared", bname))
		}
		if len(b.Tests) == 0 {
			failures = append(failures, fmt.Sprintf("block %s: no passing tests recorded", bname))
		}
		for _, k := range b.Invariants {
			ks := contract.InvKey(k)
			addDeclared(ks, ks)
		}
	}

	for _, item := range ledger.ContractInvariants {
		k := strings.TrimSpace(item.Key)
		disp := strings.TrimSpace(item.Display)
		if disp == "" {
			disp = k
		}
		addDeclared(k, disp)
	}

	if contractPath != "" {
		resolvedContract := resolvePath(workDir, contractPath)
		invs, code := loadContractInvariants(resolvedContract, titleOv, stderr, "slophound verify check")
		if code != 0 {
			return code
		}
		for _, item := range invs {
			addDeclared(item.Key, item.Display)
		}
	}

	if len(declaredOrder) == 0 {
		failures = append(failures, "no invariants declared in ledger or contract")
	}

	for _, k := range declaredOrder {
		hasTest := false
		for _, t := range ledger.InvariantTests[k] {
			if strings.TrimSpace(t) != "" {
				hasTest = true
				break
			}
		}
		if !hasTest {
			failures = append(failures, fmt.Sprintf("unmapped invariant %s (0 passing tests recorded)", declaredDisplay[k]))
		}
	}

	if len(failures) > 0 {
		for _, f := range failures {
			fmt.Fprintf(stderr, "slophound verify: %s\n", f)
		}
		return 1
	}

	fmt.Fprintf(stdout, "slophound verify: %d invariant(s) verified across %d block(s)\n", len(declaredOrder), len(ledger.Blocks))
	return 0
}

func loadContractInvariants(contractPath, titleOv string, stderr io.Writer, prefix string) ([]ContractInvariant, int) {
	info, err := os.Stat(contractPath)
	if err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "%s: contract not found: %s\n", prefix, contractPath)
		return nil, 2
	}
	raw, err := os.ReadFile(contractPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: read %s: %v\n", prefix, contractPath, err)
		return nil, 2
	}
	c, err := contract.ParseText(string(raw), titleOv, "", contractPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", prefix, err)
		return nil, 1
	}
	var out []ContractInvariant
	if rawInvs, ok := c["invariants"].([]any); ok {
		for _, item := range rawInvs {
			k := contract.InvKey(item)
			if k != "" {
				out = append(out, ContractInvariant{
					Key:     k,
					Display: contract.InvDisplay(item),
				})
			}
		}
	}
	return out, 0
}

func readLedger(path string, stderr io.Writer, prefix string, hintInit bool) (Ledger, int) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		if hintInit {
			fmt.Fprintf(stderr, "%s: ledger not found: %s (run verify init first)\n", prefix, path)
		} else {
			fmt.Fprintf(stderr, "%s: ledger not found: %s\n", prefix, path)
		}
		return Ledger{}, 1
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "%s: read ledger: %v\n", prefix, err)
		return Ledger{}, 2
	}
	var rawMap map[string]any
	if err := json.Unmarshal(data, &rawMap); err != nil {
		fmt.Fprintf(stderr, "%s: invalid ledger JSON: %v\n", prefix, err)
		return Ledger{}, 2
	}
	if _, ok := rawMap["blocks"].(map[string]any); !ok {
		fmt.Fprintf(stderr, "%s: malformed ledger object\n", prefix)
		return Ledger{}, 2
	}

	var l Ledger
	if err := json.Unmarshal(data, &l); err != nil {
		fmt.Fprintf(stderr, "%s: invalid ledger JSON: %v\n", prefix, err)
		return Ledger{}, 2
	}
	if l.Blocks == nil {
		l.Blocks = map[string]BlockRecord{}
	}
	if l.InvariantTests == nil {
		l.InvariantTests = map[string][]string{}
	}
	if l.ContractInvariants == nil {
		l.ContractInvariants = []ContractInvariant{}
	}
	return l, 0
}

func writeLedger(path string, l Ledger) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return err
	}
	return contract.WriteFileAtomic(path, buf.Bytes(), 0o644)
}

func appendUnique(existing, additions []string) []string {
	out := make([]string, 0, len(existing)+len(additions))
	seen := make(map[string]bool, len(existing)+len(additions))
	for _, s := range existing {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range additions {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func resolvePath(workDir, p string) string {
	if p == "" || filepath.IsAbs(p) || strings.TrimSpace(workDir) == "" || workDir == "." {
		return p
	}
	return filepath.Join(workDir, p)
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

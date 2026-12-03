package ledger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/contract"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

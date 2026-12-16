package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/fspath"
)

const defaultProtocolVersion = "2024-11-05"

// ToolHandlers connects MCP tool invocations to Slophound commands without exiting the process.
type ToolHandlers struct {
	Check       func(args json.RawMessage, workDir string) (string, bool, error)
	Context     func(args json.RawMessage, workDir string) (string, bool, error)
	Status      func(args json.RawMessage, workDir string) (string, bool, error)
	Doctor      func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewPack     func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewGate     func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewSubmit   func(args json.RawMessage, workDir string) (string, bool, error)
	PrePR          func(args json.RawMessage, workDir string) (string, bool, error)
	PRMeta         func(args json.RawMessage, workDir string) (string, bool, error)
	Claim          func(args json.RawMessage, workDir string) (string, bool, error)
	PlanCheck      func(args json.RawMessage, workDir string) (string, bool, error)
	PlanPreview    func(args json.RawMessage, workDir string) (string, bool, error)
	PlanUnblock    func(args json.RawMessage, workDir string) (string, bool, error)
	Explain        func(args json.RawMessage, workDir string) (string, bool, error)
	Audit          func(args json.RawMessage, workDir string) (string, bool, error)
	MemoryForPaths func(args json.RawMessage, workDir string) (string, bool, error)
	MemoryPropose  func(args json.RawMessage, workDir string) (string, bool, error)
	MemoryStale    func(args json.RawMessage, workDir string) (string, bool, error)
	ContextCompile func(args json.RawMessage, workDir string) (string, bool, error)
	RunCompressed  func(args json.RawMessage, workDir string) (string, bool, error)
}

// Config configures the stdio JSON-RPC 2.0 MCP server.
type Config struct {
	Version  string
	WorkDir  string
	Handlers ToolHandlers
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

func absMCPRoot(rootDir string) (string, error) {
	trimmed := strings.TrimSpace(rootDir)
	if trimmed == "" {
		trimmed = "."
	}
	absRoot, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve root dir: %w", err)
	}
	return absRoot, nil
}

// ConfineDir verifies that candidate resolves inside rootDir without symlink escape.
// An empty candidate resolves to rootDir.
func ConfineDir(rootDir, candidate string) (string, error) {
	absRoot, err := absMCPRoot(rootDir)
	if err != nil {
		return "", err
	}
	dir, rootReal, err := fspath.ConfineRoot(absRoot)
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(candidate)
	if target == "" || target == "." {
		return rootReal, nil
	}
	if strings.ContainsRune(target, 0) {
		return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
	}
	for _, seg := range strings.Split(strings.ReplaceAll(target, "\\", "/"), "/") {
		if seg == ".." {
			return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
		}
	}

	var rel string
	if filepath.IsAbs(target) {
		cleaned := filepath.Clean(target)
		if fspath.IsWithinRoot(rootReal, cleaned) {
			rel, err = filepath.Rel(rootReal, cleaned)
		} else if dirAbs, aErr := filepath.Abs(dir); aErr == nil && fspath.IsWithinRoot(dirAbs, cleaned) {
			rel, err = filepath.Rel(dirAbs, cleaned)
		} else {
			return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
		}
	} else {
		if filepath.VolumeName(target) != "" || strings.HasPrefix(target, "/") || strings.HasPrefix(target, `\`) {
			return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
		}
		rel = filepath.Clean(target)
	}
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
	}
	if rel == "." {
		return rootReal, nil
	}

	segs := strings.Split(filepath.ToSlash(rel), "/")
	confined, exists, cErr := fspath.ConfineDir(rootReal, segs, false)
	if cErr != nil {
		return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root: %w", candidate, cErr)
	}
	if !exists {
		return "", fmt.Errorf("repo_dir %q does not exist", candidate)
	}
	return confined, nil
}

// ConfineFile verifies that candidate is a non-empty file path resolving inside rootDir without symlink escape.
func ConfineFile(rootDir, candidate string) (string, error) {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" || trimmed == "." {
		return "", fmt.Errorf("file is required")
	}
	absRoot, err := absMCPRoot(rootDir)
	if err != nil {
		return "", err
	}
	resolved, err := fspath.ConfineExistingFile(absRoot, trimmed)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "outside repository root") || strings.Contains(msg, "traversal") || strings.Contains(msg, "symlink") {
			return "", fmt.Errorf("file %q resolves outside MCP workspace root: %w", candidate, err)
		}
		return "", err
	}
	return resolved, nil
}

// ServeStdio reads line-delimited JSON-RPC 2.0 requests from in and writes responses strictly to out.
// Diagnostic notes go exclusively to errOut so stdout never carries non-protocol bytes.
func ServeStdio(in io.Reader, out, errOut io.Writer, cfg Config) error {
	if in == nil {
		in = strings.NewReader("")
	}
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "0.6.0-alpha"
	}
	if strings.TrimSpace(cfg.WorkDir) == "" {
		cfg.WorkDir = "."
	}

	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				if resp, shouldWrite := handleMessage([]byte(trimmed), cfg); shouldWrite {
					if wErr := writeResponse(out, resp); wErr != nil {
						fmt.Fprintf(errOut, "slophound mcp: write error: %v\n", wErr)
						return wErr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			fmt.Fprintf(errOut, "slophound mcp: read error: %v\n", err)
			return err
		}
	}
}

func writeResponse(out io.Writer, resp rpcResponse) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_, err = out.Write(payload)
	return err
}

func handleMessage(raw []byte, cfg Config) (rpcResponse, bool) {
	var probe any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		}, true
	}
	if _, isObj := probe.(map[string]any); !isObj {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32600, Message: "invalid request"},
		}, true
	}

	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32600, Message: "invalid request"},
		}, true
	}

	trimmedID := bytes.TrimSpace(req.ID)
	hasID := len(trimmedID) > 0
	respID := req.ID
	if !hasID {
		respID = json.RawMessage("null")
	}

	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      respID,
			Error:   &rpcError{Code: -32600, Message: "invalid request"},
		}, true
	}

	// Valid JSON-RPC 2.0 notifications omit "id" (or pass null id on notifications/*) and produce zero stdout response.
	isNotification := !hasID || (string(trimmedID) == "null" && strings.HasPrefix(req.Method, "notifications/"))
	if isNotification {
		return rpcResponse{}, false
	}

	switch req.Method {
	case "initialize":
		proto := defaultProtocolVersion
		var p initializeParams
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) == nil {
			if pv := strings.TrimSpace(p.ProtocolVersion); pv == "2024-11-05" || pv == "2025-03-26" {
				proto = pv
			}
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "slophound",
					"version": cfg.Version,
				},
			},
		}, true

	case "ping":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, true

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		}, true

	case "tools/call":
		var call toolCallParams
		if len(req.Params) == 0 || json.Unmarshal(req.Params, &call) != nil || strings.TrimSpace(call.Name) == "" {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
			}, true
		}
		text, isErr, err := dispatchToolCall(call.Name, call.Arguments, cfg)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: err.Error()},
			}, true
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{
						"type": "text",
						"text": text,
					},
				},
				"isError": isErr,
			},
		}, true

	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}, true
	}
}

func dispatchToolCall(name string, args json.RawMessage, cfg Config) (string, bool, error) {
	trimmedArgs := bytes.TrimSpace(args)
	if len(trimmedArgs) == 0 || string(trimmedArgs) == "null" {
		trimmedArgs = []byte("{}")
	}
	var handler func(json.RawMessage, string) (string, bool, error)
	switch name {
	case "slophound_check":
		handler = cfg.Handlers.Check
	case "slophound_context":
		handler = cfg.Handlers.Context
	case "slophound_status":
		handler = cfg.Handlers.Status
	case "slophound_doctor":
		handler = cfg.Handlers.Doctor
	case "slophound_review_pack":
		handler = cfg.Handlers.ReviewPack
	case "slophound_review_gate":
		handler = cfg.Handlers.ReviewGate
	case "slophound_review_submit":
		handler = cfg.Handlers.ReviewSubmit
	case "slophound_pre_pr":
		handler = cfg.Handlers.PrePR
	case "slophound_pr_meta":
		handler = cfg.Handlers.PRMeta
	case "slophound_claim":
		handler = cfg.Handlers.Claim
	case "slophound_plan_check":
		handler = cfg.Handlers.PlanCheck
	case "slophound_plan_preview":
		handler = cfg.Handlers.PlanPreview
	case "slophound_plan_unblock":
		handler = cfg.Handlers.PlanUnblock
	case "slophound_explain":
		handler = cfg.Handlers.Explain
	case "slophound_audit":
		handler = cfg.Handlers.Audit
	case "memory_for_paths":
		handler = cfg.Handlers.MemoryForPaths
	case "memory_propose":
		handler = cfg.Handlers.MemoryPropose
	case "memory_stale":
		handler = cfg.Handlers.MemoryStale
	case "context_compile":
		handler = cfg.Handlers.ContextCompile
	case "run_compressed":
		handler = cfg.Handlers.RunCompressed
	default:
		return "", false, fmt.Errorf("unknown tool %q", name)
	}
	if handler == nil {
		return "", false, fmt.Errorf("tool handler %q is not configured", name)
	}
	return handler(trimmedArgs, cfg.WorkDir)
}

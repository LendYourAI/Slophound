package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const defaultProtocolVersion = "2024-11-05"

// ToolHandlers connects MCP tool invocations to Slophound commands without exiting the process.
type ToolHandlers struct {
	Check       func(args json.RawMessage, workDir string) (string, bool, error)
	Context     func(args json.RawMessage, workDir string) (string, bool, error)
	Status      func(args json.RawMessage, workDir string) (string, bool, error)
	Doctor      func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewPack  func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewGate  func(args json.RawMessage, workDir string) (string, bool, error)
	PlanCheck   func(args json.RawMessage, workDir string) (string, bool, error)
	PlanPreview func(args json.RawMessage, workDir string) (string, bool, error)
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

// ConfineDir verifies that candidate resolves inside rootDir without symlink escape.
// An empty candidate resolves to rootDir.
func ConfineDir(rootDir, candidate string) (string, error) {
	return confineTarget(rootDir, candidate, true, true, "repo_dir")
}

// ConfineFile verifies that candidate is a non-empty file path resolving inside rootDir without symlink escape.
func ConfineFile(rootDir, candidate string) (string, error) {
	return confineTarget(rootDir, candidate, false, false, "file")
}

func confineTarget(rootDir, candidate string, allowEmpty, wantDir bool, fieldName string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "."
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve root dir: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("eval root symlinks: %w", err)
	}

	target := strings.TrimSpace(candidate)
	if target == "" || target == "." {
		if !allowEmpty {
			return "", fmt.Errorf("%s is required", fieldName)
		}
		return rootReal, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootReal, target)
	}
	cleaned := filepath.Clean(target)
	if preRel, rErr := filepath.Rel(rootReal, cleaned); rErr != nil || preRel == ".." || strings.HasPrefix(preRel, ".."+string(filepath.Separator)) || filepath.IsAbs(preRel) {
		return "", fmt.Errorf("%s %q resolves outside MCP workspace root", fieldName, candidate)
	}
	targetReal, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", fmt.Errorf("resolve %s %q: %w", fieldName, candidate, err)
	}
	info, err := os.Stat(targetReal)
	if err != nil {
		return "", fmt.Errorf("%s %q is not accessible: %w", fieldName, candidate, err)
	}
	if wantDir && !info.IsDir() {
		return "", fmt.Errorf("%s %q is not an accessible directory", fieldName, candidate)
	}
	if !wantDir && info.IsDir() {
		return "", fmt.Errorf("%s %q is a directory, expected a file", fieldName, candidate)
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return "", fmt.Errorf("confine %s %q: %w", fieldName, candidate, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s %q resolves outside MCP workspace root", fieldName, candidate)
	}
	return targetReal, nil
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
		cfg.Version = "0.5.1-alpha"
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
	case "slophound_plan_check":
		handler = cfg.Handlers.PlanCheck
	case "slophound_plan_preview":
		handler = cfg.Handlers.PlanPreview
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

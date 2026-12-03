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
	Check      func(args json.RawMessage, workDir string) (string, bool, error)
	Status     func(args json.RawMessage, workDir string) (string, bool, error)
	Doctor     func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewPack func(args json.RawMessage, workDir string) (string, bool, error)
	ReviewGate func(args json.RawMessage, workDir string) (string, bool, error)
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
		return rootReal, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootReal, target)
	}
	cleaned := filepath.Clean(target)
	if preRel, rErr := filepath.Rel(rootReal, cleaned); rErr != nil || preRel == ".." || strings.HasPrefix(preRel, ".."+string(filepath.Separator)) || filepath.IsAbs(preRel) {
		return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
	}
	targetReal, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", fmt.Errorf("resolve repo_dir %q: %w", candidate, err)
	}
	info, err := os.Stat(targetReal)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("repo_dir %q is not an accessible directory", candidate)
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return "", fmt.Errorf("confine repo_dir %q: %w", candidate, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("repo_dir %q resolves outside MCP workspace root", candidate)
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
		cfg.Version = "0.3.0"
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
	case "slophound_status":
		handler = cfg.Handlers.Status
	case "slophound_doctor":
		handler = cfg.Handlers.Doctor
	case "slophound_review_pack":
		handler = cfg.Handlers.ReviewPack
	case "slophound_review_gate":
		handler = cfg.Handlers.ReviewGate
	default:
		return "", false, fmt.Errorf("unknown tool %q", name)
	}
	if handler == nil {
		return "", false, fmt.Errorf("tool handler %q is not configured", name)
	}
	return handler(trimmedArgs, cfg.WorkDir)
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "slophound_check",
			"description": "Inspect staged or git-diff changes for AI slop, secrets, path violations, config weakening, and stack-specific hazards.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":       map[string]any{"type": "string", "description": "Base git ref for diff comparison"},
					"head":       map[string]any{"type": "string", "description": "Head git ref for diff comparison"},
					"staged":     map[string]any{"type": "boolean", "description": "Inspect staged index diff (--staged)"},
					"skip_paths": map[string]any{"type": "boolean", "description": "Skip allowed/protected/held path checks"},
					"packs":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Explicit language/surface packs"},
					"format":     map[string]any{"type": "string", "enum": []string{"text", "json", "github"}, "description": "Output format (default text)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_status",
			"description": "Report current repository task-board issue leases, paused-quota expiries, and PR review queues.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":     map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"format":   map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_doctor",
			"description": "Audit local repository readiness: git, gh auth, .slophound.json, stack packs, git hooks, IDE rules, Claude hooks, and MCP config.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
					"format":   map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
				},
			},
		},
		{
			"name":        "slophound_review_pack",
			"description": "Build a prompt-injection-fenced PR review dossier with metadata checks and local diff summary.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pr"},
				"properties": map[string]any{
					"pr":              map[string]any{"type": "integer", "description": "Pull request number"},
					"repo":            map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"allow_same_user": map[string]any{"type": "boolean", "description": "Allow dossier generation when reviewer matches author"},
					"repo_dir":        map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_review_gate",
			"description": "Evaluate bounded 3-round convergence, checked HEAD match, defect count, NIT tracking, and circuit breaker state on a PR.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pr"},
				"properties": map[string]any{
					"pr":         map[string]any{"type": "integer", "description": "Pull request number"},
					"repo":       map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"max_rounds": map[string]any{"type": "integer", "description": "Maximum review rounds before CIRCUIT-BREAKER (default 3)"},
					"format":     map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
	}
}

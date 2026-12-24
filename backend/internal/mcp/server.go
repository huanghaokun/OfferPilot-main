// Package mcp implements a dependency-free Model Context Protocol (MCP)
// JSON-RPC 2.0 server supporting both stdio (IDE/Coding Agent) and Streamable
// HTTP transports.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
)

const ProtocolVersion = "2024-11-05"

// JSON-RPC 2.0 error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type ToolHandler func(ctx context.Context, arguments json.RawMessage) (any, error)

type ResourceDefinition struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type ResourceReader func(ctx context.Context) (string, error)

type registeredTool struct {
	def     ToolDefinition
	handler ToolHandler
}

type registeredResource struct {
	def    ResourceDefinition
	reader ResourceReader
}

// Server dispatches MCP JSON-RPC 2.0 requests over stdio or HTTP.
type Server struct {
	name      string
	version   string
	mu        sync.RWMutex
	tools     map[string]registeredTool
	resources map[string]registeredResource
}

func NewServer(name, version string) *Server {
	if strings.TrimSpace(name) == "" {
		name = "offerpilot-mcp"
	}
	if strings.TrimSpace(version) == "" {
		version = "0.4.1"
	}
	return &Server{
		name:      name,
		version:   version,
		tools:     make(map[string]registeredTool),
		resources: make(map[string]registeredResource),
	}
}

func (s *Server) RegisterTool(def ToolDefinition, handler ToolHandler) error {
	if strings.TrimSpace(def.Name) == "" {
		return errors.New("mcp: tool name is required")
	}
	if handler == nil {
		return errors.New("mcp: tool handler is required")
	}
	if def.InputSchema == nil {
		def.InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[def.Name] = registeredTool{def: def, handler: handler}
	return nil
}

func (s *Server) RegisterResource(def ResourceDefinition, reader ResourceReader) error {
	if strings.TrimSpace(def.URI) == "" {
		return errors.New("mcp: resource URI is required")
	}
	if reader == nil {
		return errors.New("mcp: resource reader is required")
	}
	if def.MimeType == "" {
		def.MimeType = "application/json"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources[def.URI] = registeredResource{def: def, reader: reader}
	return nil
}

// HandleRequest executes a single JSON-RPC 2.0 message. Returns nil when the
// message is a notification (no ID).
func (s *Server) HandleRequest(ctx context.Context, req Request) *Response {
	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, CodeInvalidRequest, "jsonrpc must be 2.0")
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return &Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"serverInfo": map[string]string{
					"name":    s.name,
					"version": s.version,
				},
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
				},
			},
		}
	case "notifications/initialized":
		if isNotification {
			return nil
		}
		return &Response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "ping":
		return &Response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return &Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": s.listTools()},
		}
	case "tools/call":
		return s.handleToolCall(ctx, req)
	case "resources/list":
		return &Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": s.listResources()},
		}
	case "resources/read":
		return s.handleResourceRead(ctx, req)
	default:
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, CodeMethodNotFound, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func (s *Server) listTools() []ToolDefinition {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ToolDefinition, 0, len(names))
	for _, name := range names {
		out = append(out, s.tools[name].def)
	}
	return out
}

func (s *Server) listResources() []ResourceDefinition {
	s.mu.RLock()
	defer s.mu.RUnlock()
	uris := make([]string, 0, len(s.resources))
	for uri := range s.resources {
		uris = append(uris, uri)
	}
	sort.Strings(uris)
	out := make([]ResourceDefinition, 0, len(uris))
	for _, uri := range uris {
		out = append(out, s.resources[uri].def)
	}
	return out
}

func (s *Server) handleToolCall(ctx context.Context, req Request) *Response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return errorResponse(req.ID, CodeInvalidParams, "tools/call requires a non-empty tool name")
	}

	s.mu.RLock()
	tool, ok := s.tools[params.Name]
	s.mu.RUnlock()
	if !ok {
		return errorResponse(req.ID, CodeInvalidParams, fmt.Sprintf("unknown tool: %s", params.Name))
	}

	result, err := tool.handler(ctx, params.Arguments)
	if err != nil {
		return &Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"isError": true,
				"content": []map[string]string{
					{"type": "text", "text": err.Error()},
				},
			},
		}
	}

	var text string
	switch v := result.(type) {
	case string:
		text = v
	default:
		encoded, marshalErr := json.MarshalIndent(v, "", "  ")
		if marshalErr != nil {
			return errorResponse(req.ID, CodeInternalError, "failed to serialize tool result")
		}
		text = string(encoded)
	}
	return &Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"isError": false,
			"content": []map[string]string{
				{"type": "text", "text": text},
			},
		},
	}
}

func (s *Server) handleResourceRead(ctx context.Context, req Request) *Response {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return errorResponse(req.ID, CodeInvalidParams, "resources/read requires uri")
	}

	s.mu.RLock()
	res, ok := s.resources[params.URI]
	s.mu.RUnlock()
	if !ok {
		return errorResponse(req.ID, CodeInvalidParams, fmt.Sprintf("unknown resource: %s", params.URI))
	}

	content, err := res.reader(ctx)
	if err != nil {
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return &Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []map[string]string{
				{
					"uri":      res.def.URI,
					"mimeType": res.def.MimeType,
					"text":     content,
				},
			},
		},
	}
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 messages from r and writes
// responses to w until EOF or ctx cancellation.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	encoder := json.NewEncoder(w)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req Request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if writeErr := encoder.Encode(errorResponse(nil, CodeParseError, "invalid JSON-RPC payload")); writeErr != nil {
				return writeErr
			}
			continue
		}
		if resp := s.HandleRequest(ctx, req); resp != nil {
			if writeErr := encoder.Encode(resp); writeErr != nil {
				return writeErr
			}
		}
	}
	return scanner.Err()
}

// ServeHTTP exposes the MCP server over Streamable HTTP (POST JSON-RPC 2.0).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeRPCJSON(w, http.StatusBadRequest, errorResponse(nil, CodeParseError, "unable to read request body"))
		return
	}
	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPCJSON(w, http.StatusBadRequest, errorResponse(nil, CodeParseError, "invalid JSON-RPC payload"))
		return
	}
	resp := s.HandleRequest(r.Context(), req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPCJSON(w, http.StatusOK, resp)
}

func writeRPCJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func errorResponse(id json.RawMessage, code int, message string) *Response {
	return &Response{
		JSONRPC: "2.0",
		ID:      id,
		Error: &RPCError{
			Code:    code,
			Message: message,
		},
	}
}

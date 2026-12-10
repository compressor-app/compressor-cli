package cli

// A Model Context Protocol server over standard input and output: one JSON-RPC
// message per line. It offers tools and nothing else, which is small enough to
// speak directly, so the CLI stays free of dependencies.
//
// Standard output carries the protocol and only the protocol. Anything meant
// for a person goes to standard error.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Newest first. A client that asks for one of these gets it; any other gets the newest.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type ToolResult struct {
	// What the assistant reads, and the same as data for clients that take structured results.
	Structured *OM
	// Used when there is no structured result.
	Text string
	// The tool ran but did not do what was asked.
	IsError bool
}

// ToolCall is what a running tool knows about the request that started it.
type ToolCall struct {
	// Cancelled when the client cancels the request or disconnects.
	Context context.Context
	// Tells the client how far along a long call is. total is negative when it
	// is not known. Does nothing when the client did not ask.
	Progress func(done, total float64, message string)
}

type ToolAnnotations struct {
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

type Tool struct {
	Name        string
	Title       string
	Description string
	// JSON Schema of the arguments, as text so that it keeps its order.
	InputSchema string
	Annotations ToolAnnotations
	Run         func(args *OM, call *ToolCall) (*ToolResult, error)
}

func (t *Tool) schema() json.RawMessage {
	var compact bytes.Buffer

	json.Compact(&compact, []byte(t.InputSchema))

	return compact.Bytes()
}

func (t *Tool) describe(withAnnotations bool) *OM {
	description := NewOM("name", t.Name, "title", t.Title, "description", t.Description, "inputSchema", t.schema())

	if withAnnotations {
		description.Set("annotations", NewOM(
			"title", t.Title,
			"readOnlyHint", t.Annotations.ReadOnly,
			"destructiveHint", t.Annotations.Destructive,
			"idempotentHint", t.Annotations.Idempotent,
			"openWorldHint", t.Annotations.OpenWorld,
		))
	}

	return description
}

// ToolInputError means the arguments of a call are wrong. It is reported to
// the assistant so it can correct itself.
type ToolInputError struct {
	Message string
}

func (e *ToolInputError) Error() string {
	return e.Message
}

func toolError(format string, args ...any) *ToolInputError {
	return &ToolInputError{Message: fmt.Sprintf(format, args...)}
}

type ServerOptions struct {
	Name    string
	Title   string
	Version string
	// Told to the assistant once, when it connects.
	Instructions string
	Tools        []*Tool
	Input        io.Reader
	Output       io.Writer
	Log          func(line string)
}

const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  *string         `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpServer struct {
	options ServerOptions
	writeMu sync.Mutex
	closed  bool

	runMu   sync.Mutex
	running map[string]context.CancelFunc
	calls   sync.WaitGroup
}

var jsonNull = json.RawMessage("null")

func hasID(id json.RawMessage) bool {
	return len(id) > 0 && !bytes.Equal(id, jsonNull)
}

func (s *mcpServer) send(message *OM) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if s.closed {
		return
	}

	line := NewOM("jsonrpc", "2.0")

	for _, key := range message.Keys() {
		value, _ := message.Get(key)
		line.Set(key, value)
	}

	if _, err := io.WriteString(s.options.Output, toJSON(line)+"\n"); err != nil {
		s.closed = true
	}
}

func (s *mcpServer) reply(id json.RawMessage, result *OM) {
	s.send(NewOM("id", id, "result", result))
}

func (s *mcpServer) refuse(id json.RawMessage, code int, message string) {
	if !hasID(id) {
		id = jsonNull
	}

	s.send(NewOM("id", id, "error", NewOM("code", code, "message", message)))
}

func (s *mcpServer) call(id json.RawMessage, params *OM) {
	name, _ := params.Get("name")

	var tool *Tool

	for _, candidate := range s.options.Tools {
		if candidate.Name == name {
			tool = candidate
		}
	}

	if tool == nil {
		s.refuse(id, invalidParams, "Unknown tool: "+show(name))
		return
	}

	args := NewOM()

	if given, ok := params.Get("arguments"); ok && given != nil {
		object, isObject := given.(*OM)

		if !isObject {
			s.refuse(id, invalidParams, "The arguments of a tool are an object")
			return
		}

		args = object
	}

	ctx, cancel := context.WithCancel(context.Background())
	key := string(id)

	var token any
	hasToken := false

	if meta := params.Obj("_meta"); meta != nil {
		token, hasToken = meta.Get("progressToken")
	}

	s.runMu.Lock()
	s.running[key] = cancel
	s.runMu.Unlock()

	s.calls.Add(1)

	go func() {
		defer s.calls.Done()

		toolCall := &ToolCall{
			Context: ctx,
			Progress: func(done, total float64, message string) {
				if !hasToken || ctx.Err() != nil {
					return
				}

				notice := NewOM("progressToken", token, "progress", done)

				if total >= 0 {
					notice.Set("total", total)
				}

				s.send(NewOM("method", "notifications/progress", "params", notice.Set("message", message)))
			},
		}

		result, err := callTool(tool, args, toolCall)

		if err != nil {
			// A failed tool is a result the assistant can read and act on,
			// not a protocol error.
			var inputError *ToolInputError

			if !errors.As(err, &inputError) {
				s.options.Log(fmt.Sprintf("%s failed: %s", tool.Name, err))
			}

			result = &ToolResult{Text: err.Error(), IsError: true}
		}

		s.runMu.Lock()
		delete(s.running, key)
		s.runMu.Unlock()

		// A cancelled request gets no answer.
		cancelled := ctx.Err() != nil

		cancel()

		if cancelled {
			return
		}

		text := result.Text

		if result.Structured != nil {
			text = prettyJSON(result.Structured)
		}

		answer := NewOM("content", []*OM{NewOM("type", "text", "text", text)})

		if result.Structured != nil {
			answer.Set("structuredContent", result.Structured)
		}

		if result.IsError {
			answer.Set("isError", true)
		}

		s.reply(id, answer)
	}()
}

// callTool runs a tool and turns a crash inside it into an error.
func callTool(tool *Tool, args *OM, call *ToolCall) (result *ToolResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("internal error: %v", recovered)
		}
	}()

	return tool.Run(args, call)
}

func (s *mcpServer) handle(raw json.RawMessage) {
	var message rpcMessage

	if err := json.Unmarshal(raw, &message); err != nil || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		s.refuse(nil, invalidRequest, "Not a JSON-RPC 2.0 message")
		return
	}

	if message.JSONRPC != "2.0" {
		s.refuse(message.ID, invalidRequest, "Not a JSON-RPC 2.0 message")
		return
	}

	// A response to something we sent. We send no requests, so there is nothing to match.
	if message.Method == nil {
		return
	}

	method := *message.Method
	params := NewOM()

	if len(message.Params) > 0 {
		if object, ok := parseBody(message.Params).(*OM); ok {
			params = object
		}
	}

	// Notifications carry no ID and get no answer.
	if !hasID(message.ID) {
		if method == "notifications/cancelled" {
			if requestID, ok := params.Get("requestId"); ok {
				s.runMu.Lock()
				cancel := s.running[toJSON(requestID)]
				s.runMu.Unlock()

				if cancel != nil {
					cancel()
				}
			}
		}

		return
	}

	switch method {
	case "initialize":
		asked, _ := params.Str("protocolVersion")
		version := protocolVersions[0]

		if contains(protocolVersions, asked) {
			version = asked
		}

		s.reply(message.ID, NewOM(
			"protocolVersion", version,
			"capabilities", NewOM("tools", NewOM("listChanged", false)),
			"serverInfo", NewOM("name", s.options.Name, "title", s.options.Title, "version", s.options.Version),
			"instructions", s.options.Instructions,
		))

	case "ping":
		s.reply(message.ID, NewOM())

	case "tools/list":
		list := make([]*OM, len(s.options.Tools))

		for i, tool := range s.options.Tools {
			list[i] = tool.describe(true)
		}

		s.reply(message.ID, NewOM("tools", list))

	case "tools/call":
		s.call(message.ID, params)

	default:
		s.refuse(message.ID, methodNotFound, "Method not found: "+method)
	}
}

// serve answers until the input closes.
func serve(options ServerOptions) {
	if options.Log == nil {
		options.Log = func(string) {}
	}

	server := &mcpServer{options: options, running: map[string]context.CancelFunc{}}
	reader := bufio.NewReaderSize(options.Input, 64*1024)

	for {
		line, err := reader.ReadBytes('\n')

		if text := bytes.TrimSpace(line); len(text) > 0 {
			if !json.Valid(text) {
				server.refuse(nil, parseError, "Not valid JSON")
			} else if text[0] == '[' {
				var batch []json.RawMessage

				json.Unmarshal(text, &batch)

				for _, item := range batch {
					server.handle(item)
				}
			} else {
				server.handle(text)
			}
		}

		if err != nil {
			break
		}
	}

	// The client went away: stop whatever is still running and leave.
	server.writeMu.Lock()
	server.closed = true
	server.writeMu.Unlock()

	server.runMu.Lock()

	for _, cancel := range server.running {
		cancel()
	}

	server.runMu.Unlock()
	server.calls.Wait()
}

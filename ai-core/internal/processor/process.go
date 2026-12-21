package processor

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// ProcessClient invokes one explicitly selected, published chat workflow.
type ProcessClient struct {
	base      string
	processID int64
	personaID int64
	model     string
	http      *http.Client
}

// ProcessError identifies a failed workflow without exposing model or history text.
type ProcessError struct {
	Code        string
	Status      int
	Cause       error
	ProcessID   int64
	Diagnostics *ProcessDiagnostics
}

type workflowExchange struct {
	Input string         `json:"input"`
	Reply *workflowReply `json:"reply,omitempty"`
}

type workflowReply struct {
	Role   string `json:"role"`
	Author string `json:"author"`
	Text   string `json:"text"`
}

func (e *ProcessError) Error() string {
	return fmt.Sprintf("processor process: %s (HTTP %d)", e.Code, e.Status)
}

func (e *ProcessError) Unwrap() error { return e.Cause }

// NewProcess binds the chat workflow and its current, separately published policy.
func NewProcess(base string, processID, personaID int64, model string, client *http.Client) *ProcessClient {
	if client == nil {
		client = &http.Client{Timeout: RunTimeout}
	}
	return &ProcessClient{base: strings.TrimRight(base, "/"), processID: processID, personaID: personaID, model: model, http: client}
}

// Run hands the attributed chat to the workflow as data and returns only declared final output.
func (c *ProcessClient) Run(ctx context.Context, _ string, _ []window.Exchange, chat Chat) (Result, error) {
	if c.processID <= 0 || c.personaID <= 0 {
		return Result{}, &ProcessError{Code: "invalid_binding", ProcessID: c.processID}
	}
	status, body, err := c.requestProcess(ctx, map[string]any{"message": chat.Current, "history": chat.Transcript, "previous_reply": chat.PreviousReply, "persona": c.personaID})
	if err != nil {
		return Result{}, err
	}
	return c.decode(status, body)
}

func workflowHistory(history []window.Exchange) []workflowExchange {
	if len(history) > window.ExchangeLimit {
		history = history[len(history)-window.ExchangeLimit:]
	}
	exchanges := make([]workflowExchange, len(history))
	for i, item := range history {
		exchanges[i] = workflowExchange{Input: item.Input}
		if item.Reply != "" && item.Reply != SafeFallback && item.Reply != ConversationalFallback {
			exchanges[i].Reply = &workflowReply{Role: "assistant", Author: "Gangolf", Text: item.Reply}
		}
	}
	return exchanges
}

func (c *ProcessClient) requestProcess(ctx context.Context, arguments map[string]any) (int, []byte, error) {
	encoded, err := json.Marshal(map[string]any{
		"processId": c.processID,
		"model":     c.model,
		"arguments": arguments,
	})
	if err != nil {
		return 0, nil, &ProcessError{Code: "invalid_request", Cause: err, ProcessID: c.processID}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/process-runs", bytes.NewReader(encoded))
	if err != nil {
		return 0, nil, &ProcessError{Code: "invalid_request", Cause: err, ProcessID: c.processID}
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, &ProcessError{Code: "transport", Cause: err, ProcessID: c.processID}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, nil, &ProcessError{Code: "read_response", Status: response.StatusCode, Cause: err, ProcessID: c.processID}
	}
	return response.StatusCode, body, nil
}

func (c *ProcessClient) envelope(status int, body []byte) (map[string]json.RawMessage, error) {
	invalid := func(code string) (map[string]json.RawMessage, error) {
		return nil, &ProcessError{Code: code, Status: status, ProcessID: c.processID}
	}
	envelope, err := processObject(body)
	if err != nil {
		return invalid("invalid_response")
	}
	for key := range envelope {
		if key != "process" && key != "status" && key != "output" && key != "trace" && key != "error" {
			return invalid("invalid_response")
		}
	}
	if raw, ok := envelope["error"]; ok && string(raw) != "null" {
		failure, err := processObject(raw)
		var code string
		if err != nil || json.Unmarshal(failure["code"], &code) != nil || code == "" || len(code) > 64 {
			return invalid("invalid_response")
		}
		for _, r := range code {
			if r != '_' && (r < 'a' || r > 'z') {
				return invalid("invalid_response")
			}
		}
		return nil, &ProcessError{Code: code, Status: status, ProcessID: c.processID, Diagnostics: c.failureDiagnostics(status, code, envelope)}
	}
	var state string
	if status != http.StatusOK || json.Unmarshal(envelope["status"], &state) != nil || state != "completed" {
		return invalid("invalid_response")
	}
	identity, err := processObject(envelope["process"])
	var id int64
	var name, hash string
	if err != nil || len(identity) != 3 || json.Unmarshal(identity["id"], &id) != nil || id != c.processID || json.Unmarshal(identity["name"], &name) != nil || strings.TrimSpace(name) == "" || json.Unmarshal(identity["hash"], &hash) != nil || len(hash) != 64 {
		return invalid("invalid_response")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return invalid("invalid_response")
	}
	return envelope, nil
}

func (c *ProcessClient) decode(status int, body []byte) (Result, error) {
	envelope, err := c.envelope(status, body)
	if err != nil {
		return Result{}, err
	}
	invalid := func(code string) (Result, error) {
		return Result{}, &ProcessError{Code: code, Status: status, ProcessID: c.processID}
	}
	output, err := processObject(envelope["output"])
	var reply *string
	var silent *bool
	if err != nil || len(output) != 2 || json.Unmarshal(output["reply"], &reply) != nil || json.Unmarshal(output["silent"], &silent) != nil || reply == nil || silent == nil {
		return invalid("invalid_output")
	}
	if *silent {
		if *reply != "" {
			return invalid("invalid_output")
		}
		return Result{Silent: true, Chosen: true}, nil
	}
	if strings.TrimSpace(*reply) == "" {
		return invalid("invalid_output")
	}
	return Result{Reply: *reply}, nil
}

func processObject(body []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(body) {
		return nil, fmt.Errorf("invalid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return nil, fmt.Errorf("expected object")
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("expected field")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate field")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON")
	}
	return fields, nil
}

package processor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// RunTimeout is how long one run may take before the client gives up.
const RunTimeout = 700 * time.Second

// DefaultModel is Gangolf's model when no caller override is configured.
const DefaultModel = "qwen4:35b-a3b-q4_K_M"

const bodyPrefixSize = 200

// LoadModel reads Gangolf's exact model selection without changing the shared server.
func LoadModel(lookup func(string) (string, bool)) (string, error) {
	model, present := lookup("PROCESSOR_MODEL")
	if !present {
		return DefaultModel, nil
	}
	if model == "" || !utf8.ValidString(model) || strings.TrimSpace(model) != model || strings.ContainsFunc(model, unicode.IsControl) {
		return "", fmt.Errorf("PROCESSOR_MODEL must be a nonblank exact model ID without surrounding whitespace or control characters")
	}
	return model, nil
}

// Client calls processor's run endpoint.
type Client struct {
	base    string
	subject int64
	config  int64
	model   string
	http    *http.Client
}

// Result is what a run produced; Silent means nothing is posted, and Chosen and Failed mark two of the reasons.
type Result struct {
	Reply  string
	Silent bool
	Chosen bool
	Failed bool
}

// New returns a client for the processor at base that anchors runs on subject and selects the config node.
func New(base string, subject, config int64, model string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: RunTimeout}
	}
	return &Client{base: strings.TrimRight(base, "/"), subject: subject, config: config, model: model, http: httpClient}
}

type runRequest struct {
	Input      string         `json:"input"`
	Subject    int64          `json:"subject"`
	Config     int64          `json:"config"`
	Model      string         `json:"model"`
	History    []wireExchange `json:"history"`
	NoteSource *noteSource    `json:"noteSource,omitempty"`
}

type wireExchange struct {
	Input string `json:"input"`
	Reply string `json:"reply,omitempty"`
}

type runResponse struct {
	Reply    string `json:"reply"`
	Produced *bool  `json:"produced"`
	Silent   bool   `json:"silent"`
}

type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Run asks processor to answer input given the earlier conversation.
func (c *Client) Run(ctx context.Context, input string, history []window.Exchange, _ Chat) (Result, error) {
	body, err := c.request(ctx, input, history, "/runs", nil)
	if err != nil {
		return Result{}, err
	}
	var decoded runResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Result{}, fmt.Errorf("processor run: decode response: %w", err)
	}
	chosen := decoded.Silent
	failed := !chosen && decoded.Produced != nil && !*decoded.Produced
	silent := chosen || failed || strings.TrimSpace(decoded.Reply) == ""
	return Result{Reply: decoded.Reply, Silent: silent, Chosen: chosen, Failed: failed}, nil
}

func (c *Client) request(ctx context.Context, input string, history []window.Exchange, path string, source *noteSource) ([]byte, error) {
	exchanges := make([]wireExchange, len(history))
	for i, exchange := range history {
		exchanges[i] = wireExchange{Input: exchange.Input, Reply: exchange.Reply}
	}
	encoded, err := json.Marshal(runRequest{Input: input, Subject: c.subject, Config: c.config, Model: c.model, History: exchanges, NoteSource: source})
	if err != nil {
		return nil, fmt.Errorf("processor run: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("processor run: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("processor run: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("processor run: read response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, failure(response.StatusCode, body)
	}
	return body, nil
}

func failure(status int, body []byte) error {
	var envelope errorEnvelope
	if json.Unmarshal(body, &envelope) == nil && envelope.Error.Code != "" {
		return fmt.Errorf("processor run: status %d: %s: %s", status, envelope.Error.Code, envelope.Error.Message)
	}
	text := string(body)
	if len(text) > bodyPrefixSize {
		text = text[:bodyPrefixSize]
	}
	return fmt.Errorf("processor run: status %d: %s", status, text)
}

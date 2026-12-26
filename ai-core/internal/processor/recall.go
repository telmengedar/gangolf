package processor

import (
	"context"
	"encoding/json"
	"net/http"
)

// Thought is one stored thought as recall returns it.
type Thought struct {
	ID      int64  `json:"ID"`
	Content string `json:"Content"`
}

// RecallClient invokes one channel's recall process.
type RecallClient struct{ process *ProcessClient }

// NewRecallProcess binds a recall process.
func NewRecallProcess(base string, processID int64, model string, client *http.Client) *RecallClient {
	return &RecallClient{process: NewProcess(base, processID, model, client)}
}

const searchFailed = "search_failed"

// Recall returns the thoughts that fit the query, best first.
func (c *RecallClient) Recall(ctx context.Context, query string) ([]Thought, error) {
	status, body, err := c.process.requestProcess(ctx, map[string]any{"query": query})
	if err != nil {
		return nil, err
	}
	envelope, err := c.process.envelope(status, body)
	if err != nil {
		return nil, err
	}
	invalid := &ProcessError{Code: "invalid_output", Status: status, ProcessID: c.process.processID}
	output, err := processObject(envelope["output"])
	if err != nil || len(output) != 1 {
		return nil, invalid
	}
	found, err := processObject(output["thoughts"])
	if err != nil || len(found) != 1 {
		return nil, invalid
	}
	var reason string
	if json.Unmarshal(found["error"], &reason) == nil && reason == searchFailed {
		return nil, &ProcessError{Code: searchFailed, Status: status, ProcessID: c.process.processID}
	}
	var thoughts []Thought
	if json.Unmarshal(found["hits"], &thoughts) != nil || thoughts == nil {
		return nil, invalid
	}
	for _, thought := range thoughts {
		if thought.ID <= 0 {
			return nil, invalid
		}
	}
	return thoughts, nil
}

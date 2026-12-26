package processor

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// SheetClient invokes the process that reads one channel's lookup sheet.
type SheetClient struct{ process *ProcessClient }

// NewSheetProcess binds a sheet process.
func NewSheetProcess(base string, processID int64, model string, client *http.Client) *SheetClient {
	return &SheetClient{process: NewProcess(base, processID, model, client)}
}

const readFailed = "read_failed"

// Read returns the sheet's text as it is stored.
func (c *SheetClient) Read(ctx context.Context, channel window.Key) (string, error) {
	status, body, err := c.process.requestProcess(ctx, map[string]any{"channel": channel.Service + "/" + channel.Channel})
	if err != nil {
		return "", err
	}
	envelope, err := c.process.envelope(status, body)
	if err != nil {
		return "", err
	}
	invalid := &ProcessError{Code: "invalid_output", Status: status, ProcessID: c.process.processID}
	output, err := processObject(envelope["output"])
	if err != nil || len(output) != 1 {
		return "", invalid
	}
	sheet, err := processObject(output["sheet"])
	if err != nil || len(sheet) != 1 {
		return "", invalid
	}
	var reason string
	if json.Unmarshal(sheet["error"], &reason) == nil && reason == readFailed {
		return "", &ProcessError{Code: readFailed, Status: status, ProcessID: c.process.processID}
	}
	var content *string
	if json.Unmarshal(sheet["content"], &content) != nil || content == nil {
		return "", invalid
	}
	return *content, nil
}

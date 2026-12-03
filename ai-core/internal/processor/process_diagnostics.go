package processor

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
)

type ProcessDiagnostics struct {
	ReturnedProcessID int64
	ProcessHash       string
	TracePresent      bool
	TraceCount        *int
	FailedStepID      int64
	FailedOrdinal     int
	FailedKind        string
}

func (c *ProcessClient) failureDiagnostics(status int, code string, envelope map[string]json.RawMessage) *ProcessDiagnostics {
	diagnostics := &ProcessDiagnostics{}
	identity, err := processObject(envelope["process"])
	if err == nil {
		var id int64
		if json.Unmarshal(identity["id"], &id) == nil && id > 0 {
			diagnostics.ReturnedProcessID = id
		}
		var hash string
		if json.Unmarshal(identity["hash"], &hash) == nil && len(hash) == 64 {
			if _, err := hex.DecodeString(hash); err == nil {
				diagnostics.ProcessHash = hash
			}
		}
	}
	raw, present := envelope["trace"]
	diagnostics.TracePresent = present
	var rows []json.RawMessage
	if !present || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 32 {
		return diagnostics
	}
	count := len(rows)
	diagnostics.TraceCount = &count
	var state string
	if status != http.StatusUnprocessableEntity || code != "invalid_transition" || json.Unmarshal(envelope["status"], &state) != nil || state != "failed" || diagnostics.ReturnedProcessID != c.processID || count == 0 {
		return diagnostics
	}
	row, err := processObject(rows[count-1])
	if err != nil {
		return diagnostics
	}
	failure, err := processObject(row["error"])
	if err != nil {
		return diagnostics
	}
	var outcome, rowCode, kind string
	var stepID int64
	var ordinal int
	if json.Unmarshal(row["outcome"], &outcome) != nil || outcome != "failed" || json.Unmarshal(failure["code"], &rowCode) != nil || rowCode != code || json.Unmarshal(row["stepId"], &stepID) != nil || stepID <= 0 || json.Unmarshal(row["ordinal"], &ordinal) != nil || ordinal < 1 || ordinal > 32 || ordinal != count || json.Unmarshal(row["kind"], &kind) != nil {
		return diagnostics
	}
	switch kind {
	case "action", "judgement", "return":
		diagnostics.FailedStepID = stepID
		diagnostics.FailedOrdinal = ordinal
		diagnostics.FailedKind = kind
	}
	return diagnostics
}

package core

import (
	"errors"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func processFailureFields(err error) []any {
	var failure *processor.ProcessError
	if !errors.As(err, &failure) {
		return nil
	}
	fields := []any{"errorCode", failure.Code, "httpStatus", failure.Status, "processID", failure.ProcessID}
	if d := failure.Diagnostics; d != nil {
		fields = append(fields, "tracePresent", d.TracePresent)
		if d.ReturnedProcessID > 0 {
			fields = append(fields, "returnedProcessID", d.ReturnedProcessID)
		}
		if d.ProcessHash != "" {
			fields = append(fields, "processHash", d.ProcessHash)
		}
		if d.TraceCount != nil {
			fields = append(fields, "traceCount", *d.TraceCount)
		}
		if d.FailedStepID > 0 {
			fields = append(fields, "failedStepID", d.FailedStepID, "failedOrdinal", d.FailedOrdinal, "failedKind", d.FailedKind)
		}
	}
	return fields
}

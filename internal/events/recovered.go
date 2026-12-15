package events

import "encoding/json"

// recoveredStart is the Data an execution.started event carries when the run
// starting is one a worker took over after its previous worker's lease
// expired: the worker died mid-run, and this run executes again whatever had
// not finished. A start that resumes a suspended wait is not one, because
// nothing it already produced is produced again.
var recoveredStart = json.RawMessage(`{"recovered":true}`)

// RecoveredStartData is the Data for an execution.started event of a run
// recovered from an expired lease.
func RecoveredStartData() json.RawMessage {
	return append(json.RawMessage(nil), recoveredStart...)
}

// StartIsRecovery reports whether event is the execution.started of a run
// recovered from an expired lease. A consumer that showed output as it was
// produced uses it to drop what the dead worker produced, since the recovered
// run produces that output again.
func StartIsRecovery(event Event) bool {
	if event.Type != ExecutionStarted || len(event.Data) == 0 {
		return false
	}
	var detail struct {
		Recovered bool `json:"recovered"`
	}
	return json.Unmarshal(event.Data, &detail) == nil && detail.Recovered
}

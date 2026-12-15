package workflow

import (
	"fmt"
	"strings"
)

// The four n8n settings that decide which runs of a workflow are kept, under
// the names n8n writes them in a workflow's `settings`. They are read by the
// engine (internal/engine's applySaving and the live trace writer), checked
// here at compile time, carried by the n8n importer and exporter, and written
// by the editor's Workflow settings dialog.
const (
	// SaveDataSuccessSetting is "all" or "none": whether a run that succeeded
	// is kept.
	SaveDataSuccessSetting = "saveDataSuccessExecution"
	// SaveDataErrorSetting is "all" or "none": whether a run that failed or
	// was cancelled is kept.
	SaveDataErrorSetting = "saveDataErrorExecution"
	// SaveManualSetting is a boolean: whether a manual run (the editor's, the
	// CLI's `run`, the API's run operation) is kept.
	SaveManualSetting = "saveManualExecutions"
	// SaveProgressSetting is a boolean: whether each node's row is written as
	// the node finishes rather than once when the run ends.
	SaveProgressSetting = "saveExecutionProgress"
)

// The two values n8n writes for SaveDataSuccessSetting and SaveDataErrorSetting.
const (
	SaveDataAll  = "all"
	SaveDataNone = "none"
)

// settingDefault is n8n's sentinel for "whatever this instance does". Its
// settings dialog writes it for every field left on the default, so an n8n
// export routinely carries it; it reads exactly as an absent key does.
const settingDefault = "DEFAULT"

// ExecutionSaving is what a workflow's settings say about keeping its runs.
//
// Every field is true when its setting is absent, null or n8n's "DEFAULT",
// which is this instance's behaviour before the settings were honoured: every
// run is kept and every node row is written as it finishes. KilasFlow has no
// instance-wide switch for any of the four, so "the instance default" is
// always "keep" — n8n's own defaults, except saveExecutionProgress, whose n8n
// default is false and whose KilasFlow default stays the live progress the
// dashboard has always shown.
type ExecutionSaving struct {
	// Success keeps a run that succeeded.
	Success bool
	// Error keeps a run that failed or was cancelled. n8n treats every status
	// other than success as an error for this setting, a cancellation and a
	// crash included, and so does this.
	Error bool
	// Manual keeps a manual run, whatever its status: n8n decides a manual
	// run by this setting alone and never by Success or Error.
	Manual bool
	// Progress writes each node's row as the node finishes. Off, the rows are
	// written once, when the run ends or parks on a wait (see the engine's
	// traceWriter for the deployments where it cannot be turned off).
	Progress bool
}

// ReadExecutionSaving reads the four settings, tolerating anything it does not
// understand as the default.
//
// The engine reads with this and never refuses a run over a setting: the
// compiler (ExecutionSavingProblems) is where a malformed value is refused, and
// a document already stored with one must still run, keeping its runs, rather
// than fail on a setting that only decides what happens afterwards.
func ReadExecutionSaving(settings map[string]any) ExecutionSaving {
	saving := ExecutionSaving{Success: true, Error: true, Manual: true, Progress: true}
	if keep, ok := saveDataValue(settings[SaveDataSuccessSetting]); ok {
		saving.Success = keep
	}
	if keep, ok := saveDataValue(settings[SaveDataErrorSetting]); ok {
		saving.Error = keep
	}
	if keep, ok := saveFlagValue(settings[SaveManualSetting]); ok {
		saving.Manual = keep
	}
	if keep, ok := saveFlagValue(settings[SaveProgressSetting]); ok {
		saving.Progress = keep
	}
	return saving
}

// ExecutionSavingProblems reports every save setting holding a value n8n
// would not have written, as a validation issue on its own path.
//
// Refused rather than read as the default: a workflow whose author typed
// "None" or "off" meant to stop keeping its runs, and silently keeping them is
// how a high-volume webhook fills a database that its owner believes stays
// empty.
func ExecutionSavingProblems(settings map[string]any) []ValidationError {
	var issues []ValidationError
	for _, key := range []string{SaveDataSuccessSetting, SaveDataErrorSetting} {
		value, present := settings[key]
		if !present || isSettingDefault(value) {
			continue
		}
		if _, ok := saveDataValue(value); !ok {
			issues = append(issues, ValidationError{
				Code: ErrorInvalidConfig, Path: "/settings/" + key,
				Message: fmt.Sprintf("%s must be %q or %q", key, SaveDataAll, SaveDataNone),
			})
		}
	}
	for _, key := range []string{SaveManualSetting, SaveProgressSetting} {
		value, present := settings[key]
		if !present || isSettingDefault(value) {
			continue
		}
		if _, ok := saveFlagValue(value); !ok {
			issues = append(issues, ValidationError{
				Code: ErrorInvalidConfig, Path: "/settings/" + key,
				Message: fmt.Sprintf("%s must be true or false", key),
			})
		}
	}
	return issues
}

// isSettingDefault reports a value that means "the instance default": absent
// (nil) or n8n's "DEFAULT" sentinel, in any case.
func isSettingDefault(value any) bool {
	if value == nil {
		return true
	}
	text, ok := value.(string)
	return ok && strings.EqualFold(strings.TrimSpace(text), settingDefault)
}

// saveDataValue reads "all" or "none". False in its second result means the
// value says nothing usable: the default, or a malformed value.
func saveDataValue(value any) (keep bool, ok bool) {
	text, isText := value.(string)
	if !isText {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(text)) {
	case SaveDataAll:
		return true, true
	case SaveDataNone:
		return false, true
	default:
		return false, false
	}
}

// saveFlagValue reads a boolean. Only a JSON boolean is one: n8n never writes
// the strings "true" or "false" for these, so a string is a mistake to refuse
// rather than a spelling to guess at.
func saveFlagValue(value any) (keep bool, ok bool) {
	flag, isFlag := value.(bool)
	return flag, isFlag
}

// ExecutionSavingKeys are the four save settings, in the order n8n's settings
// dialog shows them.
var ExecutionSavingKeys = []string{SaveDataErrorSetting, SaveDataSuccessSetting, SaveManualSetting, SaveProgressSetting}

// CanonicalSaveSetting reads one save setting as n8n writes it: "all" or
// "none" for the two data settings, a boolean for the two flags. set is false
// for a value that means the instance default (absent, null, "DEFAULT"), and
// valid is false for a value n8n would not have written. The n8n importer and
// exporter use it so a file's "None" is carried as "none" and a malformed
// value is reported rather than carried.
func CanonicalSaveSetting(key string, value any) (canonical any, set bool, valid bool) {
	if isSettingDefault(value) {
		return nil, false, true
	}
	switch key {
	case SaveDataSuccessSetting, SaveDataErrorSetting:
		keep, ok := saveDataValue(value)
		if !ok {
			return nil, true, false
		}
		if keep {
			return SaveDataAll, true, true
		}
		return SaveDataNone, true, true
	case SaveManualSetting, SaveProgressSetting:
		keep, ok := saveFlagValue(value)
		if !ok {
			return nil, true, false
		}
		return keep, true, true
	default:
		return nil, false, false
	}
}

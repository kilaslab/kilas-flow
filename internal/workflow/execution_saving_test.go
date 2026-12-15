package workflow_test

import (
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Absent, null and n8n's "DEFAULT" all mean what this instance did before the
// settings were read: keep every run and write progress as it happens.
func TestExecutionSavingDefaultsToKeepingEverything(t *testing.T) {
	t.Parallel()

	keepAll := workflow.ExecutionSaving{Success: true, Error: true, Manual: true, Progress: true}
	for name, settings := range map[string]map[string]any{
		"nil settings": nil,
		"absent":       {},
		"null": {
			workflow.SaveDataSuccessSetting: nil, workflow.SaveDataErrorSetting: nil,
			workflow.SaveManualSetting: nil, workflow.SaveProgressSetting: nil,
		},
		"n8n DEFAULT": {
			workflow.SaveDataSuccessSetting: "DEFAULT", workflow.SaveDataErrorSetting: "default",
			workflow.SaveManualSetting: "DEFAULT", workflow.SaveProgressSetting: "DEFAULT",
		},
	} {
		if got := workflow.ReadExecutionSaving(settings); got != keepAll {
			t.Errorf("%s: ReadExecutionSaving() = %+v, want %+v", name, got, keepAll)
		}
		if problems := workflow.ExecutionSavingProblems(settings); len(problems) != 0 {
			t.Errorf("%s: ExecutionSavingProblems() = %v, want none", name, problems)
		}
	}
}

func TestExecutionSavingReadsTheValuesN8NWrites(t *testing.T) {
	t.Parallel()

	got := workflow.ReadExecutionSaving(map[string]any{
		workflow.SaveDataSuccessSetting: "none", workflow.SaveDataErrorSetting: "all",
		workflow.SaveManualSetting: false, workflow.SaveProgressSetting: false,
	})
	want := workflow.ExecutionSaving{Success: false, Error: true, Manual: false, Progress: false}
	if got != want {
		t.Fatalf("ReadExecutionSaving() = %+v, want %+v", got, want)
	}
	got = workflow.ReadExecutionSaving(map[string]any{
		workflow.SaveDataSuccessSetting: "all", workflow.SaveDataErrorSetting: " NONE ",
		workflow.SaveManualSetting: true, workflow.SaveProgressSetting: true,
	})
	want = workflow.ExecutionSaving{Success: true, Error: false, Manual: true, Progress: true}
	if got != want {
		t.Fatalf("ReadExecutionSaving() = %+v, want %+v", got, want)
	}
}

// A value n8n would never write is refused by the compiler, on the setting's
// own path, and read as the default by the engine so a stored document that
// holds one still runs (and keeps its runs).
func TestCompileRefusesAMalformedSaveSetting(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
	}}
	document := func(settings map[string]any) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_saving", Name: "Saving",
			Nodes:       []workflow.Node{{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{},
			Settings:    settings,
		}
	}

	valid := map[string]any{
		workflow.SaveDataSuccessSetting: "none", workflow.SaveDataErrorSetting: "all",
		workflow.SaveManualSetting: false, workflow.SaveProgressSetting: true,
	}
	if _, err := workflow.Compile(document(valid), catalog); err != nil {
		t.Fatalf("Compile(valid save settings) error = %v", err)
	}

	for key, value := range map[string]any{
		workflow.SaveDataSuccessSetting: "off",
		workflow.SaveDataErrorSetting:   false,
		workflow.SaveManualSetting:      "false",
		workflow.SaveProgressSetting:    1,
	} {
		_, err := workflow.Compile(document(map[string]any{key: value}), catalog)
		var issues *workflow.ValidationErrors
		if !errors.As(err, &issues) {
			t.Errorf("Compile(%s=%#v) error = %v, want a validation refusal", key, value, err)
			continue
		}
		found := false
		for _, issue := range issues.Issues {
			if issue.Path == "/settings/"+key && issue.Code == workflow.ErrorInvalidConfig {
				found = true
			}
		}
		if !found {
			t.Errorf("Compile(%s=%#v) issues = %+v, want one on /settings/%s", key, value, issues.Issues, key)
		}
		if got := workflow.ReadExecutionSaving(map[string]any{key: value}); got != (workflow.ExecutionSaving{Success: true, Error: true, Manual: true, Progress: true}) {
			t.Errorf("ReadExecutionSaving(%s=%#v) = %+v, want the default for a malformed value", key, value, got)
		}
	}
}

func TestCanonicalSaveSettingNormalisesWhatN8NWrites(t *testing.T) {
	cases := []struct {
		key       string
		value     any
		canonical any
		set       bool
		valid     bool
	}{
		{workflow.SaveDataSuccessSetting, " None ", workflow.SaveDataNone, true, true},
		{workflow.SaveDataErrorSetting, "all", workflow.SaveDataAll, true, true},
		{workflow.SaveDataErrorSetting, "DEFAULT", nil, false, true},
		{workflow.SaveDataErrorSetting, nil, nil, false, true},
		{workflow.SaveDataErrorSetting, "sometimes", nil, true, false},
		{workflow.SaveManualSetting, false, false, true, true},
		{workflow.SaveProgressSetting, "true", nil, true, false},
		{workflow.SaveProgressSetting, "default", nil, false, true},
		{"timezone", "UTC", nil, false, false},
	}
	for _, tc := range cases {
		canonical, set, valid := workflow.CanonicalSaveSetting(tc.key, tc.value)
		if canonical != tc.canonical || set != tc.set || valid != tc.valid {
			t.Errorf("CanonicalSaveSetting(%q, %#v) = (%#v, %v, %v), want (%#v, %v, %v)",
				tc.key, tc.value, canonical, set, valid, tc.canonical, tc.set, tc.valid)
		}
	}
}

package nodes

import (
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// An answer is the text that was posted unless the form asks for it to be read
// by its field's type, which an imported one does.
func TestFormTriggerReadsAnswersByFieldType(t *testing.T) {
	t.Parallel()
	fields := map[string]any{"values": []any{
		map[string]any{"fieldLabel": "Name"},
		map[string]any{"fieldLabel": "Age", "fieldType": "number"},
		map[string]any{"fieldLabel": "Left empty", "fieldType": "number"},
		map[string]any{"fieldLabel": "Chosen", "fieldType": "checkbox", "fieldOptions": []any{"X", "Y"}},
		map[string]any{"fieldLabel": "Not chosen", "fieldType": "checkbox", "fieldOptions": []any{"X"}},
		map[string]any{"fieldLabel": "Many", "fieldType": "dropdown", "multiselect": true, "fieldOptions": []any{"A", "B"}},
		map[string]any{"fieldLabel": "One", "fieldType": "dropdown", "fieldOptions": []any{"A", "B"}},
		map[string]any{"fieldLabel": "File", "fieldType": "upload"},
	}}
	posted := map[string]any{"Name": " Ana ", "Age": "30", "Left empty": "", "Chosen": "X", "Many": "A", "One": "B", "extra": "1"}
	for name, test := range map[string]struct {
		typed any
		want  string
	}{
		"saved before the choice": {nil, `{"Age":"30","Chosen":"X","Left empty":"","Many":"A","Name":" Ana ","One":"B","extra":"1"}`},
		"off":                     {false, `{"Age":"30","Chosen":"X","Left empty":"","Many":"A","Name":" Ana ","One":"B","extra":"1"}`},
		"on":                      {true, `{"Age":30,"Chosen":["X"],"Left empty":null,"Many":["A"],"Name":"Ana","Not chosen":null,"One":"B","extra":"1"}`},
	} {
		parameters := map[string]any{"formTitle": "T", "formFields": fields}
		if test.typed != nil {
			parameters["typedAnswers"] = test.typed
		}
		answer, err := FormTriggerKind().Page.Submission(webhook.Delivery{
			Binding: repository.WebhookBinding{Parameters: parameters}, Body: posted,
		})
		if err != nil {
			t.Fatalf("%s: Submission() error = %v", name, err)
		}
		delete(answer, "submittedAt")
		delete(answer, "formMode")
		if got, _ := json.Marshal(answer); string(got) != test.want {
			t.Errorf("%s: %s, want %s", name, got, test.want)
		}
	}

	// The next page of a form keeps the choice in the page the run waits on.
	page, err := formPageFromParameters(map[string]any{"formFields": fields, "options": map[string]any{"typedAnswers": true}})
	if err != nil || !page.Form.Typed {
		t.Errorf("form page = %+v, %v, want its answers read by type", page.Form, err)
	}
}

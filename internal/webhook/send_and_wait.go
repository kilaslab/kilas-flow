package webhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Send-and-wait pages: the answer to a message a node sent and waits on,
// n8n's "Send and Wait for Response" operation.
//
// The node sends a message carrying links to the page of its own wait, then
// suspends with the page (FormPage.SendAndWait), exactly as a form Wait does;
// the links are the wait's own /form-waiting/<token> address, so they are as
// unguessable, as single-use and as execution-scoped as any hosted form page.
// What differs from a form is who answers and what the answer is:
//
//   - The person answering is the message's recipient, not someone walking a
//     form. A spent page therefore answers "already answered" rather than
//     following the run to its next page, and a run that stops on one of these
//     pages is never where a form trigger sends its submitter on to.
//   - The answer is n8n's shape: {data: {approved, respondedAt}} for an
//     approval, {data: {text, respondedAt}} for free text, and for a custom
//     form {data: {<each field's value under its name>, respondedAt}}.
//
// An approval link only shows the choice: the decision is recorded by the
// page's own button, a POST. Mail security scanners fetch the links in a
// message before the recipient sees it, and both buttons of an approval share
// one single-use wait, so a decision recorded on GET would be whichever link
// a scanner fetched first.

// Send-and-wait response types, n8n's responseType values.
const (
	SendAndWaitApproval = "approval"
	SendAndWaitFreeText = "freeText"
	// SendAndWaitCustomForm is a page of the author's own fields, drawn by
	// the hosted-form renderer from FormPage.Form.
	SendAndWaitCustomForm = "customForm"
)

// SendAndWaitResponseField is the free-text page's one field, and the key its
// submission is read from.
const SendAndWaitResponseField = "Response"

// SendAndWaitPage describes the page a send-and-wait message links to. A
// free-text page is FormPage.Form, with one required field named
// SendAndWaitResponseField; a custom form is FormPage.Form with the author's
// fields; an approval page is drawn from this alone.
type SendAndWaitPage struct {
	ResponseType string `json:"responseType"`
	// Title and Message are the message's subject and text, shown again on
	// the approval page so the decision is made with the question in view.
	Title   string `json:"title,omitempty"`
	Message string `json:"message,omitempty"`
	// ApproveLabel and DisapproveLabel are the buttons' text. Disapprove says
	// whether there is a disapprove choice at all (n8n's approvalType
	// "double"); without it only an approval can be recorded.
	ApproveLabel    string `json:"approveLabel,omitempty"`
	DisapproveLabel string `json:"disapproveLabel,omitempty"`
	Disapprove      bool   `json:"disapprove,omitempty"`
	Attribution     bool   `json:"attribution"`
	// AskReason adds a text box to the disapprove choice, whose text is
	// recorded as the answer's note.
	AskReason bool `json:"askReason,omitempty"`
}

// sendAndWaitNote is the disapprove form's text box, and the answer's key.
const sendAndWaitNote = "note"

// sendAndWaitRefusal is the id of that form.
const sendAndWaitRefusal = "refusal"

// sendAndWaitNoteMax bounds what a note keeps.
const sendAndWaitNoteMax = 2000

func (page SendAndWaitPage) approveLabel() string {
	if label := strings.TrimSpace(page.ApproveLabel); label != "" {
		return label
	}
	return "Approve"
}

func (page SendAndWaitPage) disapproveLabel() string {
	if label := strings.TrimSpace(page.DisapproveLabel); label != "" {
		return label
	}
	return "Disapprove"
}

// FollowedByForms reports whether a run stopped on this page is somewhere a
// form's submitter is sent on to. A send-and-wait page is answered by the
// message's recipient, so it never is.
func FollowedByForms(raw json.RawMessage) bool {
	var page FormPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return false
	}
	return page.SendAndWait == nil
}

// RenderSendAndWaitApproval builds the approval page. choice is the approved
// query value the link carried: "true" or "false" shows only that button, so
// the recipient confirms what they clicked; anything else shows every button
// the page offers.
func RenderSendAndWaitApproval(page SendAndWaitPage, choice string) []byte {
	return renderSendAndWaitApproval(pageEnglish, page, choice)
}

func renderSendAndWaitApproval(language string, page SendAndWaitPage, choice string) []byte {
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = pageWord(language, "Approval required")
	}
	var builder strings.Builder
	openPage(&builder, language, title, "")
	if strings.TrimSpace(page.Message) != "" {
		builder.WriteString("<p class=\"question\">" + html.EscapeString(page.Message) + "</p>\n")
	}
	// The box belongs to the refusal's form, but stands above both buttons.
	if page.AskReason && page.Disapprove && choice != "true" {
		builder.WriteString("<div class=\"field\">\n<label for=\"" + sendAndWaitNote + "\">" + html.EscapeString(pageWord(language, "Reason, if you say no (optional)")) + "</label>\n")
		builder.WriteString("<textarea id=\"" + sendAndWaitNote + "\" name=\"" + sendAndWaitNote + "\" form=\"" + sendAndWaitRefusal + "\" rows=\"3\" maxlength=\"" + strconv.Itoa(sendAndWaitNoteMax) + "\"></textarea>\n</div>\n")
	}
	builder.WriteString("<div class=\"actions\">\n")
	button := func(approved, label string) {
		// The approval is the filled button and the refusal the quiet one, so
		// the two are never mistaken for each other.
		class, id := "", ""
		if approved == "false" {
			class, id = " class=\"quiet\"", " id=\""+sendAndWaitRefusal+"\""
		}
		// Posts to the page's own address: the token is all it needs.
		builder.WriteString("<form method=\"post\" action=\"\"" + id + ">\n")
		builder.WriteString("<input type=\"hidden\" name=\"approved\" value=\"" + approved + "\">\n")
		builder.WriteString("<button type=\"submit\"" + class + ">" + html.EscapeString(pageWord(language, label)) + "</button>\n</form>\n")
	}
	switch {
	case choice == "false" && page.Disapprove:
		button("false", page.disapproveLabel())
	case choice == "true":
		button("true", page.approveLabel())
	default:
		button("true", page.approveLabel())
		if page.Disapprove {
			button("false", page.disapproveLabel())
		}
	}
	builder.WriteString("</div>\n")
	line := ""
	if page.Attribution {
		line = pageWord(language, "This message was sent automatically with KilasFlow.")
	}
	closePage(&builder, line)
	return []byte(builder.String())
}

// serveSendAndWait answers GET on a send-and-wait page.
func (handler *FormWaiting) serveSendAndWait(w http.ResponseWriter, r *http.Request, wait repository.Wait, page FormPage) {
	if refused := handler.refuseSendAndWait(w, r, wait, *page.SendAndWait); refused {
		return
	}
	if responseType := page.SendAndWait.ResponseType; responseType == SendAndWaitFreeText || responseType == SendAndWaitCustomForm {
		// Showing the form records nothing: a mail scanner fetching the
		// link gets the page and the wait stays open for the recipient.
		writePage(w, http.StatusOK, renderForm(pageLanguage(r), handler.withFileLimit(page.Form), "", nil, nil))
		return
	}
	writePage(w, http.StatusOK, renderSendAndWaitApproval(pageLanguage(r), *page.SendAndWait, r.URL.Query().Get("approved")))
}

// submitSendAndWait records a send-and-wait answer and resumes the run with
// it.
func (handler *FormWaiting) submitSendAndWait(w http.ResponseWriter, r *http.Request, token string, wait repository.Wait, page FormPage) {
	sendAndWait := *page.SendAndWait
	if refused := handler.refuseSendAndWait(w, r, wait, sendAndWait); refused {
		return
	}
	released := r
	r, release := unstopped(r)
	defer release()
	defer func() { BodyOf(r).Done() }()
	answer, upload, err := handler.readAnswers(w, r, released, wait, page.Form, sendAndWaitKey)
	if err != nil {
		status, title, message := unreadForm(err)
		if word, ok := sendAndWaitWords[message]; ok {
			title, message = "Response rejected", word
		}
		retryAfter(w, status)
		writeAnswer(w, r, status, title, message, sendAndWait.Attribution)
		return
	}
	defer handler.discardAnswers(wait, upload)
	body, _ := answer.(map[string]any)
	respondedAt := handler.clock().UTC().Format(time.RFC3339)
	var data map[string]any
	switch sendAndWait.ResponseType {
	case SendAndWaitFreeText:
		text, _ := body[SendAndWaitResponseField].(string)
		if strings.TrimSpace(text) == "" {
			writePage(w, http.StatusBadRequest, renderForm(pageLanguage(r), handler.withFileLimit(page.Form), "", body, []string{SendAndWaitResponseField}))
			return
		}
		data = map[string]any{"text": text, "respondedAt": respondedAt}
	case SendAndWaitCustomForm:
		if body == nil {
			body = map[string]any{}
		}
		pinHiddenFields(page.Form, body)
		if missing := MissingRequiredFields(page.Form, body); len(missing) > 0 {
			writePage(w, http.StatusBadRequest, renderForm(pageLanguage(r), handler.withFileLimit(page.Form), "", body, missing))
			return
		}
		data = SendAndWaitFormData(page.Form, body)
		// Set last, so a field of the same name cannot stand in for the
		// server's own time of the answer.
		data["respondedAt"] = respondedAt
	default:
		// Only a choice the page offers is recorded: a page with no
		// disapprove button cannot be answered with a disapproval, whatever
		// is posted to it.
		choice, _ := body["approved"].(string)
		switch {
		case choice == "true":
			data = map[string]any{"approved": true, "respondedAt": respondedAt}
		case choice == "false" && sendAndWait.Disapprove:
			data = map[string]any{"approved": false, "respondedAt": respondedAt}
			if note, _ := body[sendAndWaitNote].(string); sendAndWait.AskReason && strings.TrimSpace(note) != "" {
				if runes := []rune(note); len(runes) > sendAndWaitNoteMax {
					note = string(runes[:sendAndWaitNoteMax])
				}
				data[sendAndWaitNote] = strings.TrimSpace(note)
			}
		default:
			writeAnswer(w, r, http.StatusBadRequest, "Response rejected",
				"This page does not offer that choice.", sendAndWait.Attribution)
			return
		}
	}
	if _, err := handler.resumeAnswered(r, token, wait, map[string]any{"data": data}, upload); err != nil {
		switch {
		case errors.Is(err, repository.ErrWaitCancelled):
			writeSendAndWaitCancelled(w, r)
		case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
			writeSendAndWaitAnswered(w, r, sendAndWait.Attribution)
		case errors.Is(err, repository.ErrWaitExpired), errors.Is(err, engine.ErrWaitExpired):
			writeSendAndWaitExpired(w, r)
		case errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
			writeFormGone(w, r, http.StatusNotFound)
		case errors.Is(err, engine.ErrWaitBadOutput):
			writeAnswer(w, r, http.StatusBadRequest, "Response rejected",
				"The response could not be read.", sendAndWait.Attribution)
		default:
			handler.logger.Error("a send-and-wait response could not resume its run", "execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
			writeAnswer(w, r, http.StatusInternalServerError, "Response failed",
				"Your response could not be recorded. Please try again.", sendAndWait.Attribution)
		}
		return
	}
	// The recipient is not walked into the run's later pages: whatever the
	// run does next is the workflow's business, not theirs.
	writeAnswer(w, r, http.StatusOK, "Got it, thanks", "Your response has been recorded.", sendAndWait.Attribution)
}

// sendAndWaitKey is the name a custom form's field has in its answer.
func sendAndWaitKey(field FormField) string {
	if strings.TrimSpace(field.Name) != "" {
		return field.Name
	}
	return field.Label
}

// sendAndWaitWords is what the page of a sent message says where a form speaks
// of a submission.
var sendAndWaitWords = map[string]string{
	"The submission is larger than this form accepts.": "The response is larger than this page accepts.",
	"The submission could not be read.":                "The response could not be read.",
}

// SendAndWaitFormData is a custom form's answer in n8n's shape: one key per
// field the page declares, under the field's name (its label when it has no
// name of its own), holding what was submitted for it or null when nothing
// was. Only declared fields are read, so a post cannot add keys the form
// never asked for. Values are read as n8n's form reads them: a number as a
// number, text and email trimmed, checkboxes and a multiple-choice dropdown
// as a list, a radio group as its one choice. A block of HTML submits
// nothing and has no key.
func SendAndWaitFormData(form Form, body map[string]any) map[string]any {
	data := make(map[string]any, len(form.Fields)+1)
	for _, field := range form.Fields {
		if field.Kind == formFieldHTML {
			continue
		}
		key := sendAndWaitKey(field)
		value, present := body[field.Label]
		if !present || value == nil {
			data[key] = nil
			continue
		}
		switch field.Kind {
		case "number":
			text := strings.TrimSpace(fmt.Sprint(value))
			if text == "" {
				data[key] = nil
				continue
			}
			number, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
				// A browser's number box sends nothing else; a hand-made
				// post keeps what it sent rather than a made-up number.
				// NaN and infinities parse but are no JSON number: kept
				// as a number they would fail to store, so they stay the
				// text that was posted, as any other non-number does.
				data[key] = text
				continue
			}
			data[key] = number
		case "text", "email":
			if typed, isText := value.(string); isText {
				value = strings.TrimSpace(typed)
			}
			data[key] = value
		case formFieldCheckbox:
			data[key] = asList(value)
		case formFieldRadio:
			if list, isList := value.([]any); isList {
				if len(list) == 0 {
					data[key] = nil
					continue
				}
				value = list[0]
			}
			data[key] = value
		case "dropdown":
			if field.Multiple {
				value = asList(value)
			}
			data[key] = value
		default:
			data[key] = value
		}
	}
	return data
}

// asList is a submitted value as a list: one choice arrives on its own.
func asList(value any) []any {
	if list, isList := value.([]any); isList {
		return list
	}
	return []any{value}
}

// refuseSendAndWait answers a page that can no longer be answered: past its
// deadline, or spent. It reports whether it answered.
func (handler *FormWaiting) refuseSendAndWait(w http.ResponseWriter, r *http.Request, wait repository.Wait, page SendAndWaitPage) bool {
	// The deadline first: a limited wait is spent by its limit too, and that
	// page is no longer waiting rather than answered.
	if !handler.clock().Before(wait.ExpiresAt) {
		writeSendAndWaitExpired(w, r)
		return true
	}
	if wait.Outcome == repository.WaitOutcomeCancelled {
		writeSendAndWaitCancelled(w, r)
		return true
	}
	if wait.ConsumedAt != nil {
		writeSendAndWaitAnswered(w, r, page.Attribution)
		return true
	}
	return false
}

func writeSendAndWaitAnswered(w http.ResponseWriter, r *http.Request, attribution bool) {
	writeAnswer(w, r, http.StatusConflict, "Already answered",
		"A response to this message has already been recorded.", attribution)
}

func writeSendAndWaitCancelled(w http.ResponseWriter, r *http.Request) {
	writeAnswer(w, r, http.StatusGone, "No longer waiting",
		"The workflow that sent this message was stopped. No response is needed.", false)
}

func writeSendAndWaitExpired(w http.ResponseWriter, r *http.Request) {
	writeAnswer(w, r, http.StatusGone, "No longer waiting",
		"This message is no longer waiting for a response.", false)
}

// ValidateSendAndWaitSettings refuses the response settings no node's send
// and wait can run: a response type other than approval or free text (n8n's
// customForm among them: a node that answers by a custom form checks its
// response type with SendAndWaitResponseTypeRefusal and its limit with
// ValidateSendAndWaitLimit instead), a negative wait limit, and a limit at a
// specified time with no time. Values an expression supplies are checked when
// the node runs. It lives here, beside the page those settings build, so a
// node pack's own rule can share it with the built-in nodes'.
func ValidateSendAndWaitSettings(parameters map[string]any) error {
	if responseType, literal := parameters["responseType"].(string); literal && responseType != "" {
		if err := SendAndWaitResponseTypeRefusal(responseType, false); err != nil {
			return fmt.Errorf("send and wait %w", err)
		}
	}
	return ValidateSendAndWaitLimit(parameters)
}

// SendAndWaitResponseTypeRefusal refuses a response type a channel's send and
// wait cannot answer by: approval and free text are every channel's, and a
// custom form only a channel whose node draws one (customForm). It is nil for
// a type the channel answers by.
func SendAndWaitResponseTypeRefusal(responseType string, customForm bool) error {
	switch {
	case responseType == SendAndWaitApproval, responseType == SendAndWaitFreeText:
		return nil
	case customForm && responseType == SendAndWaitCustomForm:
		return nil
	case customForm:
		return fmt.Errorf("response type %q is not supported; use approval, freeText or customForm", responseType)
	default:
		return fmt.Errorf("response type %q is not supported; use approval or freeText", responseType)
	}
}

// ValidateSendAndWaitLimit refuses a wait limit no send and wait can hold: a
// negative one, and one at a specified time with no time.
func ValidateSendAndWaitLimit(parameters map[string]any) error {
	options, _ := parameters["options"].(map[string]any)
	limit, _ := options["limitWaitTime"].(map[string]any)
	values, _ := limit["values"].(map[string]any)
	if values == nil {
		return nil
	}
	if amount, ok := values["resumeAmount"].(float64); ok && amount < 0 {
		return fmt.Errorf("a wait limit cannot be negative")
	}
	if limitType, _ := values["limitType"].(string); limitType == "atSpecifiedTime" && values["maxDateAndTime"] == nil {
		return fmt.Errorf("a wait limit at a specified time needs that time")
	}
	return nil
}

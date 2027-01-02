package n8n

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The n8n OpenAI node's media operations: drawing a picture, speaking a text,
// transcribing and translating a recording.
//
// They store their settings differently from the chat message. The model is a
// plain `model` string below typeVersion 2.2 (a `modelId` locator from 2.2),
// the generation settings live in `options`, and the speech recognition
// operations name no model at all because n8n always asks whisper-1. Each is
// mapped here onto the app node's own keys, with the model written out so the
// imported step asks the model the source did rather than this node's chat
// default.

// The models n8n asks when the node names none.
const (
	openAiImageModelBefore22 = "dall-e-3"
	openAiImageModelFrom22   = "gpt-image-1-mini"
	openAiSpeechModel        = "tts-1"
	openAiWhisperModel       = "whisper-1"
	openAiVisionModel        = "gpt-4o"
	openAiImageQuestion      = "Describe what is in this image."
	// openAiDalleSuccessor is what a DALL·E step is pointed at instead. OpenAI
	// shut the DALL·E models down on 12 May 2026, so a step left on one would
	// import cleanly and then fail on its first run.
	openAiDalleSuccessor = "gpt-image-1"
)

// openAiResourceOperation reads the resource and the operation the source
// node runs. An unset operation is the default n8n's editor gives that
// resource, which differs by resource and, for text, by version: v1 messages
// a model, v2 moved the text resource to the Responses protocol.
func openAiResourceOperation(node Node) (string, string) {
	resource := strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "resource")))
	if resource == "" {
		resource = "text"
	}
	operation := strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "operation")))
	if operation != "" {
		return resource, operation
	}
	switch resource {
	case "text":
		if node.TypeVersion >= 2 {
			return resource, "response"
		}
		return resource, "message"
	case "image", "audio", "video":
		return resource, "generate"
	case "file":
		return resource, "upload"
	case "assistant":
		return resource, "message"
	case "conversation":
		return resource, "create"
	}
	return resource, ""
}

// openAiAppToKilas maps n8n's OpenAI node onto the app node. The chat message
// and the image reading share the chat completion's keys; the media
// operations each have their own translator. Whatever the operation, it is
// written out: this node's own default for an unset operation reads an image
// rather than drawing one, which is the opposite of n8n's.
func openAiAppToKilas(node Node) (map[string]any, []Unsupported) {
	resource, operation := openAiResourceOperation(node)
	var converted map[string]any
	var issues []Unsupported
	switch resource + "/" + operation {
	case "text/response":
		converted, issues = openAiResponseToKilas(node)
		operation = "message"
	case "image/generate":
		converted, issues = openAiImageGenerationToKilas(node)
	case "audio/generate":
		converted, issues = openAiSpeechToKilas(node)
	case "audio/transcribe", "audio/translate":
		converted, issues = openAiSpeechRecognitionToKilas(node)
	case "image/analyze":
		converted, issues = appModelToKilas(node, false)
		if strings.TrimSpace(textOf(node.Parameters["text"])) == "" {
			// n8n asks what is in the picture, and leaves that out of the file.
			converted["text"] = openAiImageQuestion
		}
		if node.Parameters["modelId"] == nil {
			// The first versions of the node had no choice of model: they asked
			// a vision preview that OpenAI has since retired.
			converted["modelId"] = modelLocator(nil, openAiVisionModel)
			issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "modelId",
				Reason: "this step names no model, and the one n8n asked for it is retired; it asks " + openAiVisionModel + " here"})
		}
		// Version 2 answers with the Responses API's list of messages, and made
		// each entry a field of the item.
		raw := node.Parameters["simplify"] == false
		switch {
		case node.TypeVersion >= 2 && raw:
			converted[nodes.AppAnswerKey] = nodes.AppAnswerOutput
		case node.TypeVersion >= 2:
			converted[nodes.AppAnswerKey] = nodes.AppAnswerEntries
		case raw:
			converted[nodes.AppAnswerKey] = nodes.AppAnswerChoices
		}
		if input := stringParameter(node.Parameters, "inputType"); input == "" || input == "url" {
			// n8n leaves its default, which is the address, out of the file.
			if addresses := node.Parameters["imageUrls"]; strings.TrimSpace(textOf(addresses)) != "" {
				converted["imageUrls"] = fromN8NValue(addresses)
			}
		}
	case "text/message":
		converted, issues = appModelToKilas(node, false)
		// The steps after it read the answer where n8n's node puts it.
		converted[nodes.AppAnswerKey] = nodes.AppAnswerMessage
		if node.Parameters["simplify"] == false {
			converted[nodes.AppAnswerKey] = nodes.AppAnswerChoices
		}
	default:
		converted, issues = appModelToKilas(node, false)
	}
	converted["resource"] = resource
	converted["operation"] = operation
	return converted, issues
}

// openAiImageGenerationToKilas maps the image resource's generate operation.
func openAiImageGenerationToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	issues := make([]Unsupported, 0)
	if value, present := node.Parameters["baseUrl"]; present {
		converted["baseUrl"] = fromN8NValue(value)
	}
	if prompt, present := node.Parameters["prompt"]; present && strings.TrimSpace(textOf(prompt)) != "" {
		converted["text"] = fromN8NValue(prompt)
	} else {
		issues = append(issues, missingText("prompt", "picture to draw"))
	}
	fallback := openAiImageModelBefore22
	if node.TypeVersion >= 2.2 {
		fallback = openAiImageModelFrom22
	}
	source := node.Parameters["modelId"]
	if source == nil {
		source = node.Parameters["model"]
	}
	model := modelLocator(source, fallback)
	name, _ := model["value"].(string)
	retired := strings.HasPrefix(strings.ToLower(name), "dall-e")
	if retired {
		model["mode"], model["value"] = "id", openAiDalleSuccessor
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "model",
			Reason: fmt.Sprintf("this step asked %s, which OpenAI shut down on 12 May 2026; it now asks %s, "+
				"whose pictures, sizes and prices differ", name, openAiDalleSuccessor),
		})
	}
	converted["modelId"] = model

	options, _ := node.Parameters["options"].(map[string]any)
	settings := map[string]bool{}
	for key := range options {
		settings[key] = true
	}
	take := func(key string) (any, bool) {
		value, present := options[key]
		delete(settings, key)
		return value, present && value != nil
	}
	if count, present := take("n"); present {
		converted["imageCount"] = fromN8NValue(count)
	}
	if output, present := take("binaryPropertyOutput"); present {
		converted["binaryOutput"] = fromN8NValue(output)
	}
	dalleQuality, hasDalleQuality := take("dalleQuality")
	quality, hasQuality := take("quality")
	switch {
	case retired && hasDalleQuality:
		converted["imageQuality"] = openAiDalleGrade(dalleQuality)
		if hasQuality {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.quality",
				Reason: fmt.Sprintf("this step also set the quality %v, which %s ignored; its DALL·E quality was carried instead", quality, name),
			})
		}
	case hasQuality:
		if retired {
			// A DALL·E step's own grade names (standard, hd) are not words the
			// successor takes; anything else is carried as written.
			converted["imageQuality"] = openAiDalleGrade(quality)
		} else {
			converted["imageQuality"] = fromN8NValue(quality)
		}
	}
	if !retired && hasDalleQuality {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.dalleQuality",
			Reason: fmt.Sprintf("this step set the DALL·E quality %v, which %s does not take; it is not sent", dalleQuality, name),
		})
	}
	if size, present := take("size"); present {
		text, isText := size.(string)
		switch {
		case !retired || !isText:
			converted["imageSize"] = fromN8NValue(size)
		case text == "1792x1024":
			converted["imageSize"] = "1536x1024"
		case text == "1024x1792":
			converted["imageSize"] = "1024x1536"
		case text == "1024x1024":
			converted["imageSize"] = text
		default:
			// DALL·E 2's small squares have no counterpart; the successor's
			// smallest picture is drawn instead.
			converted["imageSize"] = "1024x1024"
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.size",
				Reason: fmt.Sprintf("the %s size has no counterpart on %s, so a 1024x1024 picture is drawn instead", text, openAiDalleSuccessor),
			})
		}
	}
	if style, present := take("style"); present {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.style",
			Reason: fmt.Sprintf("this step asked for the %v style, which only DALL·E 3 took; it is not sent", style),
		})
	}
	if urls, present := take("returnImageUrls"); present && urls == true {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "options.returnImageUrls",
			Reason: "this step answers with links to the pictures, which only the DALL·E models gave and OpenAI shut down " +
				"on 12 May 2026; the pictures now arrive as files in the item's binary data. Point the steps after it at the " +
				"file rather than at $json.url before activating",
		})
	}
	issues = append(issues, droppedOptions(settings, "the image endpoint call")...)
	return converted, issues
}

// openAiDalleGrade puts a DALL·E quality grade on the successor's scale:
// standard is its middle grade, hd its top one. A value that is neither is
// carried as written, so an expression still reaches the call.
func openAiDalleGrade(value any) any {
	text, isText := value.(string)
	switch {
	case isText && strings.EqualFold(text, "hd"):
		return "high"
	case isText && strings.EqualFold(text, "standard"):
		return "medium"
	case isText && strings.HasPrefix(text, "="):
		return fromN8NValue(value)
	case isText && text != "":
		return text
	}
	return "medium"
}

// openAiSpeechToKilas maps the audio resource's generate operation.
func openAiSpeechToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	issues := make([]Unsupported, 0)
	for _, key := range []string{"baseUrl", "input", "voice"} {
		if value, present := node.Parameters[key]; present {
			converted[key] = fromN8NValue(value)
		}
	}
	if strings.TrimSpace(textOf(node.Parameters["input"])) == "" {
		delete(converted, "input")
		issues = append(issues, missingText("input", "text to speak"))
	}
	source := node.Parameters["modelId"]
	if source == nil {
		source = node.Parameters["model"]
	}
	converted["modelId"] = modelLocator(source, openAiSpeechModel)
	options, _ := node.Parameters["options"].(map[string]any)
	settings := map[string]bool{}
	for key := range options {
		settings[key] = true
	}
	for n8nKey, kilasKey := range map[string]string{
		"response_format": "audioFormat", "speed": "audioSpeed", "binaryPropertyOutput": "binaryOutput",
	} {
		if value, present := options[n8nKey]; present && value != nil {
			converted[kilasKey] = fromN8NValue(value)
		}
		delete(settings, n8nKey)
	}
	issues = append(issues, droppedOptions(settings, "the speech endpoint call")...)
	return converted, issues
}

// openAiSpeechRecognitionToKilas maps transcription and translation. n8n
// keeps the spoken language among the options and always asks whisper-1; both
// are written where this node reads them.
func openAiSpeechRecognitionToKilas(node Node) (map[string]any, []Unsupported) {
	converted, issues := appModelToKilas(node, false)
	if _, named := converted["modelId"]; !named {
		converted["modelId"] = modelLocator(nil, openAiWhisperModel)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if language, present := options["language"]; present && language != nil && language != "" {
		if _, set := converted["language"]; !set {
			converted["language"] = fromN8NValue(language)
		}
	}
	return converted, issues
}

// missingText refuses a media step whose source left the text it works from
// empty. n8n refuses the same step when it runs; saying so at import keeps the
// template from counting as ready when it can never run.
func missingText(field, what string) Unsupported {
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: fmt.Sprintf("this step has no %s, so it has nothing to send; write one before activating", what),
	}
}

// droppedOptions names each option left over after a translator took the
// ones it carries, so nothing the source set disappears without a word.
func droppedOptions(remaining map[string]bool, call string) []Unsupported {
	keys := make([]string, 0, len(remaining))
	for key := range remaining {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	issues := make([]Unsupported, 0, len(keys))
	for _, key := range keys {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("this node set %s, which %s here does not send; the provider's own default applies", key, call),
		})
	}
	return issues
}

// openAiMediaToN8N writes the media operations back in n8n's spelling at the
// export version, 1.8: the model as a plain string, the generation settings
// under options, the speech recognition language among the options too.
// handled is false for the operations the chat translator writes.
func openAiMediaToN8N(node workflow.Node) (map[string]any, []Lossy, bool) {
	resource := strings.ToLower(textOf(node.Parameters["resource"]))
	operation := strings.ToLower(textOf(node.Parameters["operation"]))
	parameters := map[string]any{"resource": resource, "operation": operation}
	options := map[string]any{}
	lossy := make([]Lossy, 0)
	carry := func(from, to string, into map[string]any) {
		if value, present := node.Parameters[from]; present && value != nil {
			into[to] = toN8NValue(value)
		}
	}
	model := func() {
		if name := locatorName(node.Parameters["modelId"]); name != "" {
			parameters["model"] = name
		}
	}
	carried := map[string]bool{}
	carry("baseUrl", "baseUrl", parameters)
	switch resource + "/" + operation {
	case "image/generate":
		model()
		if name := locatorName(node.Parameters["modelId"]); name != "" && !openAiExportImageModels[name] {
			lossy = append(lossy, Lossy{
				Field: "modelId",
				Reason: fmt.Sprintf("n8n's OpenAI node at version %v offers %s for pictures, not %s; the name is written, "+
					"but n8n may refuse it until the step is moved to a model it lists", openAiExportVersion,
					strings.Join(openAiExportImageModelNames, ", "), name),
			})
		}
		carry("text", "prompt", parameters)
		carry("imageCount", "n", options)
		carry("imageQuality", "quality", options)
		carry("imageSize", "size", options)
		carry("binaryOutput", "binaryPropertyOutput", options)
	case "audio/generate":
		model()
		carry("input", "input", parameters)
		carry("voice", "voice", parameters)
		carry("audioFormat", "response_format", options)
		carry("audioSpeed", "speed", options)
		carry("binaryOutput", "binaryPropertyOutput", options)
	case "audio/transcribe", "audio/translate":
		// n8n's speech recognition always asks whisper-1 and stores no model.
		if name := locatorName(node.Parameters["modelId"]); name != "" && name != openAiWhisperModel {
			lossy = append(lossy, Lossy{
				Field:  "modelId",
				Reason: fmt.Sprintf("n8n's OpenAI node always asks %s here, so this step's %s is not carried", openAiWhisperModel, name),
			})
		}
		carry("binaryInput", "binaryPropertyName", parameters)
		if operation == "transcribe" {
			carry("language", "language", options)
		}
		if settings, _ := node.Parameters["options"].(map[string]any); settings != nil {
			if value, present := settings["temperature"]; present && value != nil {
				options["temperature"] = toN8NValue(value)
			}
		}
		carried["temperature"] = true
	default:
		return nil, nil, false
	}
	// The model options this node keeps (retries, timeout, the chat
	// settings) have no place on n8n's media operations; each one set is
	// named rather than left behind without a word.
	if settings, _ := node.Parameters["options"].(map[string]any); settings != nil {
		keys := make([]string, 0, len(settings))
		for key, value := range settings {
			if value != nil && !carried[key] {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			lossy = append(lossy, Lossy{
				Field:  "options." + key,
				Reason: fmt.Sprintf("n8n's OpenAI node has no %s setting for %s/%s, so it is not carried", key, resource, operation),
			})
		}
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, lossy, true
}

// openAiExportVersion is the n8n OpenAI node version the exporter writes;
// openAiExportImageModels the picture models its model list offers there.
const openAiExportVersion = 1.8

var (
	openAiExportImageModelNames = []string{"dall-e-2", "dall-e-3", "gpt-image-1"}
	openAiExportImageModels     = map[string]bool{"dall-e-2": true, "dall-e-3": true, "gpt-image-1": true}
)

// openAiNativeOperation spells out the operation a native step left unset,
// the way this server's node reads it (an image is analyzed, audio is
// transcribed). n8n reads a missing operation as generate for both, so the
// export has to name it or the step would change meaning on the way out.
func openAiNativeOperation(node workflow.Node) workflow.Node {
	resource := strings.ToLower(textOf(node.Parameters["resource"]))
	if textOf(node.Parameters["operation"]) != "" {
		return node
	}
	var operation string
	switch resource {
	case "image":
		operation = "analyze"
	case "audio":
		operation = "transcribe"
	default:
		return node
	}
	parameters := make(map[string]any, len(node.Parameters)+1)
	for key, value := range node.Parameters {
		parameters[key] = value
	}
	parameters["operation"] = operation
	node.Parameters = parameters
	return node
}

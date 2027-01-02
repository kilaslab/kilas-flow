// The OpenAI app node's media operations: drawing a picture, speaking a text,
// and translating a recording into English.
//
// None of the three is a chat completion, so none goes through the adapter.
// Each is this node's own request to the provider's media endpoint, sent the
// way the transcription already is: through the deployment's policy-bound
// client, authenticated through the engine's credential seam so the
// credential's placement and domain scope apply as they do on an HTTP Request
// node, and bounded by the node's own timeout. What comes back as a file is
// stored in the run's binary store and only its reference enters the item.
package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The media operations' own parameter limits, as the provider documents them.
// Checked here so a misconfigured node fails with the number named, before
// anything is spent.
const (
	appMaxImageCount   = 10
	appMinSpeechSpeed  = 0.25
	appMaxSpeechSpeed  = 4.0
	appDefaultVoice    = "alloy"
	appDefaultAudioFmt = "mp3"
	appDefaultOutput   = "data"
)

// appSpeechVoices are the voices the speech endpoint offers.
var appSpeechVoices = []string{
	"alloy", "ash", "ballad", "cedar", "coral", "echo", "fable", "marin", "nova", "onyx", "sage", "shimmer", "verse",
}

// appSpeechFormats are the audio encodings the speech endpoint returns, each
// with the media type the stored file is labelled with.
var appSpeechFormats = map[string]string{
	"mp3":  "audio/mpeg",
	"opus": "audio/opus",
	"aac":  "audio/aac",
	"flac": "audio/flac",
	"wav":  "audio/wav",
	"pcm":  "audio/pcm",
}

// appPost sends one request to a path under the node's base URL and returns
// the answer's body and headers. A status of 400 or above is an error that
// carries the status and a bounded piece of the body; a body past the
// deployment's size limit is an error rather than half a file.
func (executor *AppModelExecutor) appPost(ctx context.Context, ir workflow.IRNode, request engine.Request, bound resolvedAppModel, what, path, contentType string, payload []byte) ([]byte, http.Header, error) {
	endpoint := strings.TrimRight(bound.baseURL, "/") + path
	target, err := url.Parse(endpoint)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the %s URL is not a valid URL", ir.Name, what)
	}
	if err := executor.models.policy.CheckURL(target); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	callCtx, cancel := context.WithTimeout(ctx, bound.mediaTimeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(callCtx, http.MethodPost, target.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: build the %s request: %w", ir.Name, what, err)
	}
	httpRequest.Header.Set("Content-Type", contentType)
	if err := request.AuthenticateAs(callCtx, ir, executor.provider.credentialType, httpRequest); err != nil {
		return nil, nil, err
	}
	response, err := awaiting.Do(executor.models.client, httpRequest)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	answer, truncated, err := executor.models.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read the %s response: %w", ir.Name, what, err)
	}
	if truncated {
		return nil, nil, fmt.Errorf("node %q: the %s response exceeds the configured size limit", ir.Name, what)
	}
	if response.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("node %q: %s failed with status %d: %s",
			ir.Name, what, response.StatusCode, appErrorSnippet([]byte(request.Scrub(string(answer)))))
	}
	return answer, response.Header, nil
}

// appAudioField is the binary field with the recording.
func appAudioField(parameters map[string]any) string {
	return firstNonEmpty(strings.TrimSpace(textValue(parameters["binaryInput"], "")), appDefaultOutput)
}

// appWriteAudio writes the item's audio binary into a form for the speech
// recognition endpoints, straight from the store, refusing a missing field, a
// non-audio file and a file past the size the provider accepts.
func appWriteAudio(ir workflow.IRNode, request engine.Request, parameters map[string]any, item workflow.Item, what string, payload *bytes.Buffer, writer *multipart.Writer) error {
	key := appAudioField(parameters)
	reference, ok := item.Binary[key]
	if !ok {
		return fmt.Errorf("node %q: reads binary %q, which the item does not carry", ir.Name, key)
	}
	if !mayBeRecording(reference.MediaType) {
		return fmt.Errorf("node %q: reads binary %q, which is %q rather than audio",
			ir.Name, key, reference.MediaType)
	}
	if request.Binaries == nil {
		return fmt.Errorf("node %q: reads binary %q, but this run has no binary store", ir.Name, key)
	}
	body, resolved, err := request.Binaries.Get(reference.ID)
	if err != nil {
		return fmt.Errorf("node %q: read audio %q: %w", ir.Name, key, err)
	}
	defer body.Close()
	mediaType := resolved.MediaType
	if mediaType == "" {
		mediaType = reference.MediaType
	}
	payload.Grow(int(max(0, min(resolved.Size, maxTranscriptionUploadBytes))) + 4096)
	file, err := writer.CreateFormFile("file", appAudioFilename(reference, mediaType))
	if err != nil {
		return fmt.Errorf("node %q: build the %s request: %w", ir.Name, what, err)
	}
	written, err := io.Copy(file, io.LimitReader(body, maxTranscriptionUploadBytes+1))
	if err != nil {
		return fmt.Errorf("node %q: read audio %q: %w", ir.Name, key, err)
	}
	if written > maxTranscriptionUploadBytes {
		return fmt.Errorf("node %q: reads binary %q, which is larger than the %d MiB the speech endpoints accept",
			ir.Name, key, maxTranscriptionUploadBytes>>20)
	}
	return nil
}

// mayBeRecording reports whether a file with this media type can hold speech:
// sound, a video, which the speech endpoints read the sound of, or a file that
// came without a type of its own.
func mayBeRecording(media string) bool {
	media = mediaType(media)
	switch media {
	case "", "application/octet-stream", "application/ogg", "application/mp4":
		return true
	}
	return strings.HasPrefix(media, "audio/") || strings.HasPrefix(media, "video/")
}

// recognizeSpeech uploads the item's audio to one of the two speech
// recognition endpoints — transcriptions, which keeps the spoken language, or
// translations, which answers in English — and emits the text under n8n's key.
func (executor *AppModelExecutor) recognizeSpeech(ctx context.Context, ir workflow.IRNode, request engine.Request, bound resolvedAppModel, parameters map[string]any, item workflow.Item, translate bool) (workflow.Item, error) {
	what, path := "transcription", "/audio/transcriptions"
	if translate {
		what, path = "translation", "/audio/translations"
	}
	var files engine.HeldFiles
	defer files.Release(ctx)
	if err := files.Hold(ctx, request.Binaries, 1, maxTranscriptionUploadBytes, attachedFiles(item, appAudioField(parameters))...); err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: read the audio: %w", ir.Name, err)
	}
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	if err := appWriteAudio(ir, request, parameters, item, what, &payload, writer); err != nil {
		return workflow.Item{}, err
	}
	fields := [][2]string{{"model", bound.name}, {"response_format", "json"}}
	if !translate {
		// The translation endpoint always answers in English; a spoken
		// language is the transcription's hint only.
		if language := strings.TrimSpace(textValue(parameters["language"], "")); language != "" {
			fields = append(fields, [2]string{"language", language})
		}
	}
	// The speech endpoints take a temperature from 0 to 1, a narrower range
	// than the chat models' 0 to 2. A step whose temperature was set for a
	// chat model keeps running with the endpoint's own default instead of
	// being refused by the provider.
	if bound.temperature != nil && *bound.temperature >= 0 && *bound.temperature <= 1 {
		fields = append(fields, [2]string{"temperature", strconv.FormatFloat(*bound.temperature, 'f', -1, 64)})
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return workflow.Item{}, fmt.Errorf("node %q: build the %s request: %w", ir.Name, what, err)
		}
	}
	if err := writer.Close(); err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: build the %s request: %w", ir.Name, what, err)
	}
	answer, _, err := executor.appPost(ctx, ir, request, bound, what, path, writer.FormDataContentType(), payload.Bytes())
	if err != nil {
		return workflow.Item{}, err
	}
	var recognized struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(answer, &recognized); err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: decode the %s response: %w", ir.Name, what, err)
	}
	return workflow.Item{JSON: map[string]any{"text": recognized.Text}}, nil
}

// generateImage runs the image resource's generate operation: one prompt, one
// or more pictures, each its own item with the picture stored as a file.
//
// The gpt-image models always answer with the picture's bytes and refuse the
// response_format field, so it is sent only to a model that is not one of
// them, asking for the bytes too: a picture held as a provider URL expires
// within the hour, which is not something a workflow should be handed. An
// entry that comes back as a URL anyway (a compatible endpoint that ignores
// the ask) is emitted as that URL rather than dropped.
func (executor *AppModelExecutor) generateImage(ctx context.Context, ir workflow.IRNode, request engine.Request, bound resolvedAppModel, parameters map[string]any) ([]workflow.Item, error) {
	prompt := strings.TrimSpace(textValue(parameters["text"], ""))
	if prompt == "" {
		return nil, fmt.Errorf("node %q: the image prompt is empty", ir.Name)
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, binary.ErrNotConfigured)
	}
	body := map[string]any{"model": bound.name, "prompt": prompt}
	if count, present, err := appWholeNumber(parameters["imageCount"]); err != nil {
		return nil, fmt.Errorf("node %q: imageCount %w", ir.Name, err)
	} else if present {
		if count < 1 || count > appMaxImageCount {
			return nil, fmt.Errorf("node %q: imageCount is %d, want 1 to %d", ir.Name, count, appMaxImageCount)
		}
		body["n"] = count
	}
	for key, field := range map[string]string{"imageSize": "size", "imageQuality": "quality"} {
		if value := strings.TrimSpace(textValue(parameters[key], "")); value != "" {
			body[field] = value
		}
	}
	if !strings.HasPrefix(strings.ToLower(bound.name), "gpt-image") {
		body["response_format"] = "b64_json"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("node %q: build the image request: %w", ir.Name, err)
	}
	answer, _, err := executor.appPost(ctx, ir, request, bound, "image generation", "/images/generations", "application/json", payload)
	if err != nil {
		return nil, err
	}
	var generated struct {
		Data []struct {
			B64JSON       string `json:"b64_json"`
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
		OutputFormat string `json:"output_format"`
	}
	if err := json.Unmarshal(answer, &generated); err != nil {
		return nil, fmt.Errorf("node %q: decode the image response: %w", ir.Name, err)
	}
	if len(generated.Data) == 0 {
		return nil, fmt.Errorf("node %q: the image response carried no picture", ir.Name)
	}
	field := appOutputField(parameters)
	items := make([]workflow.Item, 0, len(generated.Data))
	for index, entry := range generated.Data {
		if entry.B64JSON == "" {
			if entry.URL == "" {
				return nil, fmt.Errorf("node %q: picture %d in the image response has neither data nor a URL", ir.Name, index+1)
			}
			fields := map[string]any{"url": entry.URL}
			if entry.RevisedPrompt != "" {
				fields["revised_prompt"] = entry.RevisedPrompt
			}
			items = append(items, workflow.Item{JSON: fields})
			continue
		}
		picture, err := base64.StdEncoding.DecodeString(entry.B64JSON)
		if err != nil {
			return nil, fmt.Errorf("node %q: picture %d in the image response is not valid base64", ir.Name, index+1)
		}
		mediaType := http.DetectContentType(picture)
		if !strings.HasPrefix(mediaType, "image/") {
			// The bytes did not sniff as a picture; the format the provider
			// named is the better label, and PNG is its default.
			mediaType = "image/" + appImageFormat(generated.OutputFormat)
		}
		item, err := appStoredFileItem(ir, request, field, "image", mediaType, picture)
		if err != nil {
			return nil, err
		}
		if entry.RevisedPrompt != "" {
			item.JSON["revised_prompt"] = entry.RevisedPrompt
		}
		items = append(items, item)
	}
	return items, nil
}

// generateSpeech runs the audio resource's generate operation: a text spoken
// in one voice, stored as one audio file.
func (executor *AppModelExecutor) generateSpeech(ctx context.Context, ir workflow.IRNode, request engine.Request, bound resolvedAppModel, parameters map[string]any) (workflow.Item, error) {
	input := textValue(parameters["input"], "")
	if strings.TrimSpace(input) == "" {
		return workflow.Item{}, fmt.Errorf("node %q: the text to speak is empty", ir.Name)
	}
	if request.Binaries == nil {
		return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, binary.ErrNotConfigured)
	}
	voice := strings.TrimSpace(textValue(parameters["voice"], appDefaultVoice))
	if voice == "" {
		voice = appDefaultVoice
	}
	format := strings.ToLower(strings.TrimSpace(textValue(parameters["audioFormat"], appDefaultAudioFmt)))
	if format == "" {
		format = appDefaultAudioFmt
	}
	mediaType, known := appSpeechFormats[format]
	if !known {
		return workflow.Item{}, fmt.Errorf("node %q: audioFormat %q is not one the speech endpoint returns; want mp3, opus, aac, flac, wav or pcm", ir.Name, format)
	}
	body := map[string]any{"model": bound.name, "input": input, "voice": voice, "response_format": format}
	if speed, present, err := appNumber(parameters["audioSpeed"]); err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: audioSpeed %w", ir.Name, err)
	} else if present {
		if speed < appMinSpeechSpeed || speed > appMaxSpeechSpeed {
			return workflow.Item{}, fmt.Errorf("node %q: audioSpeed is %g, want %g to %g", ir.Name, speed, appMinSpeechSpeed, appMaxSpeechSpeed)
		}
		body["speed"] = speed
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: build the speech request: %w", ir.Name, err)
	}
	answer, header, err := executor.appPost(ctx, ir, request, bound, "speech", "/audio/speech", "application/json", payload)
	if err != nil {
		return workflow.Item{}, err
	}
	if len(answer) == 0 {
		return workflow.Item{}, fmt.Errorf("node %q: the speech response carried no audio", ir.Name)
	}
	// A JSON body on a success status is not audio: a gateway's envelope or a
	// misrouted endpoint, which must not be stored as a sound file.
	if responseType, _, _ := mime.ParseMediaType(header.Get("Content-Type")); responseType == "application/json" {
		return workflow.Item{}, fmt.Errorf("node %q: the speech endpoint answered with JSON rather than audio: %s", ir.Name, appErrorSnippet([]byte(request.Scrub(string(answer)))))
	}
	return appStoredFileItem(ir, request, appOutputField(parameters), "audio."+format, mediaType, answer)
}

// appStoredFileItem stores one produced file and builds the item carrying it:
// the reference under the output field, and the file's name, type and size on
// the item's JSON under the keys n8n's binary metadata uses, so a workflow
// that reads `$json.mimeType` after this step still resolves.
func appStoredFileItem(ir workflow.IRNode, request engine.Request, field, name, mediaType string, contents []byte) (workflow.Item, error) {
	if !strings.Contains(name, ".") {
		if extensions, _ := mime.ExtensionsByType(mediaType); len(extensions) > 0 {
			name += appPreferredExtension(mediaType, extensions)
		}
	}
	reference, err := request.Binaries.Put(name, mediaType, bytes.NewReader(contents))
	if err != nil {
		return workflow.Item{}, fmt.Errorf("node %q: store %s: %w", ir.Name, name, err)
	}
	if reference.FileName == "" {
		reference.FileName = name
	}
	if reference.MediaType == "" {
		reference.MediaType = mediaType
	}
	return workflow.Item{
		JSON: map[string]any{
			"fileName": reference.FileName,
			"mimeType": reference.MediaType,
			"fileSize": float64(len(contents)),
		},
		Binary: map[string]workflow.BinaryRef{field: reference},
	}, nil
}

// appPreferredExtension picks the common extension for the image types whose
// system tables list a rare one first (.jfif for JPEG).
func appPreferredExtension(mediaType string, extensions []string) string {
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	}
	return extensions[0]
}

// appImageFormat reads the output format the image endpoint named, PNG when
// it named none or one this node does not know.
func appImageFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jpeg", "jpg":
		return "jpeg"
	case "webp":
		return "webp"
	default:
		return "png"
	}
}

// appOutputField is the binary field a produced file is written to.
func appOutputField(parameters map[string]any) string {
	field := strings.TrimSpace(textValue(parameters["binaryOutput"], appDefaultOutput))
	if field == "" {
		return appDefaultOutput
	}
	return field
}

// appNumber reads an optional number that may arrive as text after an
// expression resolved. Absent and empty are "not set".
func appNumber(value any) (float64, bool, error) {
	switch typed := value.(type) {
	case nil:
		return 0, false, nil
	case float64:
		return typed, true, nil
	case int:
		return float64(typed), true, nil
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false, fmt.Errorf("is %q, which is not a number", typed.String())
		}
		return parsed, true, nil
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false, nil
		}
		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return 0, false, fmt.Errorf("is %q, which is not a number", typed)
		}
		return parsed, true, nil
	default:
		return 0, false, fmt.Errorf("is %v, which is not a number", typed)
	}
}

// appWholeNumber reads an optional whole number.
func appWholeNumber(value any) (int, bool, error) {
	number, present, err := appNumber(value)
	if err != nil || !present {
		return 0, present, err
	}
	if number != float64(int(number)) {
		return 0, false, fmt.Errorf("is %g, which is not a whole number", number)
	}
	return int(number), true, nil
}

// appMediaParameters are the media operations' own parameters, each shown
// only where its operation is the one chosen.
func appMediaParameters() []node.PropertyDefinition {
	generating := func(resource string) []node.VisibilityCondition {
		return []node.VisibilityCondition{
			{Key: "resource", Equals: resource},
			{Key: "operation", Equals: appOperationGenerate},
		}
	}
	voices := make([]node.PropertyOption, 0, len(appSpeechVoices))
	for _, voice := range appSpeechVoices {
		voices = append(voices, node.PropertyOption{Label: strings.ToUpper(voice[:1]) + voice[1:], Value: voice})
	}
	return []node.PropertyDefinition{
		{
			Key: "input", Label: "Text input", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4}, Required: true,
			Description: "The text to speak. Supports expressions.",
			VisibleWhen: generating(appResourceAudio),
		},
		{
			Key: "voice", Label: "Voice", Kind: node.PropertyOptions, Default: appDefaultVoice, Options: voices,
			Description: "The voice the text is spoken in.",
			VisibleWhen: generating(appResourceAudio),
		},
		{
			Key: "audioFormat", Label: "Response format", Kind: node.PropertyOptions, Default: appDefaultAudioFmt,
			Options: []node.PropertyOption{
				{Label: "MP3", Value: "mp3"}, {Label: "Opus", Value: "opus"}, {Label: "AAC", Value: "aac"},
				{Label: "FLAC", Value: "flac"}, {Label: "WAV", Value: "wav"}, {Label: "PCM", Value: "pcm"},
			},
			Description: "The encoding of the audio file.",
			VisibleWhen: generating(appResourceAudio),
		},
		{
			Key: "audioSpeed", Label: "Audio speed", Kind: node.PropertyNumber, Default: float64(1),
			TypeOptions: &node.TypeOptions{MinValue: numberBound(appMinSpeechSpeed), MaxValue: numberBound(appMaxSpeechSpeed)},
			Description: "How fast the text is spoken, from 0.25 to 4.",
			VisibleWhen: generating(appResourceAudio),
		},
		{
			Key: "imageCount", Label: "Number of images", Kind: node.PropertyNumber, Default: float64(1),
			TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(appMaxImageCount)},
			Description: "How many pictures to draw. Each is its own item.",
			VisibleWhen: generating(appResourceImage),
		},
		{
			Key: "imageSize", Label: "Resolution", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{
				{Label: "Auto", Value: "auto"}, {Label: "1024x1024", Value: "1024x1024"},
				{Label: "1536x1024 (landscape)", Value: "1536x1024"}, {Label: "1024x1536 (portrait)", Value: "1024x1536"},
			},
			Description: "The picture's size. Left unset, the model picks.",
			VisibleWhen: generating(appResourceImage),
		},
		{
			Key: "imageQuality", Label: "Quality", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{
				{Label: "Auto", Value: "auto"}, {Label: "Low", Value: "low"},
				{Label: "Medium", Value: "medium"}, {Label: "High", Value: "high"},
			},
			Description: "Higher quality takes longer and costs more. Left unset, the model picks.",
			VisibleWhen: generating(appResourceImage),
		},
		{
			Key: "binaryOutput", Label: "Put output in field", Kind: node.PropertyString, Default: appDefaultOutput,
			Description: "The binary field the produced file is written to.",
			VisibleWhen: []node.VisibilityCondition{
				{Key: "resource", Equals: appResourceImage},
				{Key: "resource", Equals: appResourceAudio},
				{Key: "operation", Equals: appOperationGenerate},
			},
		},
	}
}

// validateAppImageGeneration refuses the literal settings the image endpoint
// would refuse. An expression is judged at run time.
func validateAppImageGeneration(parameters map[string]any) error {
	if expression.IsExpression(parameters["imageCount"]) {
		return nil
	}
	count, present, err := appWholeNumber(parameters["imageCount"])
	if err != nil {
		return fmt.Errorf("imageCount %w", err)
	}
	if present && (count < 1 || count > appMaxImageCount) {
		return fmt.Errorf("imageCount is %d, want 1 to %d", count, appMaxImageCount)
	}
	return nil
}

// validateAppSpeech refuses a literal format, voice or speed the speech
// endpoint does not take.
func validateAppSpeech(parameters map[string]any) error {
	if format := statementText(parameters, "audioFormat"); format != "" && format != "expression" {
		if _, known := appSpeechFormats[strings.ToLower(format)]; !known {
			return fmt.Errorf("audioFormat %q is not one the speech endpoint returns; want mp3, opus, aac, flac, wav or pcm", format)
		}
	}
	if voice := statementText(parameters, "voice"); voice != "" && voice != "expression" {
		known := false
		for _, offered := range appSpeechVoices {
			known = known || strings.EqualFold(offered, voice)
		}
		if !known {
			return fmt.Errorf("voice %q is not one the speech endpoint offers; want one of %s", voice, strings.Join(appSpeechVoices, ", "))
		}
	}
	if expression.IsExpression(parameters["audioSpeed"]) {
		return nil
	}
	speed, present, err := appNumber(parameters["audioSpeed"])
	if err != nil {
		return fmt.Errorf("audioSpeed %w", err)
	}
	if present && (speed < appMinSpeechSpeed || speed > appMaxSpeechSpeed) {
		return fmt.Errorf("audioSpeed is %g, want %g to %g", speed, appMinSpeechSpeed, appMaxSpeechSpeed)
	}
	return nil
}

package nodes_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const opusVoiceNote = "OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x01\x02\x03\x04\x00\x00\x00\x00\x05\x06\x07\x08\x01\x13OpusHead\x01\x01"

// A server that calls a file application/octet-stream says nothing about it,
// so its name does, or its first bytes. A guess never makes it a page.
func TestHTTPRequestTellsAnUntypedFilesType(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ path, declared, disposition, contents, want string }{
		"by the address":      {"/voice/file_3.oga", "application/octet-stream", "", "bytes", "audio/ogg"},
		"by the header":       {"/download", "application/octet-stream", `attachment; filename="July report.pdf"`, "bytes", "application/pdf"},
		"by the bytes":        {"/download", "binary/octet-stream", "", opusVoiceNote, "audio/ogg"},
		"what is declared":    {"/photo.png", "image/webp", "", "bytes", "image/webp"},
		"a page is not found": {"/page.html", "application/octet-stream", "", "<html></html>", "application/octet-stream"},
		"nor is a drawing":    {"/logo.svg", "application/octet-stream", "", "<svg></svg>", "application/octet-stream"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.declared)
				if test.disposition != "" {
					w.Header().Set("Content-Disposition", test.disposition)
				}
				_, _ = io.WriteString(w, test.contents)
			}))
			defer server.Close()
			output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), httpNode(map[string]any{
				"method": "GET", "url": server.URL + test.path,
			}), workflow.NodeInput{}, engine.Request{Binaries: binaryStore(t)})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if got := output[0][0].Binary["data"].MediaType; got != test.want {
				t.Errorf("MediaType = %q, want %q", got, test.want)
			}
		})
	}
}

// An agent or a chain sends its model every file that is a picture, and one
// the provider cannot read fails the whole request. So a picture without a type
// is called what its bytes are, and one of a kind providers refuse is passed
// over, as every picture without a type was.
func TestADownloadedPictureReachesTheModelAsWhatItIs(t *testing.T) {
	t.Parallel()

	const jpeg, png, heic = "\xff\xd8\xff\xe0\x00\x10JFIF", "\x89PNG\r\n\x1a\n", "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"
	files := map[string]string{"/a.jpg": jpeg, "/b.jpg": png, "/c.heic": heic, "/d.jpg": heic, "/e.tiff": "II*\x00\x08\x00"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, files[r.URL.Path])
	}))
	defer server.Close()
	store := binaryStore(t)
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{}}
	for path := range files {
		output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), httpNode(map[string]any{
			"method": "GET", "url": server.URL + path,
		}), workflow.NodeInput{}, engine.Request{Binaries: store})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", path, err)
		}
		item.Binary[path] = output[0][0].Binary["data"]
	}

	body := runVisionChain(t, map[string]any{"promptType": "define", "text": "Describe them"}, item, store)
	_, sent := imageParts(t, promptContents(t, body)[0])
	want := []string{
		"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte(jpeg)),
		"data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png)),
	}
	if !slices.Equal(sent, want) {
		t.Errorf("the model got %q, want the JPEG and the PNG", sent)
	}

	// A type somebody declared is theirs to choose: some providers do read it.
	declared, err := store.Put("c.heic", "image/heic", strings.NewReader(heic))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	item.Binary = map[string]workflow.BinaryRef{"photo": {ID: declared.ID, FileName: "c.heic", MediaType: "image/heic"}}
	body = runVisionChain(t, map[string]any{"promptType": "define", "text": "Describe it"}, item, store)
	if _, sent := imageParts(t, promptContents(t, body)[0]); len(sent) != 1 || !strings.HasPrefix(sent[0], "data:image/heic;") {
		t.Errorf("the model got %q, want the declared picture", sent)
	}
}

// Gmail and Google Drive pass on a type the sender or uploader never set.
func TestGoogleFilesWithoutATypeGetOne(t *testing.T) {
	message := strings.Replace(gmailFullMessage("m2"), `"mimeType":"application/pdf","filename":"invoice.pdf"`, `"mimeType":"application/octet-stream","filename":"note.m4a"`, 1)
	fake := newFakeGmail(t, map[string]string{
		"GET /users/me/messages/m2":                   message,
		"GET /users/me/messages/m2/attachments/att-1": `{"data":"` + base64.RawURLEncoding.EncodeToString([]byte("sound")) + `"}`,
	})
	request := secretRequest(fake.server, nodes.GmailCredentialType)
	request.Binaries = binaryStore(t)
	request.Input = workflow.Item{JSON: map[string]any{"id": "m2"}}
	output, err := nodes.NewGmailTriggerExecutor(allowing(fake.server)).Execute(context.Background(), workflow.IRNode{
		ID: "gmail", Name: "Gmail Trigger", Type: nodes.GmailTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"options": map[string]any{"downloadAttachments": true}},
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
	}, workflow.NodeInput{}, request)
	if err != nil {
		t.Fatalf("Gmail: Execute() error = %v", err)
	}
	if got := output[0][0].Binary["attachment_0"]; got.MediaType != "audio/mp4" {
		t.Errorf("the attachment is %+v, want audio/mp4 from its name", got)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("alt") == "media" {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, opusVoiceNote)
			return
		}
		_, _ = io.WriteString(w, `{"id":"file-1","name":"voice","mimeType":"application/octet-stream"}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	output, err = nodes.NewGoogleDriveExecutor(allowing(server)).Execute(context.Background(), workflow.IRNode{
		ID: "drive", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"operation": "download", "fileId": "file-1"},
		Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{
		Credentials: googleCreds{typ: nodes.GoogleDriveCredentialType, host: httptestHost(server.URL)}, Binaries: binaryStore(t),
	})
	if err != nil {
		t.Fatalf("Drive: Execute() error = %v", err)
	}
	if got := output[0][0].Binary["data"]; got.MediaType != "audio/ogg" {
		t.Errorf("the download is %+v, want audio/ogg from its bytes", got)
	}
}

// Every other step that makes a file of what came without a type. A log of JSON
// lines is in no machine's own list of types, so the test holds on a machine
// that has one too.
func TestEveryStepTellsAnUntypedFilesType(t *testing.T) {
	t.Parallel()

	const lines, want = "log.ndjson", "application/x-ndjson"
	contents := []byte("{\"n\":1}\n{\"n\":2}\n")
	unpacked := func(t *testing.T, name string, archive []byte) workflow.BinaryRef {
		store := binaryStore(t)
		return runCompression(t, store, map[string]any{"operation": "decompress"},
			workflow.Item{Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, name, "application/octet-stream", archive)}})[0].Binary["file_0"]
	}
	for name, test := range map[string]struct {
		make func(t *testing.T) workflow.BinaryRef
		want string
	}{
		"Convert to File": {func(t *testing.T) workflow.BinaryRef {
			return runConvert(t, binaryStore(t), map[string]any{"operation": "toBinary", "sourceProperty": "b64", "options": map[string]any{"fileName": "note.m4a"}},
				workflow.Item{JSON: map[string]any{"b64": base64.StdEncoding.EncodeToString([]byte("\x00\x01"))}})[0].Binary["data"]
		}, "audio/mp4"},
		"Compression, a ZIP archive": {func(t *testing.T) workflow.BinaryRef {
			return unpacked(t, "in.zip", zipOf(t, map[string]string{lines: string(contents)}, lines))
		}, want},
		"Compression, a gzip file": {func(t *testing.T) workflow.BinaryRef {
			var packed bytes.Buffer
			writer := gzip.NewWriter(&packed)
			_, _ = writer.Write(contents)
			_ = writer.Close()
			return unpacked(t, lines+".gz", packed.Bytes())
		}, want},
		"Code": {func(t *testing.T) workflow.BinaryRef {
			output, err := runCode(t, jsExecutor(t, nodes.JSCodeExecutorID),
				"return [{ json: {}, binary: { data: await this.helpers.prepareBinaryData(Buffer.from('{}'), '"+lines+"') } }]", nil, engine.Request{Binaries: binaryStore(t)})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			return output[0][0].Binary["data"]
		}, want},
		"Microsoft Outlook": {func(t *testing.T) workflow.BinaryRef {
			listed := outlookAttachmentGraph(map[string]string{"a1": string(contents)})
			fake := newFakeGraph(t, func(call outlookCall, root string) (int, any) {
				if strings.HasSuffix(call.Path, "/attachments") {
					return http.StatusOK, map[string]any{"value": []any{map[string]any{
						"@odata.type": "#microsoft.graph.fileAttachment", "id": "a1", "name": lines, "contentType": "application/octet-stream",
					}}}
				}
				return listed(call, root)
			})
			output, err := fake.run(t, map[string]any{
				"resource": "message", "operation": "get", "messageId": "m1", "options": map[string]any{"downloadAttachments": true},
			}, nil, engine.Request{Binaries: binaryStore(t)})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			return output[0][0].Binary["attachment_0"]
		}, want},
		"APITemplate.io": {func(t *testing.T) workflow.BinaryRef {
			output, _, err := runAPITemplate(t, newFakeAPITemplate(t, apiTemplateCreated), map[string]any{
				"imageTemplateId": "untyped-banner", "download": true,
			}, apiTemplateRun{binaries: binaryStore(t)})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			return output[0][0].Binary["data"]
		}, "image/png"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := test.make(t); got.MediaType != test.want {
				t.Errorf("the file is %+v, want the type %s", got, test.want)
			}
		})
	}
}

// Meta's answer for a voice note that names no type: the file is told by its
// bytes, and named by what it is.
func TestWhatsAppTellsAnUntypedFilesType(t *testing.T) {
	t.Parallel()

	var stub *metaStub
	stub = newMetaStub(t, func(w http.ResponseWriter, request metaRequest) {
		if strings.HasPrefix(request.Path, "/file") {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, opusVoiceNote)
			return
		}
		writeJSON(w, http.StatusOK, `{"url":"`+stub.URL+`/file","id":"9"}`)
	})
	run := newMetaRun(t, stub)
	item, err := run.execute(t, stub.executor(t).FetchMediaFrom("http", strings.TrimPrefix(stub.URL, "http://")), map[string]any{
		"resource": "media", "operation": "mediaDownload", "mediaGetId": "9",
	}, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	reference := item.Binary["data"]
	if reference.MediaType != "audio/ogg" || reference.FileName != "whatsapp-9.ogg" || string(run.read(t, reference)) != opusVoiceNote {
		t.Errorf("stored as %+v, want the whole voice note as audio/ogg", reference)
	}
}

// A voice note the Telegram Trigger downloads goes straight into Transcribe.
// Telegram names no type, and the provider reads the format from the name, where
// it knows .ogg better than Telegram's .oga.
func TestATelegramVoiceNoteCanBeTranscribed(t *testing.T) {
	t.Parallel()

	const wantName = "file_3.ogg"
	for _, remotePath := range []string{"voice/file_3.oga", "voice/file_3"} {
		t.Run(remotePath, func(t *testing.T) {
			t.Parallel()
			policy, telegram := telegramAPI(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/getFile") {
					_, _ = io.WriteString(w, `{"ok":true,"result":{"file_path":"`+remotePath+`"}}`)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = io.WriteString(w, opusVoiceNote)
			})
			store := binary.For(must(binary.NewFileStore(t.TempDir(), 1<<20)), "tenant-a", "exec-1")
			executors := engine.NewRegistry()
			if err := nodes.RegisterExecutors(executors, policy, sqlGuard(), nil, nil, nil); err != nil {
				t.Fatalf("RegisterExecutors() error = %v", err)
			}
			executor, _ := executors.Lookup(nodes.TelegramTriggerExecutorID)
			received, err := executor.Execute(context.Background(), telegramIR(t, map[string]any{
				"path": "bot", "additionalFields": map[string]any{"download": true},
			}), workflow.NodeInput{}, engine.Request{
				Input:    workflow.Item{JSON: map[string]any{"message": map[string]any{"voice": map[string]any{"file_id": "f1"}}}},
				Binaries: store, Credentials: telegramCredential{baseURL: telegram.URL},
			})
			if err != nil {
				t.Fatalf("Telegram Trigger: Execute() error = %v", err)
			}

			var sent, sentName string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				file, header, err := r.FormFile("file")
				if err != nil {
					t.Errorf("the provider got no file: %v", err)
					return
				}
				contents, _ := io.ReadAll(file)
				sent, sentName = string(contents), header.Filename
				_, _ = io.WriteString(w, `{"text":"beli susu besok"}`)
			}))
			defer provider.Close()
			output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
				"modelId": modelLocator("whisper-1"), "baseUrl": provider.URL, "resource": "audio", "operation": "transcribe",
			}, workflow.NodeInput{"main": received[0]}, engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
			if err != nil {
				t.Fatalf("Transcribe: Execute() error = %v", err)
			}
			if output[0][0].JSON["text"] != "beli susu besok" || sent != opusVoiceNote || sentName != wantName {
				t.Errorf("text = %v from %q named %q, want the note named %s", output[0][0].JSON["text"], sent, sentName, wantName)
			}
		})
	}
}

// The provider reads a recording's format from its name, so one without an
// extension is named by its type, whichever of a type's spellings it has.
func TestTranscribeNamesARecordingByItsType(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, mediaType, want string }{
		{"", "audio/wav", "audio.wav"},
		{"", "audio/wave", "audio.wav"},
		{"", "audio/x-wav", "audio.wav"},
		{"", "audio/aiff", "audio.aiff"},
		{"", "audio/flac", "audio.flac"},
		{"", "audio/ogg; codecs=opus", "audio.ogg"},
		{"file_3", "audio/mpeg", "file_3.mp3"},
		{"file_3", "audio/unheard-of", "file_3"},
		{"note.OGA", "audio/ogg", "note.ogg"},
		{"note.m4a", "audio/mpeg", "note.m4a"},
	} {
		var sentName string
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, header, err := r.FormFile("file"); err == nil {
				sentName = header.Filename
			}
			_, _ = io.WriteString(w, `{"text":"ok"}`)
		}))
		store := binaryStore(t)
		stored, err := store.Put(test.name, test.mediaType, strings.NewReader("sound"))
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		_, err = runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
			"modelId": modelLocator("whisper-1"), "baseUrl": provider.URL, "resource": "audio", "operation": "transcribe",
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{
			"data": {ID: stored.ID, FileName: test.name, MediaType: test.mediaType},
		}}}}, engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
		provider.Close()
		if err != nil || sentName != test.want {
			t.Errorf("%q of type %s was sent as %q, %v, want %q", test.name, test.mediaType, sentName, err, test.want)
		}
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

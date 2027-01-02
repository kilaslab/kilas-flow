package webhook

import (
	"html"
	"net/http"
	"strings"
)

// The pages KilasFlow draws itself for people outside the dashboard: a form,
// its endings and refusals, an approval, and what a browser sees at an address
// nothing answers. They share one shell, one stylesheet and one set of
// words, so the last screen of a form looks like its first.

// Languages a hosted page speaks. The author's own texts are shown as
// written; only the words this server adds are translated.
const (
	pageEnglish    = "en"
	pageIndonesian = "id"
)

// pageLanguage picks the language of the server's own words from the
// browser's list, first match first, which is the order browsers send it in.
// Anything else reads English.
func pageLanguage(r *http.Request) string {
	if r == nil {
		return pageEnglish
	}
	for _, entry := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(entry), ";")
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		switch primary {
		case "id", "in":
			return pageIndonesian
		case "en":
			return pageEnglish
		}
	}
	return pageEnglish
}

// indonesianPageWords holds the Indonesian for every word a hosted page adds,
// keyed by the English one. The defaults a node stores ("Submit", "Form
// submitted") are among them, so a form whose author kept the default button
// reads as one language.
var indonesianPageWords = map[string]string{
	"Submit":                  "Kirim",
	"Sending…":                "Mengirim…",
	"Choose…":                 "Pilih…",
	"Fill in this field.":     "Isi bagian ini.",
	"Choose at least one.":    "Pilih minimal satu.",
	"Choose one.":             "Pilih salah satu.",
	"Choose a file.":          "Pilih berkas.",
	"required":                "wajib",
	"Please check":            "Periksa dulu",
	"Choose the file again.":  "Pilih berkasnya lagi.",
	"Choose the files again.": "Pilih berkas-berkasnya lagi.",
	"Up to %s.":               "Maksimal %s.",
	"Up to %s for each file.": "Maksimal %s per berkas.",
	"One of the files is larger than this form accepts.":   "Salah satu berkas lebih besar dari yang bisa diterima formulir.",
	"The files took too long to arrive. Please try again.": "Berkasnya terlalu lama sampai. Coba lagi.",
	"The server is busy. Please try again in a moment.":    "Server sedang sibuk. Coba lagi sebentar lagi.",
	"This form cannot take files at the moment.":           "Formulir ini belum bisa menerima berkas.",
	"Nothing has been sent yet. Please check:":             "Belum ada yang terkirim. Periksa dulu:",
	"This form was created with KilasFlow.":                "Formulir ini dibuat dengan KilasFlow.",
	"This message was sent automatically with KilasFlow.":  "Pesan ini dikirim otomatis dengan KilasFlow.",
	"Form submitted":                   "Formulir terkirim",
	"Your response has been recorded.": "Jawaban Anda sudah tersimpan.",
	"Form unavailable":                 "Formulir tidak tersedia",
	"This form is not available. The link may be wrong, or the form was already answered.":        "Formulir ini tidak tersedia. Tautannya mungkin salah, atau formulirnya sudah diisi.",
	"This form is not taking answers at the moment. Yours were not sent. Please try again later.": "Formulir ini sedang tidak menerima isian. Isian Anda belum terkirim. Coba lagi nanti.",
	"This form is not taking answers at the moment. Please try again later.":                      "Formulir ini sedang tidak menerima isian. Coba lagi nanti.",
	"This form was cancelled and can no longer be submitted.":                                     "Formulir ini sudah dibatalkan dan tidak bisa dikirim lagi.",
	"This form has expired and can no longer be submitted.":                                       "Formulir ini sudah kedaluwarsa dan tidak bisa dikirim lagi.",
	"This form could not be opened just now. Please try again in a moment.":                       "Formulir ini belum bisa dibuka. Coba lagi sebentar lagi.",
	"Hosted forms are not available on this instance.":                                            "Server ini tidak menyediakan formulir.",
	"This form cannot be answered from an embedded session.":                                      "Formulir ini tidak bisa diisi dari sini.",
	"A form page answers GET and POST.":                                                           "Halaman formulir hanya menerima GET dan POST.",
	"Submission rejected":                                                                         "Formulir belum terkirim",
	"The submission is larger than this form accepts.":                                            "Isian ini lebih besar dari yang bisa diterima formulir.",
	"The submission could not be read.":                                                           "Isian ini tidak bisa dibaca.",
	"Submission failed":                                                                           "Gagal mengirim",
	"Your answers could not be recorded. Please try again.":                                       "Jawaban Anda belum tersimpan. Coba lagi.",
	"Problem submitting response":                                                                 "Ada masalah setelah formulir dikirim",
	"Your answers were received, but the workflow behind this form did not finish.":               "Jawaban Anda sudah diterima, tetapi proses di balik formulir ini tidak selesai.",
	"One moment": "Tunggu sebentar",
	"Your answers were received and the next step is being prepared. This page continues by itself.": "Jawaban Anda sudah diterima dan langkah berikutnya sedang disiapkan. Halaman ini lanjut sendiri.",
	"Check now":                        "Cek sekarang",
	"Approval required":                "Perlu persetujuan",
	"Approve":                          "Setujui",
	"Disapprove":                       "Tolak",
	"Decline":                          "Tolak",
	"Reject":                           "Tolak",
	"Reason, if you say no (optional)": "Alasan, kalau menolak (opsional)",
	"✅ Approve":                        "✅ Setujui",
	"❌ Decline":                        "❌ Tolak",
	"Got it, thanks":                   "Terima kasih",
	"Already answered":                 "Sudah dijawab",
	"A response to this message has already been recorded.": "Pesan ini sudah pernah dijawab.",
	"No longer waiting": "Tidak menunggu lagi",
	"This message is no longer waiting for a response.": "Pesan ini tidak lagi menunggu jawaban.",
	"Response rejected": "Jawaban belum terkirim",
	"The response is larger than this page accepts.":         "Jawaban ini lebih besar dari yang bisa diterima.",
	"This page does not offer that choice.":                  "Pilihan itu tidak ada di halaman ini.",
	"The response could not be read.":                        "Jawaban ini tidak bisa dibaca.",
	"Response failed":                                        "Gagal mengirim",
	"Your response could not be recorded. Please try again.": "Jawaban Anda belum tersimpan. Coba lagi.",
	"Sign in to chat":                                        "Masuk untuk mengobrol",
	"This chat is open to people signed in to KilasFlow. Sign in and you are brought back to it.": "Chat ini hanya untuk orang yang sudah masuk ke KilasFlow. Masuk dulu, lalu Anda kembali ke sini.",
	"Sign in to KilasFlow":   "Masuk ke KilasFlow",
	"Nothing here right now": "Belum ada apa-apa di sini",
	"No active workflow answers this address. The link may be wrong, or the workflow behind it is switched off.": "Tidak ada otomasi aktif di alamat ini. Tautannya mungkin salah, atau otomasinya sedang dimatikan.",
	"Not available just now":                                "Belum bisa dibuka",
	"This page could not be opened. Try again in a moment.": "Halaman ini belum bisa dibuka. Coba lagi sebentar lagi.",
	"Received":                            "Sudah diterima",
	"Thank you. You can close this page.": "Terima kasih. Halaman ini bisa ditutup.",
	"Already received":                    "Sudah pernah diterima",
	"This link was used before and works only once. There is nothing left to do.": "Tautan ini sudah dipakai dan hanya berlaku sekali. Tidak ada lagi yang perlu dilakukan.",
	"Nothing waits for this link any more.":                                       "Tautan ini sudah tidak ditunggu lagi.",
	"This link does not work":                                                     "Tautan ini tidak berfungsi",
	"It may be incomplete. Copy the whole link and try again.":                    "Mungkin terpotong. Salin seluruh tautannya, lalu coba lagi.",
	"Not a link to open":                                                          "Bukan tautan untuk dibuka",
	"A program uses this address. Opening it here does nothing.":                  "Alamat ini dipakai oleh program. Membukanya di sini tidak berpengaruh apa-apa.",
}

// pageWord is one of the server's own words in the page's language. A text
// that is not ours, such as an author's title, comes back as it is.
func pageWord(language, english string) string {
	if language == pageIndonesian {
		if word, ok := indonesianPageWords[english]; ok {
			return word
		}
	}
	return english
}

// wantsPage reports whether a request asks for a page rather than data, which
// is a browser opening an address or posting a form. Naming text/html is not
// enough: Java's own HTTP client does by default, for a program that reads
// JSON. A browser names XHTML beside it, or says that it is navigating.
func wantsPage(r *http.Request) bool {
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "text/html") &&
		(strings.Contains(accept, "application/xhtml+xml") || strings.EqualFold(r.Header.Get("Sec-Fetch-Mode"), "navigate"))
}

// openPage starts a hosted page: everything up to and including its heading.
// head is extra markup for the document's head, written by this package.
func openPage(builder *strings.Builder, language, title, head string) {
	openPageAs(builder, language, title, title, head)
}

// openPageAs is openPage for a page whose tab says something else than its heading.
func openPageAs(builder *strings.Builder, language, tab, title, head string) {
	builder.WriteString("<!doctype html>\n<html lang=\"" + language + "\">\n<head>\n<meta charset=\"utf-8\">\n")
	builder.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	builder.WriteString("<meta name=\"robots\" content=\"noindex\">\n")
	builder.WriteString(head)
	builder.WriteString("<title>" + html.EscapeString(tab) + "</title>\n")
	builder.WriteString("<style>\n" + pageStyles + "</style>\n</head>\n<body>\n<main>\n")
	builder.WriteString("<h1>" + html.EscapeString(title) + "</h1>\n")
}

// closePage ends a hosted page, with a line under the card when it has one.
func closePage(builder *strings.Builder, attribution string) {
	builder.WriteString("</main>\n")
	if attribution != "" {
		builder.WriteString("<p class=\"attribution\">" + html.EscapeString(attribution) + "</p>\n")
	}
	builder.WriteString("</body>\n</html>\n")
}

// renderMessage builds a page that only tells: a title and one text.
func renderMessage(language, title, message string, attribution bool) []byte {
	line := ""
	if attribution {
		line = "This form was created with KilasFlow."
	}
	return renderMessageWithLine(language, title, message, line)
}

func renderMessageWithLine(language, title, message, line string) []byte {
	var builder strings.Builder
	openPage(&builder, language, pageWord(language, title), "")
	if strings.TrimSpace(message) != "" {
		builder.WriteString("<p class=\"description\">" + html.EscapeString(pageWord(language, message)) + "</p>\n")
	}
	closePage(&builder, pageWord(language, line))
	return []byte(builder.String())
}

// writeMessage answers with renderMessage in the browser's language.
func writeMessage(w http.ResponseWriter, r *http.Request, status int, title, message string, attribution bool) {
	writePage(w, status, renderMessage(pageLanguage(r), title, message, attribution))
}

// writeAnswer is writeMessage for the page a sent message links to, whose
// line names the message rather than a form.
func writeAnswer(w http.ResponseWriter, r *http.Request, status int, title, message string, attribution bool) {
	line := ""
	if attribution {
		line = "This message was sent automatically with KilasFlow."
	}
	writePage(w, status, renderMessageWithLine(pageLanguage(r), title, message, line))
}

// PageNotice is a page that only tells, for addresses outside this package that somebody
// may open in a browser.
type PageNotice struct{ title, message string }

// What a resume URL tells. None of it says anything of the run.
var (
	NoticeReceived        = PageNotice{"Received", "Thank you. You can close this page."}
	NoticeLinkUsed        = PageNotice{"Already received", "This link was used before and works only once. There is nothing left to do."}
	NoticeLinkOver        = PageNotice{"No longer waiting", "Nothing waits for this link any more."}
	NoticeLinkUnknown     = PageNotice{"This link does not work", "It may be incomplete. Copy the whole link and try again."}
	NoticeLinkForPrograms = PageNotice{"Not a link to open", "A program uses this address. Opening it here does nothing."}
	NoticeTryAgain        = PageNotice{"Not available just now", "This page could not be opened. Try again in a moment."}
)

// WriteNotice answers a browser with a page and reports whether it did. A program is for
// the caller to answer.
func WriteNotice(w http.ResponseWriter, r *http.Request, status int, notice PageNotice) bool {
	if !wantsPage(r) {
		return false
	}
	writeMessage(w, r, status, notice.title, notice.message, false)
	return true
}

// pageStyles is inline because the page has to work on a server that serves no
// other asset: a form trigger's route is the only URL it owns. The colours are
// the app's own (web/src/app.css), as plain values.
const pageStyles = `:root {
  color-scheme: light dark;
  --page: #f8f9fb; --card: #ffffff; --field: #ffffff; --text: #14181b; --quiet: #525a61;
  --line: #dde1e5; --field-line: #868f97; --accent: #e3c23b; --accent-hover: #d6b52e; --on-accent: #1f1b0a;
  --focus: #8a6a00; --problem: #b3261e; --problem-back: #fdf1f0;
}
@media (prefers-color-scheme: dark) {
  :root {
    --page: #0d1114; --card: #191e21; --field: #0f1316; --text: #eef0f2; --quiet: #b1b8be;
    --line: #2c3236; --field-line: #6d767d; --accent: #e1c34b; --accent-hover: #edd05d;
    --focus: #e1c34b; --problem: #ff9a90; --problem-back: #2b1716;
  }
}
* { box-sizing: border-box; }
body { margin: 0; min-height: 100vh; padding: 48px 16px; font: 16px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; background: var(--page); color: var(--text); overflow-wrap: anywhere; -webkit-text-size-adjust: 100%; }
main { max-width: 560px; margin: 0 auto; padding: 32px; background: var(--card); border: 1px solid var(--line); border-radius: 12px; }
h1 { margin: 0; font-size: 24px; line-height: 1.25; font-weight: 650; letter-spacing: -0.01em; }
.description, .note { margin: 8px 0 0; color: var(--quiet); white-space: pre-line; }
.question { margin: 12px 0 0; white-space: pre-line; }
form { margin: 0; }
.fields { margin-top: 24px; display: grid; gap: 20px; }
.field { min-width: 0; margin: 0; padding: 0; border: 0; }
.field > label, legend { display: block; margin: 0 0 6px; padding: 0; font-size: 14px; font-weight: 600; line-height: 1.4; }
.mark { color: var(--problem); }
.unseen { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
input, textarea, select { width: 100%; min-height: 42px; padding: 8px 12px; border: 1px solid var(--field-line); border-radius: 8px; font: inherit; background-color: var(--field); color: var(--text); }
input::placeholder, textarea::placeholder { color: var(--quiet); opacity: 0.8; }
textarea { min-height: 112px; resize: vertical; display: block; }
select { appearance: none; padding-right: 36px; text-overflow: ellipsis; background-image: linear-gradient(45deg, transparent 50%, var(--quiet) 50%), linear-gradient(135deg, var(--quiet) 50%, transparent 50%); background-position: right 17px center, right 12px center; background-size: 5px 5px; background-repeat: no-repeat; }
input[type="file"] { padding: 6px; color: var(--quiet); }
input::file-selector-button { margin-right: 12px; padding: 4px 12px; border: 1px solid var(--line); border-radius: 6px; background: var(--page); color: var(--text); font: inherit; font-size: 14px; cursor: pointer; }
.choices { display: grid; gap: 2px; }
.choice { display: flex; gap: 10px; align-items: flex-start; padding: 6px 0; cursor: pointer; }
.choice input { flex: none; width: 20px; height: 20px; min-height: 0; margin: 2px 0 0; padding: 0; accent-color: var(--accent); }
:focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; }
[aria-invalid="true"] { border-color: var(--problem); }
.problem { margin: 6px 0 0; font-size: 14px; color: var(--problem); }
.problems a { color: inherit; font-weight: 600; }
.problems { margin: 20px 0 0; padding: 10px 14px; border-radius: 8px; background: var(--problem-back); color: var(--problem); font-size: 15px; }
button { min-height: 44px; padding: 9px 20px; border: 1px solid transparent; border-radius: 8px; background: var(--accent); color: var(--on-accent); font: inherit; font-weight: 600; cursor: pointer; }
button:hover { background: var(--accent-hover); }
button.quiet { background: transparent; border-color: var(--field-line); color: var(--text); }
button.quiet:hover { background: var(--page); }
button:active { transform: translateY(1px); }
.fields + button { margin-top: 28px; }
.send { display: inline-grid; justify-items: center; align-items: center; }
.send > span { grid-area: 1 / 1; }
.send > span + span { visibility: hidden; }
form:valid .send:focus:not(:focus-visible) > span { visibility: hidden; transition: visibility 0s 0.2s; }
form:valid .send:focus:not(:focus-visible) > span + span { visibility: visible; }
.question + .field { margin-top: 20px; }
.field + .actions { margin-top: 16px; }
.actions { margin-top: 24px; display: flex; flex-wrap: wrap; gap: 12px; }
a { color: var(--focus); font-weight: 600; text-underline-offset: 3px; }
.working { margin-top: 24px; height: 4px; border-radius: 2px; overflow: hidden; background: var(--line); }
.working::before { content: ""; display: block; width: 40%; height: 100%; border-radius: 2px; background: var(--accent); animation: working 1.4s ease-in-out infinite; }
@keyframes working { from { transform: translateX(-100%); } to { transform: translateX(250%); } }
.again { margin: 20px 0 0; font-size: 14px; }
.attribution { max-width: 560px; margin: 16px auto 0; color: var(--quiet); font-size: 13px; text-align: center; }
@media (max-width: 520px) {
  body { padding: 16px 12px 32px; }
  main { padding: 24px 20px; }
  form > button { width: 100%; }
  .actions form { flex: 1 1 0; }
}
@media (prefers-reduced-motion: reduce) { .working::before { animation: none; width: 100%; } }
`

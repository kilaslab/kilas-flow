---
title: Work with files
description: Download, receive, read, make, send and keep files in a workflow, with two complete examples.
---

An item can carry files beside its JSON. Each file sits in a named field, which is
`data` unless you choose another name:

```json
{"json": {"sku": "KB-01"},
 "binary": {"data": {"id": "bin_…", "fileName": "products.csv", "mediaType": "text/csv", "size": 82}}}
```

A node that needs the file asks for that name in a parameter such as *Input binary
field* or *Binary property*.

- **Some nodes drop the file.** Send Email and Data table do, and HTTP Request unless it
  downloads another one. Set, IF and Extract From File keep it. To get it back, add a **Merge** set to **Combine by
  position**, with the node that has the file on input 1 and the other on input 2.
- **An expression reads what a file is called**: `{{ $binary.data.fileName }}`, and in the
  same way `fileExtension`, `mimeType` and `fileSize`, in bytes. Its contents take a node
  such as Extract From File, or a [Code node](/guides/code-javascript/#read-and-make-files).

## Get a file in

| From | How | Field |
| --- | --- | --- |
| A web address | HTTP Request, *Response format* **File**. With **Autodetect**, a CSV, JSON or other text response becomes text. | `data` |
| A request to an [API endpoint](/concepts/api-endpoints/#files) | Nothing to set | the form field's name, or `data` |
| A request to a [webhook](/concepts/webhooks/#files-in-a-request) | Webhook, *Options*, **Receive files** | the form field's name, or `data` |
| A [form](/concepts/webhooks/#form), any page of it | A field of the type **File** | the field's label, `Your_CV` for "Your CV" |
| A [chat](/concepts/chat-trigger/#sending-a-message) | Turn on *Allow file uploads* | `data0`, `data1`, … |
| Telegram | Telegram Trigger, *Download images/files* | `data` |
| Google Drive | *Operation* **Download**. A Google Doc or Sheet comes as a PDF. | `data` |
| Outlook | *Options*, *Download attachments* | `attachment_0`, … |
| Gmail, and its trigger | `"options": {"downloadAttachments": true}` in the workflow's JSON. The editor has no field for it. | `attachment_0`, … |
| The server's disk | Read/Write Files from Disk, once the operator has set [`files.root`](/operate/configuration-reference/#filesroot). A path such as `/in/*.csv` is inside your workspace's own folder. | `data` |

A file that comes without a type, as from Telegram, gets the one its name says, or its
first bytes. A picture is told by its bytes alone, and only a PNG, JPEG, GIF or WebP is:
these are what AI models take. A HEIC or TIFF, a page, an SVG or a script stays
`application/octet-stream`.

### A file in base64

A webhook without **Receive files** puts a file into the JSON, and so does a form's field
of the type **File as base64 text**, which is what *File* was before 0.2.0. It arrives
under the name of its form field, as
`{"fileName": …, "mimeType": …, "fileSize": …, "data": "<base64>"}`. Turn it into a file
with **Convert to File**:

| Field | Value, for a form field `CV` |
| --- | --- |
| Operation | Move Base64 string to file |
| Source property | `CV.data` (after a webhook, `body.CV.data`) |
| Options, File name | `{{ $json.CV.fileName }}` |
| Options, MIME type | `{{ $json.CV.mimeType }}` |

## Read a file

**Extract From File** turns a file into data:

- **CSV, XLSX and ODS** give one item for each row. The first row names the fields, and
  every value is text. *RAW data* keeps a workbook's numbers as numbers. Only the first
  sheet is read. A second column called `phone` is `phone_1`. A date in a workbook is text such as `2026-02-01`, or `2026-02-01T13:45:00` with
  a time. With *RAW data* it is its serial number, `46054`, and
  `{{ Number($json.date).toDateTime('excel').toUTC().toISODate() }}` makes it a date. A CSV file that is not UTF-8 is read as Windows-1252, Excel's plain CSV.
  Semicolons or tabs between the columns are found by themselves where the first row has no
  comma. *Delimiter* sets another character.
- **PDF, Word, text and JSON** go into one field, *Destination key*. A scanned PDF has no text
  to extract. A Word document gives its paragraphs, lists, tables (a tab between the cells) and
  footnotes, without headers, footers, comments and what a tracked change deleted. A
  checkbox is `☐`, or `☑` or `☒` when ticked, and a symbol it does not know is `□`. Save an old
  `.doc` as `.docx` first, and so a file that another program made by embedding HTML.

## Make a file

| Node | What it makes |
| --- | --- |
| **Convert to File** | CSV or XLSX with a row for each item, JSON, or a text file from one field. Columns come out in alphabetical order. Under *Options*, **Columns** names the ones that come first, in your order, and **Only these columns** leaves out the rest. |
| **HTML** | A page in the field `html`, or a table in the field `table`. **Convert to File**, *Convert to text file*, makes a file of it. |
| **Compression** | One ZIP of several fields, named with commas. It also unpacks a ZIP into `file_0`, `file_1` and so on. |
| **Edit Image** | A picture resized, cropped or with text on it, or a blank one. |
| **[Execute Command](/guides/execute-command/)** | What a program on your own server makes, such as FFmpeg, on files on its disk. |

## Send a file

| To | How |
| --- | --- |
| An API that takes the bytes | HTTP Request, *Body type* **Binary file** |
| An API that takes a form upload | *Body type* **Multipart form-data**, with a part of *Type* **File from binary data** |
| Whoever called the webhook | Respond to Webhook, *Respond with* **Binary file**. It is sent as a download. |
| A mail | Send Email, *Options*, *Attachments (file)*: the field names, separated by commas |
| Telegram | `sendDocument` or `sendPhoto`, with the field in *Binary property* and *File* left empty |
| Google Drive | *Operation* **Upload** |

Google Drive's **Download** makes a PDF of a Google document. For a CSV or an Excel file of a
Google Sheet, add the option *Google file conversion*.

## Keep a file

A run's files go when the run is deleted. To keep one, send it to Drive or the disk, or
put it in a [file column](/guides/data-tables/#file-columns) of a data table.

The Data table node can't write a file column, so use an HTTP Request with *Method*
`PUT`, *Body type* **Binary file** and an API key as Bearer Auth. The address is
`https://<your server>/api/v1/datastores/<table>/rows/<row>/files/<column>?name=invoice.pdf`.
If your server has a private address, list it in
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints)
first.

## Example: a CSV into a data table

The file has the columns `sku`, `name`, `price` and `stock`. Make a [data
table](/guides/data-tables/#make-a-table) `products` with the same columns: `sku` and
`name` as `string`, `price` as `decimal`, `stock` as `integer`.

1. **Manual Trigger**, or a Schedule.
2. **HTTP Request**: *URL* the file's address, *Response format* **File**.
3. **Extract From File**: *Operation* **Extract from CSV**.
4. **Data table**: *Operation* **Upsert**, *Data table* `products`, *Columns* automatic,
   and the condition `sku` equals `{{ $json.sku }}`. It turns the text `12` into a number for
   `stock`.

Run it twice: the second run changes the rows and adds none.

## Example: a data table as an Excel download

1. **Webhook**: *HTTP method* `GET`, *Respond* **Using a Respond to Webhook node**.
2. **Data table**: *Operation* **Get**, *Data table* `products`, *Return all* on.
3. **Set**: *Input fields to include* **No input fields**, then `sku` and `name` as
   String, `price` and `stock` as Number, each from its field, such as
   `{{ $json.price }}`. This leaves out `id` and the dates.
4. **Convert to File**: *Operation* **Convert to XLSX**, *Options*, *File name*
   `products.xlsx` and *Columns* `sku, name, price, stock`.
5. **Respond to Webhook**: *Respond with* **Binary file**.

Activate it and open the webhook's address in a browser.

## See the files of a run

Open the run and select a node. **Attachments** lists its files with a **Download**
button, and **View** for pictures, PDF, text, CSV and JSON. Over the API, use
`GET /api/v1/executions/{id}/binary/{binaryId}` with the `id` from the item. In the
[CLI](/reference/cli/) it is `kilasflow exec binary`.

![The attachments of a run: 1, View. 2, Download](../../../assets/guides/run-files-light.webp)

## Limits

A larger file fails the node. A webhook or an API endpoint answers it with `413`.

| What | Default | Setting |
| --- | --- | --- |
| One stored file | 16 MiB | [`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes) |
| One download by HTTP Request | 8 MiB | [`outbound.max_response_bytes`](/operate/configuration-reference/#outboundmax_response_bytes) |
| One request with files to an API endpoint, a form with a **File** field, or a webhook with **Receive files** | 32 MiB | [`webhook.max_upload_bytes`](/operate/configuration-reference/#webhookmax_upload_bytes) |
| Any other request to a webhook or a form | 1 MiB | [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes) |
| One file read by Extract From File | 32 MiB | fixed |
| The text of one PDF | about 100 MiB | fixed |
| One attachment of Send Email | 10 MiB | fixed |

Runs and their files are kept until you delete them or set
[`execution.retention`](/operate/configuration-reference/#executionretention). Files in
a data table stay. A workflow can also [keep no
runs](/concepts/execution-model/#which-runs-are-kept) that succeed.

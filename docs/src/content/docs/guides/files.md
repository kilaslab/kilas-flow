---
title: Work with files
description: Download, receive, read, make, send and keep files in a workflow. With two complete examples, a CSV into a data table and a data table out as an Excel file.
---

A file travels with an item, beside its JSON. It sits in a named field, `data`
unless you choose another name, and an item can carry several:

```json
{"json": {"sku": "KB-01"},
 "binary": {"data": {"id": "bin_…", "fileName": "products.csv", "mediaType": "text/csv", "size": 82}}}
```

The item holds only the name, type and size. The bytes are in the server's file
store, and a node that needs them asks for the field by name, in a parameter such
as *Input binary field* or *Binary property*.

- **Some nodes pass the file on, some don't.** Set, IF and Extract From File keep
  it. HTTP Request, Send Email and Data table put out items of their own without
  it. To have it again after such a node, add a **Merge** set to **Combine by
  Position**, with the node that has the file on input 1 and the other on
  input 2.
- **Expressions can't read a file's name or type.** Read them in a
  [Code node](/guides/code-javascript/):
  `item.json.name = item.binary.data.fileName`. There the type is `mimeType` and
  the size `fileSize`. The same node reads the bytes and makes files of its own.

## Get a file in

| From | How | Field |
| --- | --- | --- |
| A web address | HTTP Request, *Response format* **File**. With **Autodetect**, a CSV, JSON or other text response becomes text in the item instead of a file. | `data` |
| A request to an [API endpoint](/concepts/api-endpoints/#files) | Nothing to set. Send it as a form field, `curl -F photo=@front.jpg`, or as the whole body. | the form field's name, or `data` |
| A request to a [webhook](/concepts/webhooks/#files-in-a-request) | Webhook, *Options*, **Receive Files** | the form field's name, or `data` |
| A [form](/concepts/webhooks/#form) | The file is inside the JSON, in base64: see below | none yet |
| A [chat](/concepts/chat-trigger/#sending-a-message) | Turn on *Allow file uploads* | `data0`, `data1`, … |
| Telegram | Telegram Trigger, *Download Images/Files* | `data` |
| Google Drive | *Operation* **Download**. A Google Doc or Sheet comes as a PDF. | `data` |
| Outlook | *Options*, *Download Attachments* | `attachment_0`, … |
| Gmail, and its trigger | `"options": {"downloadAttachments": true}` in the workflow's JSON. The editor has no field for it. | `attachment_0`, … |
| The server's disk | Read/Write Files from Disk, once the operator has set [`files.root`](/operate/configuration-reference/#filesroot). A path such as `/in/*.csv` is inside your workspace's own folder there. | `data` |

A file sent to a form, or to a webhook without *Receive Files*, arrives as
`{"fileName": …, "mimeType": …, "fileSize": …, "data": "<base64>"}` under the name
of its form field. Make a file of it with **Convert to File**:

| Field | Value, for a form field `CV` |
| --- | --- |
| Operation | Move Base64 String to File |
| Source Property | `CV.data` (after a webhook, `body.CV.data`) |
| Options, File Name | `{{ $json.CV.fileName }}` |
| Options, MIME Type | `{{ $json.CV.mimeType }}` |

## Read it

**Extract From File** turns a file into data. CSV, XLSX and ODS give one item for
each row, with the first row as field names and every value as text. *RAW data*
keeps the numbers of a workbook as numbers. A workbook is read from its first
sheet. PDF, text and JSON files go into one field, *Destination key*. A scanned
PDF has no text to extract.

## Make one

- **Convert to File**: CSV or XLSX with a row for each item, JSON, or a text file
  from one field. The columns come out in alphabetical order.
- **HTML** writes a page into the field `html`, or a table into the field `table`.
  Convert to File, *Convert to Text File*, makes a file of it.
- **Compression** packs several fields, named with commas, into one ZIP, and
  unpacks a ZIP into `file_0`, `file_1` and so on.
- **Edit Image** resizes, crops, writes text on a picture, or makes a blank one.
- **Execute Command** runs a program on your own server, such as FFmpeg for a
  video, on files of the server's disk. Its [guide](/guides/execute-command/) says
  who has it.

## Send it on

| To | How |
| --- | --- |
| An API that takes the bytes | HTTP Request, *Body type* **Binary file** |
| An API that takes a form upload | *Body type* **Multipart form-data**, with a part of *Type* **File from binary data** |
| Whoever called the webhook | Respond to Webhook, *Respond with* **Binary file**. It is sent as a download. |
| A mail | Send Email, *Options*, *Attachments (File)*: the field names, separated by commas |
| Telegram | `sendDocument` or `sendPhoto`, with the field in *Binary Property* and *File* left empty |
| Google Drive | *Operation* **Upload** |

## Keep it

A run's files go when the run is deleted. To keep one, send it to Drive or to the
disk, or put it in a [file column](/guides/data-tables/#file-columns) of a data
table. The Data table node can't write a file column, but the API can: an HTTP
Request with *Method* `PUT`, *Body type* **Binary file**, an API key as Bearer
Auth, and the address
`https://<your server>/api/v1/datastores/<table>/rows/<row>/files/<column>?name=invoice.pdf`.
A server on a private address has to be listed in
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints)
first.

## Example: a CSV from a web address into a data table

The file has the columns `sku`, `name`, `price` and `stock`. Make a [data
table](/guides/data-tables/#make-a-table) `products` with the same columns: `sku`
and `name` as `string`, `price` as `decimal`, `stock` as `integer`.

1. **Manual Trigger**, or a Schedule.
2. **HTTP Request**: *URL* the file's address, *Response format* **File**.
3. **Extract From File**: *Operation* **Extract From CSV**.
4. **Set**: *Input Fields to Include* **All Input Fields**, and one field, `stock`,
   of type Number, `{{ $json.stock }}`. An `integer` column refuses text. A
   `decimal` column takes it.
5. **Data table**: *Operation* **Upsert**, *Data table* `products`, *Columns*
   automatic, and the condition `sku` equals `{{ $json.sku }}`.

Run it twice: the second run changes the rows and adds none.

## Example: a data table as an Excel download

1. **Webhook**: *HTTP method* `GET`, *Respond* **Using a Respond to Webhook node**.
2. **Data table**: *Operation* **Get**, *Data table* `products`, *Return All* on.
3. **Set**: *Input Fields to Include* **No Input Fields**, then `sku` and `name` as
   String, `price` and `stock` as Number, each from its field, such as
   `{{ $json.price }}`. This leaves out `id` and the dates.
4. **Convert to File**: *Operation* **Convert to XLSX**, *Options*, *File Name*
   `products.xlsx`.
5. **Respond to Webhook**: *Respond with* **Binary file**.

Activate it and open the webhook's address in a browser: it downloads `products.xlsx`.

## See the files of a run

Open the run and select a node. **Attachments** lists its files, each with
**Download**, and pictures, PDF, text, CSV and JSON also with **View**. Over the API it is
`GET /api/v1/executions/{id}/binary/{binaryId}`, with the `id` from the item, and
in the [CLI](/reference/cli/) `kilasflow exec binary`.

## Limits and cleaning up

| What | Default | Setting |
| --- | --- | --- |
| One stored file | 16 MiB | [`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes) |
| One download by HTTP Request | 8 MiB | [`outbound.max_response_bytes`](/operate/configuration-reference/#outboundmax_response_bytes) |
| One request with files to an API endpoint, or to a webhook with *Receive Files* | 32 MiB | [`webhook.max_upload_bytes`](/operate/configuration-reference/#webhookmax_upload_bytes) |
| Any other request, and a form | 1 MiB | [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes) |
| One attachment of Send Email | 10 MiB | fixed |

A larger file fails the node, or gets `413` at an endpoint or a webhook.

Runs and their files are kept until you delete them or set
[`execution.retention`](/operate/configuration-reference/#executionretention).
Files in a data table stay. A workflow can also [keep no
runs](/concepts/execution-model/#which-runs-are-kept) that succeed.

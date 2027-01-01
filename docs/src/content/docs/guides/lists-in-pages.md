---
title: Lists that come in pages
description: Get every page of a long list with one HTTP Request, and slow down for a service that limits its callers.
---

Many services give a long list in pages of 50 or 100. Set **More pages** on the
[HTTP Request](/reference/nodes/http-request/) node, and it asks for one page after the other.
Its output has the items of all of them, in order. Each input item gets its own pages.

## Ask by page number

For a service that takes `?page=1`, `?page=2` and so on:

| Field | Value |
| --- | --- |
| More pages | Change a parameter in each request |
| Parameters of each page | Query, `page`, `{{ $pageCount + 1 }}` |
| Last page | When the answer is empty |

`$pageCount` is how many pages have come, so it is 0 in the first request. For an offset with
100 rows to a page, write `{{ $pageCount * 100 }}`.

## Ask with a cursor

Some answers have a cursor for the next page, such as
`{"results": […], "next_cursor": "abc", "has_more": true}`:

| Field | Value |
| --- | --- |
| More pages | Change a parameter in each request |
| Parameters of each page | Body or Query, `start_cursor`, `{{ $response.body.next_cursor }}` |
| Last page | When an expression is true |
| Done when this is true | `{{ !$response.body.has_more }}` |

There is no answer before the first request, so the first one goes out without the cursor.

## Follow the address of the next page

| Field | Value |
| --- | --- |
| More pages | The answer has the address of the next page |
| Address of the next page | `{{ $response.body.next }}` |

The step ends when the expression gives nothing. For an address in a `Link` header, write:

```
{{ $response.headers.link?.match(/<([^>]+)>; rel="next"/)?.[1] }}
```

A credential stays with the host of the first page. If the next page is on another host, the step
fails. To send the credential there too, add both hosts to its
**Allowed hosts**.

What you typed into the step stays there as well. Of its headers, another host gets only `Accept`,
`Accept-Charset`, `Accept-Encoding`, `Accept-Language`, `Cache-Control`, `Content-Type`, `Pragma` and
`User-Agent`. Put a key that it needs too into a credential. The step fails if it has a body, or
query parameters that the new address does not have. The same goes for a next page at `http` after
one at `https`.

## What the settings can read

| Name | What it reads |
| --- | --- |
| `$response.body`, `$response.headers`, `$response.statusCode` | The last answer. Header names are in lower case. |
| `$request.url`, `$request.qs`, `$request.headers`, `$request.body` | The last request, without what a credential added |
| `$pageCount` | How many pages have come |

`$json` and the [other names](/concepts/expressions/#what-you-can-read) work too. Outside these
settings, the three names are an error.

## When it stops

- **The answer is empty**: it has no body, or an empty list or object. An error is never an empty
  answer. An answer such as
  `{"results": []}` is not empty. Use the expression `{{ $response.body.results.length === 0 }}`.
- **A status code**: one you list, such as `404`, ends the pages and does not fail the step.
- **Maximum pages**: 100 unless you change it. The step stops there without an error, also when
  there are more. With 0 it gets all of them, and fails after 1,000.
- **The same answer five times in a row** fails the step. The service may not know the parameter.
- **A page that fails** fails the step, and the pages before it are lost. With *Never fail on HTTP
  error status*, the error becomes the last item.
- **A redirect** fails the step too, unless it follows redirects. With *Never fail on HTTP error
  status* or *Include response headers and status*, it becomes the last item.

A page that is a file gives one item with its file. A parameter in the body needs a JSON, form or
multipart body.

## Slow down

- **Pause between pages (ms)** waits before each next page.
- **Items per batch** and **Pause between batches (ms)** are for many input items. With 10 and
  1,000, the step sends ten requests, waits a second, and sends the next ten.

A run that waits leaves its place to others. The wait still counts for the
[time limit of a run](/operate/configuration-reference/#executiondefault_timeout).

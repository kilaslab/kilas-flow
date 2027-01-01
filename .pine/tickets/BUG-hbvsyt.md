---
id: BUG-hbvsyt
title: Generated CRUD body schema ignores required data table columns
status: testing
priority: medium
created: "2027-01-01T07:38:06Z"
updated: "2027-01-01T07:42:00Z"
---

# Description

`endpointcrud.bodySchema` made every column nullable and none required, so a
REST API made from a data table let a body through that the table refuses.
Required columns (#160) and the generator (#195) landed the same day and the
generator never read `ColumnDef.Required`.

# Steps to Reproduce

1. Data table `products` with `sku` required, no default.
2. Make the REST API from the table, switch it on.
3. `POST /v1/products` with `{"qty":1}` or `{"sku":null}`.

# Expected

`400 invalid_request` with an error at `body.sku`, no run.

# Actual

The run starts, the Insert step fails with `RequiredValueError`, and the caller
gets `409` "another row already holds one of these values in a unique column,
or a value does not fit its column".

# Acceptance Criteria
- [x] POST lists required columns without a default in `required`
- [x] POST and PATCH refuse `null` for a required column (JSON column too)
- [x] A required column with a default may be left out of a create
- [x] PATCH still needs no particular field
- [x] `TestTheGeneratedAPIRefusesAnEmptyRequiredColumn` fails before, passes after
- [x] Draft from the local server's `products` table shows `required: ["sku"]`
- [ ] Not run: a live request against a switched-on generated workflow

# Related Files
- internal/endpointcrud/endpointcrud.go (`bodySchema`, `notNull`)
- internal/endpointcrud/run_test.go
- docs/src/content/docs/concepts/api-endpoints.md
- CHANGELOG.md

# Attachments

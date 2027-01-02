# Changelog

Notable changes to KilasFlow are recorded here. The format is [Keep a
Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## How this file is kept

- **Releases.** The first release is `v0.1.0` (the image
  `ghcr.io/kilaslab/kilasflow:v0.1.0`) with `sdk-v0.1.0` (`@kilaslab/flow-sdk`
  0.1.0 on npm), cut on 2026-12-07; `[0.1.0]` holds everything before it.
  `[0.2.0]` is `v0.2.0` with `sdk-v0.2.0` and the first `flow-react-v0.2.0`,
  `flow-vue-v0.2.0` and `flow-svelte-v0.2.0` (`@kilaslab/flow-react`,
  `@kilaslab/flow-vue` and `@kilaslab/flow-svelte` 0.2.0).
- A heading's date is the day its entries were written up. The version can be
  installed once its tag is on the
  [tags page](https://github.com/kilaslab/kilas-flow/tags).
- A change a user can observe gets its entry under `[Unreleased]` in the pull
  request that makes it, under one of `Added`, `Changed`, `Deprecated`,
  `Removed`, `Fixed` or `Security`.
- Cutting a release moves `[Unreleased]`'s entries under the new version's own
  heading. Five tag namespaces exist and each publishes exactly one artefact:
  `vX.Y.Z` publishes the container image, `sdk-vX.Y.Z` publishes
  `@kilaslab/flow-sdk`, and `flow-react-vX.Y.Z`, `flow-vue-vX.Y.Z` and
  `flow-svelte-vX.Y.Z` publish `@kilaslab/flow-react`, `@kilaslab/flow-vue`
  and `@kilaslab/flow-svelte`. What each one does is in
  `.github/workflows/release.yml`; the steps are under "Releasing" in
  [`CONTRIBUTING.md`](CONTRIBUTING.md).
- The SDK and the three wrappers keep their own histories in
  [`sdk/CHANGELOG.md`](sdk/CHANGELOG.md), `sdk-react/CHANGELOG.md`,
  `sdk-vue/CHANGELOG.md` and `sdk-svelte/CHANGELOG.md`, and the chat widget
  in `sdk-chat/CHANGELOG.md`; this file is the product.

## [Unreleased]

### Added

- `codingagent.subscription_unconfined` lets the Coding Agent use your own Claude,
  ChatGPT or GitHub Copilot subscription on a Mac or on Windows, whose kernels cannot
  confine an agent, with `codingagent.confine` off. It is for a laptop that is yours
  alone; the server warns at every start while it is on.
- `endpoints.public_url` gives the API your workflows serve a host of its own, such as
  `https://api.example.com/v1/products`, with no `/endpoints/<handle>` in front. It serves the
  server's own workspace, answers the API only, and the old address keeps working. `make
  dev` serves it at `http://api.localhost:8080`.
- Each workspace can serve its API at a domain of its own, such as
  `https://api.acme.com/v1/products`: **Use your domain** on the API page,
  `kilasflow endpoint host set`, or `PUT /api/v1/endpoints/host`. The domain answers that
  workspace's API only, and no other workspace can take it.
- The API page shows the base URL, copies each route's URL, and opens the workspace's API
  reference, which no longer needs public docs to be on.
- `make dev` regenerates the web API client when a Go change alters the API.

### Fixed

- **Changed:** in a number condition an empty text, as a blank cell or form field gives, and an
  empty list count as empty. They counted as 0, so *is empty* was false for them and *is equal to
  0* true. If, Filter, Switch and Model Selector steps saved with 0.1.0 go on as they did. Strict
  conditions no longer fail on one.
- Conditions imported from n8n compare as in the version they were written for. In the first If,
  Filter and Switch `"5"` is not equal to `5`, before If 2.2 the word "false" counts as true, and
  before If 2.3 an empty text is 0. A Switch rule without conditions takes every item that reaches
  it instead of none, and any of no conditions takes none.
- A Switch exported to n8n no longer takes the word "false" for true there.
- **Changed:** an Hmac in the Crypto step needs a secret: an empty one stops the step, and is refused
  when you save. It was computed with an empty key, which anybody can do. Steps saved with 0.1.0 go on.
- Two memory nodes with names in another script, such as 記憶 and 会話, no longer share one
  conversation when their names are equally long. Nodes saved with 0.1.0 keep their conversations.
- A connection that an n8n export lists twice is imported once, and the import says so. It kept the
  workflow from running.
- The HTTP Request Tool follows redirects unless it is told not to, as n8n's does. It used
  to hand the model the 301 page of an API that had moved.
- The Calculator and Calculator Tool know `abs`, `ceil`, `floor`, `round`, `sqrt`, `exp`,
  `log`, `log10`, `pow`, `min`, `max`, `sin`, `cos` and `tan`, and the tool tells the model
  so. A name it does not know is refused with the list of the ones it does.
- A Structured Output Parser made from an example reads a whole number such as `10000` as
  any number. It used to ask for an integer, so the model dropped the decimal point and
  12500.50 came back as 1250050.
- The Basic LLM Chain fails when the item has no text in its input field, and the error
  names the field. It used to send the system message on its own, and the run succeeded
  with whatever the model made up. A number or an object in the field is sent as text.
- **Changed:** the Text Classifier's default, **Discard the item**, now drops a text that
  fits none of the categories, as n8n's Discard Item does. It used to send that text to
  the closest category. To keep that behaviour, choose **Pick the closest category**.
- An Information Extractor attribute has a **Required** switch. An optional one is `null`
  when the text does not state it, instead of failing the step after three calls. An
  attribute imported from n8n is optional unless it was required there; one added here
  stays required until you switch it off. A **Required** that is not on or off is
  refused with the attribute's number.
- Under **Continue (using regular output)**, an item the If could not check goes to its
  false branch as it came in, and the Filter drops it, as in n8n. Both used to pass an
  error item on, with none of the item's fields, as if the condition had matched.
- A step that ran out of time says which limit ended it and where to raise it: the
  step's own Timeout, the workflow's Timeout, the server's default of two minutes, or
  the most the server allows. It used to say only "context deadline exceeded".
- The Switch refuses settings it would not run: a fallback other than none, extra or
  rule, Send to all matching outputs written as text, n8n's `options` object and n8n's
  expression mode. Such a Switch used to save, then drop every unmatched item.
- When a node continues on failure and runs one item at a time, its error names the
  failing item's place in the whole input. The third item used to be called "item 1".
- The Summarization Chain's each-item mode fails only the item that failed under
  continue on error. One blank item used to fail every item.
- The Summarization Chain fails an item whose Text to summarize is set but resolves to
  nothing, and names the field. It used to send every text field of the item, ids and
  emails included, to the model.
- Sentiment Analysis, the Text Classifier, the Information Extractor, the Q&A Chain and
  the Summarization Chain read `chatInput` only when their text field is left empty. A
  text field set to an expression that resolves to nothing used to fall back to
  `chatInput` without a word. A number or an object in `chatInput` is read as text.
- **Changed:** the AI Agent, Basic LLM Chain, Q&A Chain and Summarization Chain write
  `finishReason` next to the answer, such as `stop`, or `length` for an answer the token
  limit cut off, so a workflow can tell the two apart.
- The Information Extractor, Text Classifier and Sentiment Analysis fail at once when
  the token limit cuts the answer, and name the setting to raise. They used to ask the
  model twice more, with the same limit, and blame the JSON.
- The Workflow Tool refuses a missing required input, and agent tools refuse text for a
  number or true-or-false argument. The model gets the refusal and can correct the call.
  A number or true-or-false sent for a text argument is passed on as text.
- The AI Agent's error for an empty prompt names the expression it read and the item.
- A Structured Output Parser with an empty JSON Schema is refused when the workflow is
  saved, instead of failing every run.
- A `null` in a Structured Output Parser or Code Tool example takes any value. It used
  to force the field to be null, so the model's real answer was refused and replaced.
- Parser, Code Tool and endpoint schemas that use `$ref`, or that no value could match,
  such as a minimum above the maximum, are refused when saved.
- Numbers that settings used to replace without a word are refused when saved: Top K of
  the vector stores, the HTTP Request and Code time limits, text splitter sizes, the
  AI Agent's Maximum iterations (1 to 100), a data table's Limit per input row, and a
  chat model's Maximum number of tokens, Timeout and Max retries. A model request is
  retried at most 10 times.
- An HTTP request that runs past its timeout names the limit and the option that raises
  it.
- **Changed:** the Data table Tool leaves a column the model does not send on update and
  upsert as it was. The model had to fill every column, and wrote `0` or `false` over
  values the user never mentioned.
- The Data table Tool can increment a number column in one atomic step, so two chats that
  change the same stock no longer lose one of the changes.
- A Data table upsert fails an item with no value for its match column. It used to merge
  every such item into one row.
- Re-running a Qdrant or Pinecone insert replaces the documents it wrote when they have
  an id, including a numeric id or one a data loader keeps in the metadata. It used to
  add copies under new ids.
- A workflow exported with a node only KilasFlow has, such as the OpenAI-compatible Chat
  Model, imports back as that node instead of a placeholder.
- An n8n Filter with no conditions imports as one that passes every item, and runs.
- In `make dev`, an endpoint's address on the Vite port answered the app's page instead of
  the endpoint.
- After an AI Agent ran, the canvas marked every attached model, memory and tool as run
  with "1 item", including tools the model never called. The Logs list showed them all
  before the agent. Now only what the agent used is marked. A chat model shows how many
  times it was called, and the logs list those calls under the agent, in order.

- A REST API made from a data table answers `400` naming the field when a create leaves out
  a required column, or any write sends it `null`. It answered `409` with a message about
  unique values. Make the API again from the table to get the new body schemas.
- **A Loop Over Items inside another loop works through every list it gets.** When one
  of its batches did not come back, because an error output led on to the next outer
  item or a step dropped the items, or when it stopped at its *Maximum iterations* and
  continued on error, the next list left by `done` without having been through the
  loop's steps. The run succeeded.
- **Changed:** a Merge gets the items of every branch. When two branches led into one
  step and that step into a Merge, a Compare Datasets or a store with two loaders, only
  the items of the last branch arrived, and the run succeeded. Steps after such a Merge
  now get the items that were missing.
- With several Merges in a row, one could start before the other that brings one of its
  inputs, and ran without those items.
- **Changed:** with *Continue (regular output)*, an item that a step could not check is
  no match. A Switch sent it to the output of its first rule, as an item with only an
  `error`; it goes to the fallback now, or is left out without one. Remove Duplicates
  leaves it out and checks it again in the next run, and a Compare Datasets that failed
  no longer puts an error into *In A only*. A Limit that failed hands on one error item,
  and not one for each item that came.
- Remove Duplicates with a history gives a run its own items back when it starts again
  after a crash, and when you retry it after a failure. They were in the history as soon
  as the step had let them through, so the run dropped them all and succeeded, and no
  later run had them. What another run let through stays dropped, and so does what this
  one let through before a Wait it went on from. History from before the update counts
  for every run, as it did.
- Remove Duplicates with a history on PostgreSQL: runs at the same time with the same values no
  longer end with "deadlock detected".
- Remove Duplicates with a history: one item without a value no longer fails all the
  others when the step continues on error. The message counts items from 1.
- Remove Duplicates, *Value is higher than any previous value*: IDs longer than 2^53,
  such as those of Discord or X, are compared exactly. The next one was dropped as not
  higher, and a number that long was "not a number". Sort puts them in order with
  shorter numbers, and Summarize adds them.
- **Changed:** settings that a step read as others are refused when you publish, with
  the field named: 2.5 in Limit, in Edit Fields' *Duplicate count* and in the batch size
  of Loop Over Items (it was 2), an unknown output type or a branch that is not there in
  Merge, an unknown unit, a date nobody can read or more than 7 days in Wait, and in
  Remove Duplicates a value that is the same for every item, such as `id` in place of
  `{{ $json.id }}`, which let no item through after the first. Workflows that are active
  run on as they did.
- Merge passes on the branch that a text such as "2" names. It passed on input 1.
  *Include unpaired items* can be an expression; it counted as off.
- Execute Sub-workflow with one run per item: a field that fails on the first item fails
  that item only, when the step continues on error. It failed all of them before any
  ran. The message says which item.
- A Switch names its rules as the canvas does, from 1.
- A sub-workflow whose last step is a Loop Over Items returns the items that left by
  `done`, also with nothing connected there. It returned none, and the branch of the
  workflow that called it ended.
- **Changed:** A write whose condition came to nothing now fails: an update, increment
  or delete in a Data table step, an update or delete in Supabase, and a delete in
  PostgreSQL or MySQL, with `{{ $json.email }}` of an item that has none. It changed or
  deleted every row without a value, or with *not equal* every row that has one.
- **Changed:** PostgreSQL and MySQL: Insert or update fails an item with no value in its
  matching column. Each run added the row again, and items with an empty text wrote over
  one another. Update fails for an empty text, where it changed every row with an empty
  text.
- PostgreSQL and MySQL: Update finds its row by a serial `id`. It always failed with
  "the matching column "id" has no value". Insert or update by one updates the row in
  new steps. It added a new row on every run, and a step saved before 0.2.0 still does
  and says so on the run.
- MySQL: Insert or update by columns without a unique index fails in new steps. It added
  every row again on every run. A step saved before 0.2.0 still does and says so on the
  run.
- The editor has a box for the value of a matching column, in Update and Insert or
  update of PostgreSQL, MySQL, Google Sheets and Airtable. There was none, so such a
  step could not find a row unless its columns were mapped automatically.
- An error names the item that it is about, by its place in the step's input and counted
  from 1. Google Sheets and Airtable counted from 0, and Gmail, Google Drive, Slack,
  Notion, Supabase, Telegram and the other app steps, Redis, Send Email, HTTP Request,
  If, Filter, Switch and Edit Fields named none.
- Airtable writes each item to the base and the table that it names. All went to the
  first item's.
- **Changed:** Airtable: Create or Update fails an item with no value in its matching
  column. Airtable merged all of them into the one record without a value. Two items
  with one new value make one record.
- **Changed:** Google Sheets: Append or Update adds one row for two items with the same
  new key. It added two, and later runs updated only the first. The run names the items
  that were added because they have no key, and those that an Update found no row for.
- **Changed:** Microsoft Excel: an append fails an item of which no field has a column.
  It added an empty row. The run names fields without a column, and rows that Raw mode
  leaves out.
- An object or a list that becomes text keeps its `&`, `<` and `>`, in a message, a cell
  of a sheet or a field of Edit Fields. They were written as `\u0026`.
- **Changed:** Date & Time fails for a unit or a part that an expression gives and that
  does not exist, and in steps saved since 0.2.0 for a time zone, unit or format whose
  expression came to nothing. The date stayed as it was, or the time was in UTC.
- A Code step that returns `NaN` or `Infinity` says in the run's console which fields
  are passed on as `null`.
- **Changed:** PostgreSQL and MySQL: *Query batching: Transaction* saves all items or
  none when *On error* is set to continue too. The items around a failed one were saved.
- PostgreSQL and MySQL: *Execute query* says in `rowsAffected` how many rows a write
  changed. It said 0 without a `RETURNING`. Steps saved before 0.2.0 keep the 0 until
  *Results as before 0.2.0* is off.
- A webhook keeps every part of a query or a form, also one with a `;` or a lone `%` in
  it. It was left out without a word, and HTTP Request and credentials that go into the
  query left such a part of the URL out of the request.
- An XML body in another character set than UTF-8 arrives as an object, and keeps the
  text before a child element.
- HTTP Request unpacks the answer when a header copied from a browser asks for a packed
  one (`Accept-Encoding`), and reads text in ISO-8859-1, Windows-1252, Shift JIS and
  UTF-16. The item held unreadable signs.
- **Changed:** with *Include response headers and status*, HTTP Request gives
  `set-cookie` as a list, as n8n does, and joins other headers that were sent several
  times. Only the first was there. Steps saved before 0.2.0 keep that.
- **Changed:** HTTP Request fails an item whose Method or JSON query is an expression
  that finds nothing. It sent a `GET`, or the request without its query, such as a
  `DELETE` of everything. New steps do the same for a JSON or form body and for the
  request timeout.
- HTTP Request keeps every digit of a long number in a form body, such as a chat ID, and
  its error for one of several items says which one failed and that the requests before
  it were sent.
- **Changed:** a Respond to Webhook node fails when its Status code or Redirect to is an
  expression that finds nothing. It answered `200`, or sent the caller to an empty
  address.
- Respond to Webhook: Redirect with the status 200 that the form starts with is a `307`.
  It was a `200`, and the browser stayed on a blank page. A JSON answer whose expression
  finds nothing no longer sends the text left in the hidden Body field, and a fixed JSON
  body with a mistake is refused when saved.
- Webhook, Form and API Endpoint triggers refuse settings that they can only ignore: an
  expression, a response code outside 200 to 599, and an *Only run when* condition with
  an operator that does not exist. The webhook answered `200`, or never ran. Active
  workflows with one go on. A response code written as text and a header written as a
  number work.
- A Form page shows numbers and dates that an expression gives, as its title, a label,
  an option or the last message. They were left out. A long number in a hidden field
  keeps its digits; a phone number came back as `6.28123456789e+11`.
- A Schedule trigger refuses an interval, hour or weekday that is not a whole number in
  range. Every 0 minutes ran every five, and an hour given by an expression was
  midnight. Active schedules keep their times.
- Send Email fails an item whose body comes out empty. It sent the body of the other
  format, which the form no longer shows, such as an old draft. Its error says which of
  several items failed and that the mails before it were sent.
- RSS Read and the RSS Feed Trigger read a feed with an unescaped `&` to its end, and
  fail on one that is cut off. They passed on the entries before that place as if there
  were no more, so the trigger may start runs for entries it could not see before. An
  Atom entry with only a summary has it as `content`, and an entry without a guid and a
  link starts a run.
- A webhook that answers *When the last node finishes* gives that node's items when it
  failed on some of them and is set to continue; a failed one reads `Error in workflow`.
  The caller got the items of the step before it.
- HTTP Request, Respond to Webhook, LinkedIn, Facebook Graph API, GitHub, YouTube and
  Google Drive fail an item when the expression that names its file finds nothing. They
  sent the file under `data`.
- HTTP Request: a `Host` header that names another host than the URL fails a new step,
  which says to put it into the URL. It was left out without a word.
- The AI Agent with a Structured Output Parser fails at once when the token limit cuts
  the answer, and names the setting to raise. It used to ask the model twice more, with
  the same limit, and blame the JSON.
- The AI Agent no longer runs a tool call that the token limit cut off. A call cut
  before its arguments ran the tool with none. The model is told once; cut again, the
  run fails and names the setting, instead of ending as a success with "Agent stopped
  due to max iterations".
- An embeddings request that ran out of time says how many texts it carried and which
  setting to change: **Batch size**, **Timeout**, or the text splitter's **Chunk size**.
  It said only "context deadline exceeded".
- An embeddings node's Timeout, Batch size, Dimensions and Max retries are refused when
  saved if no run can use them. A Timeout of 0 became 60 seconds without a word.
- Postgres Chat Memory: messages that arrive at the same moment no longer fail while its
  table is being created, and keep each question next to its own answer. A database user
  who may write the table but not create one is enough.
- Chat Memory Manager: **Override all messages** no longer wipes the conversation when a
  new message is empty or of an unknown type. The step fails, names the message, and the
  conversation stays.
- Chat Memory Manager: two messages of one kind in a row are both in the simplified
  output. The first was left out.
- Simple Memory, Postgres and Redis Chat Memory, and the Chat Memory Manager refuse a
  size, age or count no run can use when saved, such as Maximum messages 0. It became
  the default without a word. Active workflows that hold one go on as before.
- AI Agent: a Token limit, Tool call limit, Cost limit or other option whose expression
  gives nothing, 0 or a text fails the item and names the option. The limit used to be
  off.
- A Coding Agent with more permission than `codingagent.max_permission` or, with a
  subscription, `codingagent.subscription_max_permission` is refused when saved, and the
  message names the setting. Only the run refused it. If you lower the setting later,
  active workflows still start, and their Coding Agent step fails with the same words.
- Coding Agent: a session can be continued after the agent ran `go test` or another tool
  that write-protects its files. It said that the agent's folders could not be used, and
  the files stayed on disk past `codingagent.session_retention`.
- Coding Agent: `changedFiles` names a changed `.git/config` or git hook, which run a
  program the next time you use git in the folder.
- Embeddings nodes read the expressions in their fields, such as `{{ $vars.model }}`.
  The expression itself went to the provider as the model's name. Connected to a vector
  store, the node runs before the items arrive, so `$json` is empty there, and the error
  says so.
- Text splitters read the expressions in Chunk size, Chunk overlap and Separator. They
  used the default sizes, and split on the text of the expression itself.
- MCP Client Tool: an expression in Tools to expose or Tools to hide may give a list.
  Before, a list hid no tool. An expression that gives nothing fails the step; it gave
  the agent every tool. The request timeout is checked when you save.
- Text Classifier and Information Extractor: an expression in a category or an attribute
  is refused when you save. The model was told the word "expression" in its place.
- OpenAI and Google Gemini nodes read the expressions in Model, Base URL and Options for
  each item. An expression in Temperature was sent as 0.
- Question and Answer Chain: an expression in Context field is read, and fails the item
  when it gives no field of it. The question went out without the reference text.
- Default Data Loader reads an expression in Text field and Metadata field. It took
  another field of the item, and left the metadata out.
- PGVector store on your own PostgreSQL stores all documents of a step or none. When one
  failed, the ones before it stayed, and the next run stored them twice.
- Built-in Vector Store on PostgreSQL stores all documents of a step or none. On both
  databases, Clear store no longer empties the collection when the new documents can't
  be stored, for vectors of two sizes or an id that is there twice.
- Vector Store Tool tells the agent when its answer was cut by the token limit, and a
  Summarization Chain's `finishReason` says so when one of its parts was.
- MCP Client Tool gives the agent the text of a file that a server answers with, and
  says what it leaves out. Only the plain text came through. A call that is too slow or
  too large names the limit.
- The numbers that are refused when saved no longer stop a workflow that is already
  active with one. It goes on as it did until it is saved and activated again. The same
  holds for a Structured Output Parser whose schema uses `$ref`, and for the Switch.
- n8n import: an If without conditions runs, and every item goes to true. The workflow
  was refused. An If, a Filter or a Switch whose conditions cannot be read is reported
  as blocking.
- n8n export: a Notion, Reddit, Microsoft Excel or KilasFlow node can be imported back.
  The file held the settings of every operation, and the import refused it. The same for
  an option left behind by another operation in GitHub, WordPress, Markdown, Slack,
  YouTube, Google Calendar, Google Tasks and Outlook. Files exported before have to be
  exported again.
- n8n import: an Outlook message update keeps its folder and its flag.
- n8n import and export: the image messages of a Basic LLM Chain come along. The import
  dropped them, and the export wrote empty text messages without a word.
- n8n import: a Crypto node that hashes a file (Binary File) becomes a placeholder. It
  ran and gave the hash of an empty text. An HMAC or a signature without its key, which
  n8n keeps in a credential from version 2, is reported as blocking; the HMAC ran with
  an empty secret. Import such a workflow again or check its Crypto nodes.
- n8n export: an expression in a chat model's number (temperature, tokens, timeout) or
  in the limit of a Vector Store Retriever or Tool is written. It was left out without a
  word. The same for a condition by field name in a rule of a Switch or a Model
  Selector, which went out as a rule without a condition.
- n8n export: the report names a YouTube setting that is switched off, a Text
  Classifier's fallback category and a Q&A chain's context field. n8n has none of them.
- n8n import: pinned data written as plain objects, without `json` around each item,
  comes along. It came in as empty items without a word. The report names a node whose
  pinned file was left behind.
- n8n import: a file in which two nodes have the same ID is imported. It was refused, or
  the edges went to the wrong node. n8n connects by name.
- n8n import and export: a node of an installed pack comes back from its own export. The
  export report names the credential of a node that n8n does not have.
- n8n import: the report names AI Agent options that do not come along, such as the
  token limit for memory, and batching of the Text Classifier and the Question and
  Answer Chain. Fields that a sub-workflow trigger gives as a JSON example are imported
  as its declared fields.
- n8n import and export: a Send Email node that waits for a custom form keeps its
  fields' custom names (n8n 2.2). For a Form Trigger and a Form page, whose answers are
  stored under the label here, the report names each field that has another name in n8n.
- n8n import: in an Edit Fields (Set) node of version 2, a Number value that arrives as
  text becomes a number, as in n8n. Workflows you have already imported keep writing the
  text.

## [0.2.0] - 2026-12-29

### Upgrading from 0.1.0

Back up first: boot applies the migrations from 000039 on, and a 0.1.0 binary
refuses the migrated database. Each migration and an action for each line is
in [Upgrading from 0.1.0 to 0.2.0](docs/src/content/docs/operate/upgrades.md#upgrading-from-010-to-020).

Look at these first, in active workflows that send, pay or delete something:

- MySQL and MariaDB take a date's own day for a `DATE` column: a nightly clean-up with `due < {{ $now }}` deletes today's rows too.
- Steps after a Merge that 0.1.0 skipped now run: look at those that send, pay or delete.
- Google Sheets' Delete and Clear fail when an expression comes to nothing. 0.1.0 deleted row 2, or cleared A:F.
- A delete or update fails when an expression leaves only `%` in a pattern. It took every row with a value.
- A Wait counts an amount that comes as text. It did not wait, not even for an approval.
- A row limit of 0 from an expression reads nothing. It read every row.
- Remove Duplicates and Summarize fail on an expression in place of a field's name. They dropped rows.
- A number comparison with a field the item does not have is false: write `{{ $json.count ?? 0 }}` to count it as 0.
- Limit, Loop Over Items, Merge and six other steps work out an expression in their settings, no longer ignoring it.

Then:

- A server that ran without a sign-in still does, and now invites you to create its owner account.
- A server with accounts asks for a sign-in, also where `auth.enabled: true` got lost; `false` keeps it open.
- A new server answers nobody until its first visitor created the owner account.
- A first account made from the environment needs an email address and a password of 8 characters.
- Set the orchestrator's stop grace above `server.shutdown_timeout`.
- A Merge that is switched off passes its first input on; it ended its branch.
- Merge's *Enrich Input 2* keeps every item of input 2, and Split Out splits every field you name.
- *Execute Once* on a step with several inputs takes the first item of each.
- A sub-workflow ends at its own execution timeout when its caller waits for it.
- Several hundred runs can wait for a slow service at once, no longer 10; `execution.max_concurrent` limits them.
- `/mcp` answers AI agents that bring a scoped key; limit it like `/api`, or set `mcp.enabled: false`.
- An expression that holds over 128 MiB fails its node; `execution.expression_memory_mb` raises it.
- A run whose data does not fit the server's memory fails at that step; `execution.run_memory_mb` raises it.
- In a container below 128 MiB, 4 workflows run at once, no longer 10, unless `execution.max_concurrent` is set.
- A container of 1 GiB or more uses up to a quarter of it to work faster; `GOGC=100` turns that off.
- Denying `kilasflow.jsCode` also denies the Code Tool, imported Code nodes and a Sort by code.
- A request's address and headers have room for 64 KiB, no longer 1 MiB.
- A Code node gets half the memory of a container under 2 GiB; `code.javascript_heap_ceiling_mb` raises it.
- `server.public_url`, when set, must be an absolute `http` or `https` URL.
- A SQLite path with a `#` in it is refused; the message says which file to move.
- `outbound.allowed_hosts` now covers every request, SMTP and IMAP included.
- Simple Memory is kept in the database; `ai.memory_store: memory` reverts.
- A tenant's webhooks get `429` past 10,000 queued runs.
- Moving a credential's address needs every secret resent, or answers `422`.
- PostgreSQL, MySQL and Redis nodes keep up to 10 connections open per credential and process.
- `GET /datastores/{id}/rows` takes repeated filters, no longer comma-separated ones.
- Credential names are capped at 120 characters (existing ones keep theirs).
- Blank required fields are refused at validate, activation, publish and manual run.
- A Wait resumed by webhook passes the call: read the payload as `$json.body`.
- Whole numbers from a database are numbers in expressions, no longer text.
- An object built in an expression leaves out missing members, no longer `null`.
- A webhook whose nodes put nothing out no longer answers with its own request.
- A Data table write with automatic mapping fails when no field matches a column.
- The Google Drive Trigger's File events no longer fire for folders.
- The Gmail Trigger with Simplify off emits Gmail's message, not n8n's shape.
- The Gmail Trigger's filters hold for every poll, no longer only for the first.
- The Gmail Trigger no longer starts on drafts or mail you send, unless its search asks for them.
- The Slack Trigger ignores what its own app posts; an option brings it back.
- The WhatsApp Trigger starts on sent, delivered and read only for the statuses you pick.
- Gmail's Search and Filters both apply; Filters were ignored beside a Search.
- Gmail, Slack and Outlook dates without an offset use the workflow's time zone, no longer UTC.
- WAHA's Get Messages filters work, and the Gmail Trigger leaves out spam and trash.
- An HTTP Request's Raw body wins over Body fields, also when it is empty.
- Data table automatic mapping also matches names that differ in case, spaces, `_` and `-`.
- Google Drive's Share and Delete permanently read Folder ID for a folder, not File ID.
- Polling triggers follow their Poll times; daily, weekly, monthly and cron ones polled every minute.
- Dates compare in expressions: `{{ $now > $today }}` and its like were always false.
- Conditions read a date without an offset in the workflow's time zone, no longer in UTC.
- A date in a text condition, an Edit Fields string or a CSV cell has no quotation marks around it.
- PostgreSQL stores a date in a text column as ISO 8601.
- Dates an expression makes are in the workflow's time zone: take out a hand-made `.plus({hours: 7})`.
- Date patterns follow Luxon: `toFormat('ZZ')` gives `+07:00`, no longer `+0700`.
- A Date & Time node's formats follow Luxon too: `Z` is `+7` and `ZZZ` is `+0700`.
- A Date & Time node counts in its Timezone, no longer in the offset written in the date.
- One in UTC, the default, takes a date from an expression in that date's own offset.
- It adds fractions, and compares by the calendar: January 31 to February 28 is 1 month.
- A month after January 31 is the last day of February, no longer a day in March.
- A trigger's *Only run when* reads `$now` and `$today` in the workflow's time zone, no longer in UTC.
- Text is read as a number as in JavaScript: `'0x10' == 16` is true, and `'1_000'` is no number.
- `'false'.toBoolean()`, `'0'` and `'no'` are false, and `diff()` in days to years follows the calendar.
- In a Code step, `0 < 50 < 10` is true and `URL` works as in Node.js.
- A file that comes without a type gets one: look at conditions on `mimeType` or `mediaType`.
- A Webhook's *Response headers* go with every answer, no longer only with an immediate one.
- A run's input must be a JSON object, or the API answers `422`.
- A `cron` read from `GET /api/v1/schedules` can begin with `TZ=`.
- One of several saves of the same version wins; the others answer `409`.
- A resume link, an approval or a form answers `410` after its time limit.
- An answer that sets a cookie whose name begins with `kilasflow_` goes out without it.
- A list under a header name in Respond to Webhook is sent as one header for each text, not as JSON.
- An HTTP Request fails on a response over `outbound.max_response_bytes`, no longer passing on its start.
- Limits, timeouts and model settings count a number that comes as text.
- Increment in a data table fails when its amount comes to nothing. It added 1.
- A Text Classifier with a Fallback fails when its model can't be reached, no longer using the fallback.
- Vector stores work out an expression in *Collection*: load documents again that were stored under its text.
- Extract From File and HTML fail when the named field has no file, no longer reading another one.
- PostgreSQL and MySQL steps write columns that were added to the table later.
- A Wait that continues on an error pauses once for all its items, not for each.
- A Send Email node with an operation it does not have is refused at activation.
- `--skills-used` is accepted only by verbs that write to the server.
- `kilasflow api` and the MCP `api` tool ask for `--yes` (`confirm: true`) on more operations.
- MCP tools `workflow_get-version`, `workflow_publish-events` take underscores.
- MCP drops `auth_login`; `auth_logout`, `skills_install` need `confirm: true`.
- Embed sessions and workflow-bound keys act on their own workflow's runs only.
- Scoped keys and embed sessions no longer read a wait's resume links.
- The SDK has no breaking change; `@kilaslab/flow-react`, `flow-vue` and `flow-svelte` are new.

### Added

- **AI agents can build and run your workflows.** A server that asks for a
  sign-in answers them at `/mcp`. A plugin for Claude Code, OpenClaw, Codex and Grok, and a
  skill for Hermes, teach an agent which jobs to hand over. **Connect an AI agent** in
  Settings makes a limited key and shows the command.
  See the [guide](docs/src/content/docs/guides/connect-an-ai-agent.md).
- **Claude, ChatGPT and other apps can connect by signing in** (`mcp.oauth`, off by default).
  You choose what each app may do, and disconnect it in Settings. Migration `000068_oauth_apps`.
- API keys can have the scope `workflow:activate`: such a key switches on the workflows it made
  itself, and no others. The list of keys says what each may do.
- `kilasflow node search "send a message"` finds the node for a job, also as an MCP tool, and
  `kilasflow mcp --tools agent` offers a small set of tools with shorter answers.
- **A limit for the data of large runs.** They share a part of the server's memory
  (`execution.run_memory_mb`) and take turns, and a run that needs more fails at that step
  with a message that says so, while the others go on. Runs with little data never wait. See
  [Runs with much data](docs/src/content/docs/operate/limits.md#runs-with-much-data).
- **A tenant can have a number of runs per month** (`limits.maxExecutionsPerMonth`), for plans that
  include one. Once it is used, calls answer `429` and no trigger starts a run until the next
  month. Runs in progress, manual runs and sub-workflows go on. See
  [Runs per month](docs/src/content/docs/operate/tenants.md#runs-per-month).
- **Expressions read more JavaScript**: regular expressions, `new Date()`, `{ ...$json, a: 1 }`,
  `typeof`, and functions with `const`, `if` and `return`. New are `$if`, `$ifEmpty`, `$max`,
  `$min`, `toLocaleString()` and over 30 other
  [functions](docs/src/content/docs/reference/expression-grammar.md#functions).
- Dates in expressions have `quarter`, `weekNumber`, `daysInMonth`, `ts` and others, and
  `diff(other, 'days').days` gives a number. They gave nothing.
- Merge has *Output data from* (both inputs, the first or the second) and *Include unpaired items*.
- The editor shows how large a step's data is when it is too much to show, and downloads the
  whole run. `GET /executions/{id}?maxDataBytes=` leaves out the largest data, and `omitted`
  says what is missing.
- **A trigger that cannot do its work says so in the editor**, with what is wrong and when it
  is tried again, and the list of workflows shows **Trigger failing**. This covers mail,
  Google, RSS, RabbitMQ and Kafka triggers. Also `GET /workflows/{id}/triggers` and
  `kilasflow workflow triggers`. Migration `000067_trigger_problems`.
- **Files sent with a form are files in the workflow**, up to 16 MiB each and 32 MiB for a
  page, on every page of a form and in custom forms sent in a message. A *File* field from
  before is now called *File as base64 text* and works as it did.
- **Switching a workflow on warns about Data table steps that can only fail**: a value that
  does not fit its column, or a column that is gone. The API has them as `notices`.
- **An event and a tool call can say who the run is about.** Their `customData`, such as a
  customer or an order, is on every run they start and in the run lists. Migration
  `000066_execution_custom_data_start_value`.
- **Expressions read a file's name, type and size**, as in `{{ $binary.data.fileName }}`.
- List methods in an expression take a function by its name: `.map(String)`, `.filter(Boolean)`.
- A field in the rows of a node pack's `fixedCollection` can have `loadOptions`.
- `GET /executions/{id}?data=false` answers a run without the data of its steps, and
  `node.completed` and `node.failed` on the live feed have `runIndex`.
- **Database Transaction**: the steps connected to it are saved in PostgreSQL, MySQL or
  SQLite as a whole, or not at all. A failed step, a time limit or a server that stops
  takes everything back. See the [guide](docs/src/content/docs/guides/transactions.md).
- **A request to an API endpoint can be sent again without running twice.** With an
  `Idempotency-Key` header, a repeated `POST`, `PUT`, `PATCH` or `DELETE` gets the first
  answer for 24 hours (`idempotency.retention`), marked `Idempotent-Replayed: true`. The
  same key with a different request is a `409`. Migration `000061_endpoint_answers` adds
  the table.
- **A file sent to an API endpoint is a file in the workflow**, and no longer base64 in the
  database. A request with files may be 32 MiB large (`webhook.max_upload_bytes`) and is
  always queued. Body schema takes files as `"format": "binary"`. The Webhook trigger does
  the same with the option **Receive files**, which is off for saved workflows and on for a
  webhook imported from n8n.
- **A web page can get live updates from your workflows.** A Respond to Webhook node set to
  **Event stream** keeps the caller connected to a channel, and the new **Send Event** node
  sends to it from any workflow. Nothing is stored. `webhook.max_streams` (5,000) and
  `webhook.max_streams_per_tenant` (2,000) limit the connections. See the
  [guide](docs/src/content/docs/guides/live-updates.md).
- **One answer can set several cookies.** A header name on two rows of a Respond to Webhook
  node, or of a trigger's *Response headers*, is sent twice.
- **RabbitMQ Trigger** and **Kafka Trigger** start a run for each message of a queue or a
  topic, at least once, and both credentials can be tested. Their runs have the trigger
  `queue`. n8n's triggers import.
  `execution.max_consumers_per_tenant` (50) and `execution.max_consumers` (1,000) limit them.
  See the [guide](docs/src/content/docs/guides/message-queues.md).
- **Supabase sign-in with Connect.** A `supabaseOAuth2Api` credential connects a Supabase
  account, and the Supabase node works in any project that the account can see. An imported
  node that signs in with OAuth2 keeps its project.
- The API page says how many requests could not be logged. The API has it as `missing` in
  `GET /endpoints/stats` and `gaps` in `GET /endpoints/requests`.
- The Default Data Loader computes each document's text and metadata with expressions,
  and n8n loaders that do so import and export.
- Built-in Vector Store on PostgreSQL: a document's `id` belongs to its collection, as on
  SQLite. An id that another workspace or another collection had used was refused, and the
  step failed. An id may have 255 characters, not 64. Upgrading builds the key again: half
  a second for 220,000 documents.
- The Vector Store works once pgvector is installed and the server restarted, as the
  message says. Its tables were only ever made on the first start, so on a PostgreSQL
  that got pgvector later each vector node failed.
- Tab reaches every step of a workflow of any size, in the order of the flow. Home and
  End go to the first and the last step.
- **A library of workflow templates** in the documentation, to copy
  into the editor, from social media posts and customer support to APIs with a
  log-in. Each has a page with its steps, a drawing, what to fill in and its
  JSON. Programs find them in `templates.json`, and the files are in
  `examples/templates/`.
- **Execute Command runs programs on your own server.** A workflow can call
  FFmpeg, ImageMagick or a script of yours where KilasFlow runs, and go on with
  what it printed. Text from outside goes in as a variable or an argument, which
  no shell reads. n8n's Execute Command imports as it, and the import points out
  a command that holds an expression.
  - A new server's own workspace has the node from its first owner on. A server
    that ever ran without a sign-in, or was upgraded from 0.1.0, has it once
    `KILASFLOW_COMMANDS_MODE=on` says so.
  - A workspace made for a customer is without it until the operator names it in
    `nodes.grant`. Its commands are then kept to that workspace's folder, with no
    network.
  - The published image has no shell: `compose.commands.yaml` builds one with
    FFmpeg and fonts.
  - The [guide](docs/src/content/docs/guides/execute-command.md) says what to
    know first.
- **A node that cannot run on this server says why in the editor**, at the top of
  its panel, where a run used to be the first to tell.
- **The editor works without a mouse.** Tab goes through nodes and
  connections, and "Connect to…" in a node's menu joins two steps without
  dragging. Screen readers hear what a node is, whether it is off or pinned,
  and how its last run ended; one-key shortcuts can be turned off; every
  dashboard page starts with "Skip to content". A browser test in CI checks
  accessibility in both themes. See the
  [guide](docs/src/content/docs/guides/accessibility.md).
- **Try a form from the editor by filling it in.** Testing a Form trigger asks
  the form's own questions, prefilled, with JSON as an option.
- Search in the credential type list, a language choice in Settings, and the
  browser's language on the first visit.
- A data table column name with spaces comes with one that works ("Full name"
  becomes `full_name`).
- **Stop a run from the canvas.** The run button becomes Stop while a run
  goes.
- **Move a wire by its end.** Drag either end to another step, or drop a wire
  anywhere on a node to connect it. The canvas, wires and selections have
  their own right-click menus, and a double click writes on a sticky note in
  place.
- **Forms, approvals and the hosted chat speak the visitor's language**,
  English or Indonesian, and have light and dark looks.
- **Tables, rules, struck-through text and plain links in chat replies**, in
  the hosted chat, the widget and the editor.
- The Send Email node can ask a question by mail and wait for the answer
  (*Send and Wait for Response*), over any SMTP server: the approval buttons,
  text answer, custom form, wait limit and output of the Gmail node. n8n's Send
  Email node set to that operation imports onto it and exports back.
- **Choose the model per item.** Put the new **Model Selector** node between
  several chat models and an agent or a chain, and its rules decide which model
  answers each item: a cheap one for short questions, a strong one for the rest.
  It works on every node that takes a chat model, on the fallback input and for
  an agent that is a tool. n8n's Model Selector imports and exports. See the
  [guide](docs/src/content/docs/guides/ai-agents.md#choose-the-model-for-each-item).
- **An AI agent can give work to other agents.** The new **AI Agent Tool** node is
  an agent that another agent calls: it has its own model, memory, tools and
  instructions, gets one task, and hands back only its answer. Several can work
  at the same time, one can have more behind it, and their calls are in the
  run's logs under the call that started them. n8n's AI Agent Tool imports and
  exports. A new event, `ai.tool.progress`, shows their calls while they work.
  See the [guide](docs/src/content/docs/guides/ai-agents.md#let-one-agent-give-work-to-another).
- **A person can approve what an AI agent does.** Put the new **Human Review** node
  between an agent and its tools, and the run stops before one of them is used
  until somebody says yes. They are asked on the run's page, in the chat, on
  Telegram, by Gmail or through a workflow of yours, and see exactly what the
  agent wants to do. A no, with a reason, goes back to the agent. The wait
  survives a restart and holds no worker. n8n's human review nodes import as it.
  A waiting run reads `waitingQuestion`, and a new event, `ai.tool.waiting`,
  says that a tool waits for an answer. See the
  [guide](docs/src/content/docs/guides/ai-agents.md#ask-a-person-before-a-tool-runs).
- **The AI Agent works through longer tasks, and stops when you say so.** It can
  run the tools of one step at the same time, hand over to a **fallback model**
  when the main one fails, write a plan and keep it current, summarize a long
  conversation, search for its tools when it has many, and be made to call a
  tool before it answers. It takes limits on tool calls, tokens and cost, and
  the output says which one ended the run. The Basic LLM Chain takes a fallback
  model too. Everything is off until you turn it on. n8n's fallback model and
  its forced first tool call import and export. A new event, `ai.model.failed`,
  reports a model request that failed without ending the run. See the
  [guide](docs/src/content/docs/guides/ai-agents.md).
- **A workflow can start another in the background.** *Execute Sub-workflow* has a
  third mode, *Start it in the background and continue at once*: the called
  workflow is queued as a run of its own, so an endpoint can answer before the
  mail is sent. The run says which run started it. An n8n call with *Wait For
  Sub-Workflow Completion* off is imported this way; until now the caller waited.
- **A workflow can log users in without a Code node.** The Crypto node hashes a
  password (Argon2id) and checks one, against its own hashes or the bcrypt ones
  other frameworks and Supabase store. The new **JWT** node signs a token with
  the same JWT Auth credential an API Endpoint verifies its callers with, and
  verifies or decodes one. See
  [Sign up and log in](docs/src/content/docs/guides/sign-up-and-log-in.md).
- **A failed SQL statement says which rule it broke.** On the error output,
  `{{ $json.error.code }}` is the PostgreSQL SQLSTATE or MySQL error number, with
  `constraint`, `table` and `column` where PostgreSQL names them, so a workflow
  can answer "that address is taken" without searching the message.
- **Redis Set can store only if the key does not exist,** or only if it does,
  and tells the item which happened. That is a lock, or a guard against doing a
  thing twice, decided by Redis in one command.
- **An API Endpoint can run its workflow in memory.** Set *Execution* under the
  node's *Options* to **Fast** and the server runs the workflow as soon as the request arrives and
  saves the run after answering, instead of queueing it and saving every step.
  Answers, stored runs, usage, notifications, error workflows, authentication and
  limits are the same. What it gives up is said on the node: a server that
  crashes loses the requests in flight and the records of the last moment, and a
  run cannot be watched live or contain a node that waits. `execution.fast_concurrency` (32) bounds them; past it a request gets
  a `503` with `Retry-After`. See
  [Durable or fast](docs/src/content/docs/concepts/api-endpoints.md#durable-or-fast).
- **A host can make every run of its embedded editor a test run.** Mint the embed
  session with `testRuns: true`: Execute, Execute step, Chat and retries then all
  reach your API with `X-KilasFlow-Execution-Test: true`, and the person in the
  editor cannot turn it off. Until now test mode was a button they had to press, so
  trying out a workflow could message a real customer. See the
  [guide](docs/src/content/docs/guides/test-runs.md#marking-a-run-as-a-test).
- **Your product's AI agent can run a workflow as a tool.** A workflow that
  starts with the new **Tool Trigger** has a name, a sentence that says when to
  use it, and typed inputs. `GET /api/v1/tools` lists every tool a tenant's
  active workflows publish, with the JSON Schema a model API takes, and
  `POST /api/v1/tools/{name}/call` checks the input, runs the active revision and
  answers with what its Respond to Webhook node said. What your backend knows
  about the call goes in `context`, apart from what the model filled in. With an
  `Idempotency-Key` a retry never runs the workflow twice, and repeating a call
  that was still running waits for its answer. The SDK has
  `listTools` and `callTool`, the CLI and MCP `tool list` and `tool call`. See the
  [guide](docs/src/content/docs/guides/agent-tools.md).
- **A node pack can be a trigger for your own product's events.** A pack whose
  `trigger` declares `hostEvents` and no `webhook` is one node with your name and
  icon, one output, and a picker of the events in its catalogue, labelled in your
  users' language. Until now a pack trigger needed a webhook and had an output per
  event. See the
  [guide](docs/src/content/docs/guides/node-authoring.md#a-trigger-for-your-own-product).
- **A pack operation can ask and wait for the answer.** With `wait`, an
  operation sends a resume URL along with its request, the run sleeps once
  the service has accepted it, and the JSON object the service later posts to that
  URL is the node's output. One node for a question to a person or a long job,
  where it took a request, a Wait and a hand-built callback. See the
  [guide](docs/src/content/docs/guides/node-authoring.md#an-operation-that-waits-for-the-answer).
  Resources and operations of a pack also take a `label`, so the pickers can be in
  your users' language, and a `fixedCollection` parameter takes `groups`, a table
  of rows the author fills in. `requestDefaults.idempotencyHeader` sends a key with
  every write that stays the same when the node is retried, and a picker's `loadOptions` can
  read the service's address from the credential (`baseUrlCredentialField`).
- **A host can ask which events anyone listens for.**
  `GET /api/v1/events/subscriptions` lists the event types at least one active
  workflow of the tenant starts on, so a product with many events can publish only
  those. In the SDK `listEventSubscriptions`, in the CLI and MCP
  `event subscriptions`.
- **Code nodes can run on your own Node.js, for speed.** `code.javascript_engine:
  node` runs the JavaScript Code node on the Node.js at
  `code.javascript_node_path` (22.8 or later, the one on `PATH` when empty)
  instead of goja, which stays the default and needs nothing installed. Measured
  through the worker pool, a map, sort and reduce over 200 items takes a third
  of the time and an arithmetic loop a ninth; a body that only passes items on
  costs the same. Scripts see the same globals, helpers, refusals and limits.
  Node.js is no sandbox, so this engine runs only on Linux and only where the
  kernel grants a worker its own namespaces and landlock, and the server refuses
  to boot where it does not, a container under Docker's default seccomp profile
  included. What differs, and what is weaker than goja, is in the Code
  (JavaScript) and safety boundaries pages.
- **A Coding Agent node runs Claude Code or OpenCode on a folder.** It gives the
  agent a prompt, a model, one of four permissions and limits on turns, cost and
  time, and returns the answer, structured output, the files it changed, tokens,
  estimated cost and a session to continue. It is off until the operator sets
  `codingagent.mode`: `host` starts agents on the server's own machine, `runner`
  hands them to `kilasflow agent-runner` in a container
  (`compose.agent-runner.yaml`) or on another machine. The kernel keeps a run to
  its folder, the agent never holds the API key, and embed sessions and scoped
  keys cannot use the node. KilasFlow ships neither agent. It takes a memory
  node, whose conversation goes on in the agent's own session; the tools the AI
  Agent takes, which the agent finds on an MCP server that lives as long as the
  run while each call runs in the server; an output parser, for both agents; and
  the new **Agent Skill** node, one skill each, written out or from a public git
  repository at a commit. Besides an API key it can run on the server owner's own
  Claude, ChatGPT or GitHub Copilot subscription, signed in to with the agent's
  program on the machine that runs it, for one workspace of one person
  (`codingagent.subscription_tenant`). See the
  [guide](docs/src/content/docs/guides/coding-agent.md).
- **The CLI and MCP reach the rest of the product with their own verbs.** What
  only `kilasflow api` reached before now has a verb and so an MCP tool:
  `workflow run-draft` runs a document without saving it, beside `workflow
  convert`, `contract` and `set-metadata`; `exec document`, `binary` and
  `chat-reply`; `event publish`; `node schema`, `icon` and `grammar`;
  `credential types` and `test-payload`; `datastore columns unique`,
  `endpoint-workflow` and `files upload|download|clear`; `variable
  list|create|update|delete`; `tenant create|update|usage|create-key` and
  `tenant users create|disable|enable|set-password`; `api-key
  list|create|revoke`; `endpoint list|openapi|requests|stats` and `endpoint keys
  list|create|delete`; `overview`, `usage`, `notification deliveries` and `embed
  create-session`. A minted key or token is shown once, and `--quiet` prints it
  rather than an id. Passwords are read from `--file`, never from a flag. A test
  fails when the API gains an operation with neither a verb nor a stated reason.
  A row filter, a key's scope, binding or expiry, a precondition, and a run's
  trigger or revision are refused when given but empty, so an unset shell
  variable does not widen what those commands do.
- **`kilasflow pack install`, `uninstall` and `list` manage a server's node packs
  from its own machine.** An install takes a local directory, holds it to the
  digest you approve (`--sha256`, or the pack's `pack.sha256`), and runs the
  server's own loader over the packs that would result before it changes
  anything, so a pack that would stop the next startup never arrives. It is
  staged and renamed into place, refuses symbolic links and oversized files,
  replaces only with `--replace`, and shows what the pack adds and may reach
  (`--dry-run` shows it and changes nothing). Every process still needs the packs
  directory and a restart. There is no HTTP endpoint for it, and the two that
  change something are not MCP tools. See the
  [Agent CLI](docs/src/content/docs/reference/cli.md#kilasflow-pack-install-uninstall-and-list).
  The pack loader now ignores directories whose name starts with
  `.kilasflow-pack-`, which an unfinished install leaves; `pack list` and the
  startup log name a pack that an interrupted `--replace` left aside. The install
  report's `selfAttested` says when only the pack's own `pack.sha256` vouched for
  its digest, and `pack validate` shows control characters in a manifest as text.
- **`datastore columns add` takes every column type,** with `--unique`,
  `--required`, `--default`, `--option`, `--references` and `--accept`.
- **Editing a workflow, writing rows and setting schedules have their own CLI verbs, and so their own MCP tools.**
  An agent reached these only through the generic `api` verb.
  `workflow update` saves an edited document, takes back exactly what `workflow
  get` printed, and refuses an edit of a revision that is no longer the latest;
  `workflow restore`, `publish` and `webhooks` cover older revisions and the
  public addresses. `datastore rows get|count|insert|update|upsert|increment|
  delete|import|import-status` write and read a data table's rows, and
  `datastore rows` takes `--where`, `--filter`, `--sort` and `--select`.
  `schedule create|update|delete` set when a workflow runs, and `schedule
  preview|timezones` show it first. `run`, `rows insert` and `rows upsert` take
  `--idempotency-key`. `workflow create` and `validate` also accept what
  `workflow get` prints. See the [Agent CLI](docs/src/content/docs/reference/cli.md).
- **The canvas Chat panel shows Respond to Chat messages and answers their questions.** With the Chat Trigger answering through Respond to Chat nodes, each message is its own reply in the panel, in order and live, instead of the last node's output. A node set to wait asks in the panel, and the next message answers it and the run goes on, as on the public chat, through the new `POST /api/v1/executions/{id}/chat-reply` (a signed-in member's reply, in the session that started the run; `409` once answered); a waiting run carries its question as `waitingChatMessage`. Reset session cancels a run still waiting. A manual run an API key queued still cannot wait. See [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md#on-the-canvas).
- **Embeddings on Amazon Bedrock and Google Vertex AI.** Embeddings AWS Bedrock
  (`kilasflow.embeddingsAwsBedrock`) calls Titan and Cohere embedding models,
  signed with a new `aws` credential (region, access key and, for a temporary
  key, its session token); Embeddings Google Vertex
  (`kilasflow.embeddingsGoogleVertex`) calls Google's models, `text-embedding-005`
  by default, with the `googleApi` service account the Google Sheets node uses,
  which gains an optional Region. Both batch to the model's limits with up to five
  requests at once, embed stored text and a search for their own purpose where
  the model tells them apart, and send a throttled request again, a request for
  Google's token included, 10 times at most. An AWS key is
  held to its own region's Bedrock and STS hosts (which
  `GET /api/v1/credential-types` spells in a new `defaultDomainPatterns`), and a region, model, project or
  location that is not one is refused before anything is sent. n8n's
  `embeddingsAwsBedrock` and `embeddingsGoogleVertex` import onto them and export
  back. Built from the providers' documentation and tested against local
  stand-ins that check the signature and the token; not yet run against a real
  AWS or Google account.
- **n8n's Respond to Chat imports and exports.** `@n8n/n8n-nodes-langchain.chat` (1 to 1.3) maps onto `kilasflow.respondToChat` with its message, operation (version 1's `waitUserReply`, true when left out, becomes the matching operation), memory option and Memory edge, so a chat set to `responseNodes` imports without a blocking note; the report names the wait limit or a wait with none (a wait here ends after 24 hours), approval and form replies, a missing message and options given as one expression (blocking; a memory wired to such a node is kept), the reply n8n also added to memory, and, where a step reads the node's output, 1.1's and 1.3's output shapes; export writes the version it came from, or 1.2 for a node written here or imported from 1. See [Migrating from n8n](docs/src/content/docs/reference/n8n-nodes.md#triggers).
- **A Respond to Chat question can have a time limit.** `options.limitWaitTime`,
  n8n's setting under n8n's keys, ends the wait after an interval or at a time,
  7 days away at most: the run goes on with the node's items instead of failing
  after 24 hours, and the visitor's next message starts a new run. It holds
  across a restart, on the public chat and in the canvas Chat panel, where a
  waiting run's `resumeAt` says when. The n8n importer carries it, sets a longer
  one to 7 days and says so, and names a limit at a time that is already past,
  too far off or unreadable; export writes it back. The editor shows such a
  single set of fields as controls rather than JSON, Notion's page filter
  included. The chat remembers the session for as long as the question waits,
  whether or not the visitor was still connected when it was asked. For every
  send and wait (Gmail and Telegram too), an amount an expression gives as text
  now counts, and one that is no number is refused by
  name. See [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md#when-nobody-answers).
- **The embedded editor's Chat panel answers a Respond to Chat question.** A node
  set to wait asks in the panel and the next message answers it, as in the
  dashboard, when the host creates the embed session with an `actor` and the
  `workflow:run` scope. Only a session with the `actor.id` that started the run
  may answer, so one end user never answers another's run, and the question
  stays open across token refreshes that keep the same actor. A session with no
  actor is told so when the node would ask. A message sent after a question's
  own limit starts a new run, and the host hears of that run and of no error.
  Approvals, forms and webhook waits
  stay closed to every embed session. See
  [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md#in-the-embedded-editor).
- **Importing an n8n chat keeps it public.** The n8n importer carries the Chat
  Trigger's settings from every version n8n publishes (1 to 1.5): public,
  hosted page or embedded widget, authentication, opening messages and every
  option, with n8n's defaults written where the export left them out (a Chat
  Hub chat streams, at every version; a hosted page left at n8n's greeting
  opens with KilasFlow's default one). `n8nUserAuth` becomes
  `kilasflowUserAuth`; a private chat's leftover authentication, which n8n
  never applied, is not carried; a memory wired into a public chat that shows
  earlier messages from memory stays wired. The report names what does not
  carry: n8n Chat Hub's settings, `requireExecuteAccess`, `trustedSource`, the
  signed-in user's `firstName` and `lastName`, `autoSaveHighlightedData`,
  `options.binaryPropertyName`, default wording, the chat's public address
  (every embedding page and shared link needs the new one), Respond to
  Chat's agent-tool form (imported as the placeholder, with a sentence on doing
  without it), and, as blocking, expressions in chat settings or in the whole
  options, and values the chat does not accept. Export writes the chat back under n8n's keys at a
  version that has its response mode, leaving a private chat's
  authentication, hosted-page options and Respond to Webhook answer out, as
  n8n's private chat has none. Until now every chat setting was dropped and an
  imported chat arrived private. The Chat Trigger now also refuses its options
  given as one expression, which it used to read as no options at all. See
  [Migrating from n8n](docs/src/content/docs/reference/n8n-nodes.md#triggers).
- The epic acceptance capstone now runs all four proofs. Its real Telegram and
  WAHA sides (`e2e/fixtures/epic-real.ts`) register the trigger's own webhook
  at the real Bot API and in the real WAHA session over a cloudflared quick
  tunnel, read the registration back from the service, have the two paired
  WAHA sessions message each other, and clean up after a crash. The same code
  runs with no credentials against emulated Telegram, model and WAHA APIs
  (`KILASFLOW_CAPSTONE_SIDES=emulated`, `make test-e2e-capstone-rehearsal`),
  which `.github/workflows/capstone.yml` now runs weekly as a `rehearsal` job
  next to the published-artefact job; both upload their report as an artifact.
  The WAHA chatting template is fetched at the pinned commit and checked
  against `MANIFEST.json` when no corpus is materialised.
- The Summarization Chain summarizes the file each item carries ("Use Node
  Input (Binary)", n8n's `nodeInputBinary`): a PDF's text layer, or a plain
  text, CSV, Markdown, HTML, XML, YAML or JSON file, from the binary property
  Options > Binary Property names (`data` by default, and then the item's
  only file when it has nothing there), split with the chain's own chunk
  sizes or its Text Splitter. Any other kind of file, or a file with no text,
  fails the node with a message naming it. n8n templates that
  summarize a file import with this mode instead of a blocking placeholder.
- A loop that goes back through a branch now runs, with no Wait or Loop Over
  Items in it: retry a model until its answer passes an If, fetch the next
  page while there is one. n8n runs these, and 19 of its 500 most-viewed
  templates were refused for one. The compiler accepts such a loop when one of
  its nodes has an item output that leaves it (an If's other branch going on
  elsewhere or left unconnected, a Switch rule that ends it), and refuses one
  where every output leads back in, whose only way out is an error output, or
  with a Merge on it. Each node of the loop may run at most 100 times in one
  execution, counted across a suspension and afresh for each batch of a Loop
  Over Items, or pass of a poll, around it, and the n8n import no longer
  blocks these loops.
- `examples/`: two example host apps, a Next.js one on `@kilaslab/flow-react`
  and a SvelteKit one on `@kilaslab/flow-svelte`. Each is a pretend two-tenant
  SaaS that mints embed sessions on the server, embeds the editor, the run
  history and the data table grid, lists and creates a customer's workflows
  with a workspace session, white-labels each tenant, publishes host events
  and shows per-tenant usage. `node examples/setup.mjs` starts KilasFlow with
  Docker Compose and provisions both tenants. CI builds both apps and drives
  them in a browser against a real binary (`make test-examples`). The docs
  guide "Embed KilasFlow in your SaaS" walks through their code, and its
  excerpts are compared with the apps' files.
- `@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`
  have a `<KilasFlowDatastore>` component: the embedded data table grid,
  mounted from a datastore session with the same session refresh as the
  editor, the grid's events as callbacks and `refresh()` on its handle. Until
  now a host mounted the grid with `mountDatastore` by hand. The React
  package's entry is a client module, so a Next.js App Router page can import
  and render the components (callbacks and refs still need a client component). The SDK's `allow` type gains `nodeTypes`, which the
  server already took.
- `pnpm lint:tokens` now also refuses a colour literal (hex, `rgb()`,
  `hsl()`, `oklch()` and friends) anywhere in `web/src` outside `app.css`,
  except in the few files whose colours are data (each named with its reason),
  and caps the arbitrary `text-[…]` and `rounded-[…]` classes at their
  audited counts so they can only go down.
- A **Visual baselines** workflow records the linux screenshots of the visual
  regression suite for any branch on a GitHub runner, reruns the suite three
  times against them as a flake check, and pushes them to
  `visual-baselines/<branch>`; `scripts/pull-visual-baselines.sh` copies them
  into a checkout to commit. Contributors no longer need to download a CI
  artefact to update a baseline.
- A **chat widget** for the Chat Trigger, served by every instance at
  `/chat-widget/v1/`: `element.js` registers `<kilasflow-chat>`, `index.js`
  exports `createChat` and the protocol helpers, and `hosted.js` is the script
  of the trigger's hosted chat page. It renders in a shadow root as a floating
  window or full screen, with streaming replies (one bubble per streaming
  node), safe markdown, file uploads, previous-session history, a welcome
  screen, retry, copy, Up-arrow recall, light and dark themes and
  `--kf-chat-*` / `::part()` theming. The files are public, cached for an hour,
  sent with CORS open to any site and gzip-compressed on request; anything
  else under `/chat-widget/` is a 404. The source is the new
  `@kilaslab/flow-chat` package in `sdk-chat/` (not published to npm), whose
  build the binary embeds; `make chat-widget-check` fails when the embedded
  copy is stale. See [the chat widget guide](docs/src/content/docs/guides/chat-widget.md).
- An import report entry that says an n8n node arrived without its
  credential has an **Attach credential** action in the editor's import
  report and paste report. It lists this workspace's credentials of the type
  the importer named (only those the node's own picker would list, so an
  embedded editor offers only what its host lets it see) and, in the
  dashboard, the same "New … credential" form the node's picker opens. A pick
  attaches the credential to every node the entry names, as one undoable
  edit saved with the draft, and the entry then reads as resolved. The
  import issue gains `credentialTypes`, the local credential types that can
  fill the gap on the node type the import landed on.
- The **OpenAI** node's **Message a Model** step calls the tools connected to
  it, as n8n's OpenAI node does. It gains a **Tools** input on that operation
  alone (the media operations keep none), and with tools connected the step
  runs the AI Agent's tool loop over its own message rows: each tool the model
  asks for runs, its result goes back to the model, a failing tool or a
  malformed call is answered to the model to recover from, and every call is
  in the run's AI log. **Max Tool Calls Iterations** (n8n's
  `maxToolsIterations`, default 15) counts model calls as n8n does; on the last
  call it allows, the step answers with that call's own text and reports
  `maxToolsIterationsReached`, and 0 leaves the bound to this server's 100
  calls and the deployment's model time limit. The output item adds
  `toolCalls` and `iterations` when tools are connected; without tools the
  step is unchanged. n8n templates that wire a tool such as Wikipedia to the
  OpenAI node now import with the edge instead of holding it back and leaving
  the tool disconnected from the trigger, and export it back. An n8n node
  before version 1.5, which bounded its tool loop not at all, imports with
  `maxToolsIterations` 0; a tool wired to a node whose `hideTools` is `hide`,
  or, from version 1.2, to one on a model n8n sends no tools to, which n8n
  never offered the model, is held back with a note and imports
  switched off. The option is capped at 100 in the editor, and the step only
  runs tools when the server wired it to the shared agent executor (it no
  longer falls back to a bare one without the install's stores and guards).
- A **Hugging Face Inference Model** (`kilasflow.lmOpenHuggingFaceInference`)
  supplies a model served through Hugging Face Inference Providers to an AI
  Agent or a chain, over the router's OpenAI-compatible chat completions
  (`https://router.huggingface.co/v1`): it streams, retries a `429`, and
  reports a refusal with its status and never the token. It uses the existing
  `huggingFaceApi` credential; an `endpointUrl` option points it at an
  OpenAI-compatible server of your own, such as a dedicated Inference
  Endpoint, once its host is in the credential's Allowed domains. n8n's
  `lmOpenHuggingFaceInference` (version 1) imports onto it and exports back,
  with a note that the model must now be a chat model a provider serves (n8n
  used the text-generation task, which no provider serves any more) and
  `topK` dropped.
- The **Edit Image** node draws (operation `draw`): a filled circle, a
  one-pixel line or a filled rectangle with optional rounded corners
  (`primitive`, `color`, `startPositionX`/`Y`, `endPositionX`/`Y`,
  `cornerRadius`), smoothed and blended over the picture as n8n's canvas
  draws, on its own or as a step of a multi-step edit. Colours read as n8n's
  do (`#rrggbb`, or `#rrggbbtt` with `tt` the transparency), and a shape
  partly off the picture draws the part on it. n8n's draw imports and exports
  back instead of blocking.
- An **APITemplate.io** node (`kilasflow.apiTemplateIo`) creates an image or a
  PDF from an APITemplate.io template, with overrides or properties given row
  by row or as JSON, and can download the file it made into a binary field. It
  calls APITemplate.io's v2 API with a new **`apiTemplateIoApi`** credential
  (n8n's ID and field; the key goes in `X-API-KEY`, only to
  `rest.apitemplate.io` and only over `https`), retries a `429`, and fetches
  the download through the outbound guard without the key. n8n's
  `apiTemplateIo` (version 1) imports onto it and exports back; its Account
  resource imports as a placeholder.
- The **Slack** node reads more of Slack: Message: Search (`search.messages`,
  with sort, Return All, a limit and Search in Channel), Channel: Replies
  (`conversations.replies`), and User: Get, Get Many, Get Status and Get
  Profile. Lists follow Slack's cursor up to the limit, a `429` is retried
  after its `Retry-After` (up to 60 seconds, three times), and search
  explains Slack's `not_allowed_token_type`: it needs a user token. A new
  **`slackOAuth2Api`** credential connects a Slack app with Connect through
  Slack's OAuth v2, storing the bot token the node posts and reads with and
  the user token granted for its user scopes (`search:read` by default),
  which search is sent with; with token rotation on, both are refreshed
  before they expire. The n8n importer now maps Slack's OAuth2 sign-in onto
  it, maps the new operations, and rewrites version 1 Slack nodes (Send,
  Update, History, Replies, Get, Get Status) onto version 2's names; a
  version 1 setting with no equivalent still imports as a placeholder that
  names it.
- Gmail's **Send and Wait for Response** answers by a **custom form**
  (`responseType: customForm`): the mail links to the run's own form page,
  drawn from Form-page field rows (`defineForm: fields`) or a JSON array
  (`defineForm: json`), and the run resumes with n8n's `{data: {<field>:
  value, …, respondedAt}}`. Opening the link records nothing, required fields
  are enforced, and the page takes one answer. The n8n importer now carries
  custom forms (fields, JSON, Gmail 2.3's custom field names) and exports them
  back, blocking only a field the hosted form cannot show or a form with no
  fields; Gmail 2.3 nodes now go back out at 2.3.
- A **Reddit** node (`kilasflow.reddit`) that creates, gets, lists, searches
  and deletes posts; creates, lists, replies to and deletes comments; reads
  the signed-in profile (identity, karma, preferences, trophies), subreddits
  (about, rules, trending, by keyword) and users (about, overview,
  submissions, comments, gilded). Listings page with Reddit's `after` cursor
  up to the limit, a `429` is retried after the reset Reddit's rate-limit
  headers name, and a refusal carries Reddit's own message. It signs in with
  a new `redditOAuth2Api` credential, connected with **Connect** against a
  Reddit web app of your own; requests go only to `oauth.reddit.com`, through
  the outbound guard, with a User-Agent that names KilasFlow. n8n's
  `n8n-nodes-base.reddit` (version 1) imports onto it and exports back; an
  image post, the profile's blocked users, friends and saved items, and any
  parameter the node does not read import as a placeholder with a blocking
  issue that names them.
- **Send and Wait for Response** on the Telegram node (`pack.telegram`,
  message `sendAndWait`), n8n's operation of that name. The node sends the
  chat its message in Telegram's Markdown with one row of link buttons —
  Approve, or Decline and Approve (n8n's `✅ Approve` / `❌ Decline` defaults,
  or the labels the node sets), or one button to a free-text page — then
  parks the run on that page exactly as Gmail's send and wait does: the
  links are the wait's own single-use `/form-waiting/<token>` address,
  opening a link records nothing, the answer is a POST, and the run resumes
  with n8n's `{data: {approved, respondedAt}}` or `{data: {text,
  respondedAt}}`. The wait limit (`options.limitWaitTime`) and
  `appendAttribution` work as Gmail's do. The pack marks the operation
  *native*: a pack embedded in the binary may now leave one operation to
  the server's own Go, installed on the routing interpreter for exactly that
  node type, resource and operation, and a pack loaded from a directory
  (request or module pack, or checked by the pack linter) that declares one
  is refused. The server refuses to start if a pack declares a native
  operation it installed no handler for, and a native operation chosen
  through an expression in the resource or operation fails asking for fixed
  values. A message Telegram cannot parse as Markdown (an unpaired `_`, `*`,
  backtick or `[`) is resent once as plain text. n8n's Telegram send and wait
  now imports ready (credentials aside) and exports back; a custom form,
  n8n's **Approve Within Chat**, and a send and wait on the Telegram tool
  import as blocking, and the node refuses the same when the workflow is
  validated. Approve Within Chat keeps `chatApproval` and `approverIds` on the
  imported node, so it stays refused until switched off (the editor shows the
  switch) rather than activating with link buttons anyone in the chat can
  press.
- An **Execution Data** node (`kilasflow.executionData`) that tags the run it
  is part of with up to 10 key/value pairs — a customer, an order, a ticket —
  each key up to 50 characters and each value up to 255, n8n's limits. Values
  are expressions resolved per item, the last item's value wins, and the
  items pass through unchanged. The pairs are kept with the execution (and
  deleted with it, by retention and by a tenant purge), returned as
  `customData` by `GET /executions` and `GET /executions/{id}`, and
  filterable with a repeatable `GET /executions?customData=key=value` (or a
  bare `key` for any value), always within the caller's tenant. The
  executions list shows them as chips and takes a custom data filter; the
  run's page links each pair to the other runs tagged with it. n8n's
  `n8n-nodes-base.executionData` (versions 1 and 1.1) imports onto it and
  exports back. Unlike n8n, an eleventh key or an invalid resolved key fails
  the node instead of being dropped silently, and `$execution.customData`
  cannot be read inside the run.
- Three more credential types an HTTP Request signs with in *Predefined
  Credential Type* mode, under n8n's IDs, so n8n templates that use them
  import as runnable: `googleOAuth2Api` (Google sign-in under the scopes you
  list; Connect refuses to start with none), `googleAdsOAuth2Api` (Google
  sign-in under `adwords`, plus the developer token sent as the
  `developer-token` header unless a request sets its own) and
  `wooCommerceApi` (a store's consumer key and secret as basic auth, over
  `https` only, to the store's own host). A credential-type default header
  drawn from an empty field is no longer sent.
- Remove Duplicates can drop items that earlier executions of the workflow
  already let through (n8n's **Remove Items Processed in Previous
  Executions**), by new value, by a number higher than any before or by a
  later date, per node or shared by the workflow, and can clear that history.
  The history is kept in the database as SHA-256 digests, so it holds across
  runs and replicas, and two runs seeing the same value at once let it through
  once. n8n workflows using these operations now import without a blocking
  issue. Boot applies migration `000053_dedupe_history`, which only adds the
  `dedupe_keys` and `dedupe_marks` tables.
- An HMAC Signature credential can sign the whole request: with *Signed
  Content* set to *Method, path, query and body*, the caller signs
  `<timestamp>\n<METHOD>\n<path?query>\n<body>`, so a signature opens one
  address and suits reads and empty bodies. *Body* stays the default, so
  existing credentials and senders are unchanged.
- n8n import takes `workflowIds`, a map from n8n workflow IDs to KilasFlow
  workflows, so a set of workflows that call each other can be moved
  together: an Execute Workflow node or AI workflow tool that calls a mapped
  ID imports calling the KilasFlow workflow, without a blocking entry. The
  convert (paste) endpoint takes the same map.
- The n8n import dialog maps called workflows: once a file, URL or paste is
  given, it previews the document through `POST /api/v1/workflows/convert`
  and lists, under **Called workflows**, each n8n workflow ID that an Execute
  Workflow node or AI workflow tool calls, with the nodes that call it and a
  picker of this workspace's workflows. Each pick previews again and is sent
  as `workflowIds` on import (at most 200). The convert response gains
  `workflowReferences`, those IDs with the KilasFlow workflow the request's
  map sends each to.
- The Text Classifier can send text that fits none of its categories to an
  extra Other output after them (Options > When No Clear Match), as n8n's
  "Output on Extra 'Other' Branch" does: the model may answer other, and the
  item goes down that branch. An n8n classifier with that option imports with
  the branch and the connection on it, where before the branch was dropped
  and the node it led to was left with no input.
- A Microsoft Excel 365 node and a `microsoftExcelOAuth2Api` credential
  connected with your own Entra app: list workbooks and sheets, add a sheet,
  read a sheet's or a table's rows, read a table's columns, look rows up and
  append rows to a sheet or a table, in the signed-in account's OneDrive.
  n8n's Microsoft Excel node (versions 1 to 2.3) imports onto it; the
  operations it lacks import as the placeholder.
- **Hacker News node.** `kilasflow.hackerNews` searches Hacker News by keyword
  and item kind, or reads one item (with its comments when asked) or one user,
  through the public search API with no credential. n8n's Hacker News node
  (version 1) imports onto it with its own parameters and exports back as it
  came, so templates that read Hacker News no longer need replacing.
- A Notion node, signed with the existing `notionApi` credential (an internal
  integration's secret): create, read, query and update database pages (with
  a manual or JSON filter, sorts, and paging to the limit or every result),
  create, read, trash and search pages, read, list and search databases, and
  list a block's children (optionally nested, at most 10 levels deep) or
  append text blocks. Simplify outputs each page's plain property values;
  off, Notion's whole answer. It speaks Notion API version 2026-03-11, reads a
  database ID as before and queries its data source, waits out a 429 for the
  `Retry-After` Notion gives, and names Notion's own error message. n8n's
  Notion node (versions 2 to 2.2) imports onto it; version 1, an OAuth2
  sign-in, the user resource, and any property type, block type, filter or
  option the node would not honour import as the placeholder with the reason.
- A **Google Tasks** node (`kilasflow.googleTasks`) and its AI Agent tool
  (`kilasflow.googleTasksTool`) create, read, list, update and delete the tasks
  of a Google Tasks list over a new `googleTasksOAuth2Api` credential (scope
  `tasks`). n8n's `googleTasks` and `googleTasksTool` nodes import onto them
  with their parameters as written, leaving only the credential to attach. A
  due date keeps the day it was written on, Get Many pages up to its limit or
  through every page, an update leaves a field that comes out empty as the
  task has it, and an update's After Task moves the task among its siblings
  once the fields are saved. On the tool, the operation and the fields it sends stay the
  author's; the model fills their values.
- A Vector Store Retriever node (`kilasflow.retrieverVectorStore`) that
  hands a store in Retrieve mode to the Question and Answer Chain, which now
  has an optional retriever input. With a retriever attached, the chain
  searches the store with each item's question, answers from the Top K
  documents found (4 by default, at most 100) and no longer reads the item's
  context field; without one it reads that field as before. n8n's
  `retrieverVectorStore` (version 1) and its `ai_vectorStore` and
  `ai_retriever` edges import and export, so n8n's retrieval-QA templates run
  here.
- A Google Analytics node reads Google Analytics 4 reports through the
  Analytics Data API, with the metrics, dimensions, date range presets
  (counted in the workflow's time zone), filters, ordering and paging of
  n8n's version 2 node. n8n templates that use it import ready, needing only
  a `googleAnalyticsOAuth2Api` credential. Universal Analytics, which Google
  has switched off, and the User Activity resource import as placeholders
  that say why.
- **An Airtable tool for the AI Agent.** `kilasflow.airtableTool` offers the
  Airtable node to an agent, running the node itself with its token. You
  choose the base, the table, the operation and the output layout, and on a
  create, update or upsert the columns, mapped by hand; Typecast, Update All
  Matches and Ignore Fields From Input stay yours too. The model fills the
  rest through `$fromAI`: a column's value, a record ID, a search's formula,
  sort, view, fields and limit. A `$fromAI` or an expression in one of your
  choices, or automatic mapping on a write, is refused when the node is
  validated and again before anything is sent to Airtable. n8n's
  `airtableTool` now imports onto it and exports back at its version;
  each choice left to the model imports as blocking on its own field.
- Three more nodes have an AI Agent tool form: Date & Time
  (`kilasflow.dateTimeTool`), Slack (`kilasflow.slackTool`) and Supabase
  (`kilasflow.supabaseTool`), each running its node's every operation. n8n's
  `dateTimeTool` (version 2), `slackTool` (versions 2 to 2.5) and
  `supabaseTool` import onto them ready, leaving only the Slack or Supabase
  credential to attach, and export back. What kind of call each makes stays the
  author's and the model fills values: the Date & Time operation; Slack's
  resource, operation, Send Message To, message type, bot name and bot photo;
  Supabase's table, schema, filter mode, each condition's column and
  comparison, a string filter's text, the order a read returns and the columns
  a write sends. A Supabase write cannot map its columns from the agent's
  input, and a tool's Update or Delete refuses a like or ilike pattern made
  only of wildcards, which would write every row. A Slack tool's message goes
  only to the kind of target the author chose (no member ID or `@name` as the
  channel, no channel ID or `#name` as the member), and a search the author
  confined to channels refuses a query that names others with `in:` or
  `-in:`. The Date & Time tool answers the model with its result alone, and
  an operation it does not run is a blocking import issue rather than the
  current date.
- **The community MCP client imports.** n8n's community
  `n8n-nodes-mcp.mcpClientTool` now imports onto the MCP Client Tool instead
  of a placeholder. A List Tools node and an Execute Tool node on one agent
  and one server become one tool that offers the server's tools, with the
  listing imported switched off; an Execute Tool with a fixed tool name offers
  only that tool. A command-line (stdio) server stays blocking, since
  KilasFlow never starts a process for a workflow; an SSE or HTTP server is
  blocking only until you set its Server URL, which the n8n credential held.
  A List Tools node alone, fixed tool arguments and the prompt and resource
  operations import as blocking.
- **Sentiment Analysis routes by category.** Version 2 of
  `kilasflow.sentimentAnalysis` has one output per category in Options >
  Sentiment Categories (a comma-separated list, "Positive, Neutral, Negative"
  by default, at most 16), sends each item to its category's output with a
  `sentimentAnalysis.category` field, and takes Include Detailed Results
  (`strength` and `confidence`), Enable Auto-Fixing and a system prompt with
  `{categories}`. n8n's Sentiment Analysis imports onto it, so a template that
  wires a node to each sentiment output imports and runs instead of failing on
  the outputs after the first, and exports back at n8n's version 1 (which runs
  items in order, as this server does) with its wires and options. A custom
  category list now imports instead of being refused, and a trailing comma
  whose blank output has no wire is dropped and reported as lossy. Enable
  Auto-Fixing absent means off in n8n and on here, so it imports as off and
  exports as on when unset. Continue (using error output) routes an item whose
  model call failed to the error output and the rest to their categories. A
  blank system prompt sends the default one. New nodes get version 2; version
  1, with its one output, is unchanged for the workflows saved with it.
- The **Google Sheets** node creates and deletes spreadsheets (Document:
  Create with a title, starting tabs, `locale` and `autoRecalc`; Delete
  Document through Google Drive) and adds and deletes tabs (Sheet: Create with
  a title, hidden, right to left, ID, position and color; Delete Sheet). n8n's
  Google Sheets nodes (4.x) that do so import without a blocking entry. The
  Google Sheets AI Agent tool does not offer these.
- **Extract From File** has a **RAW data** option (`rawData`) for its XLSX,
  ODS and detect-per-file reads: each cell comes out as the value it stores,
  typed, as n8n's RAW Data gives it: a number (a percentage as its fraction) as
  a number, a boolean as `true` or `false`, a date as its spreadsheet serial
  number (2 July 2026 is `46205`) and an ODS time as a fraction of a day. A CSV
  file's text is read as it is either way. n8n's `rawData` option now imports
  from Spreadsheet File and Extract From File instead of blocking, and goes
  back out among n8n's options. A date-time's clock is read as written, with
  any offset after it left aside. The XLSX reader now places each cell by its
  reference, so an empty cell a workbook leaves out of the file no longer
  shifts the cells after it into the wrong column, and a cell repeated or out
  of order lands in its own column; a header cell left out before a later one
  names its column `__EMPTY`, `__EMPTY_1` and on, as n8n's reader does, and
  so does a styled header cell written with no value; columns left of the
  sheet's first used column make no field. A
  workbook or ODS table whose records would hold more than 5,000,000 fields
  (a header far to the right over many rows) is refused before they are built.
- **Extract From File** reads ODS spreadsheets (operation `ods`, the first
  sheet, one item per row). n8n's Extract From File imports its ODS read, and
  its XML read as the text read that it is; an XLS read is blocking with what
  to save the file as. The legacy Spreadsheet File node's ODS read imports too.
- A **KilasFlow** node (`kilasflow.kilasflow`) that manages the workspace the
  workflow belongs to: Workflow Get Many (filtered by active state, every one
  of a list of tags, and a name it contains), Get, Activate and Deactivate;
  Execution Get Many (by workflow and status), Get (with its run data on
  request) and Delete. It needs no credential and makes no HTTP call, and it
  cannot reach another tenant: an ID from one reads as not found. Activation
  runs the API's own checks and trigger registration, and the workflow's
  publish history names the run (`actorKind` `workflow`); a run that
  deactivates its own workflow finishes on the revision it started with.
  Delete removes finished executions only, as the API does. Return All stops
  at 1,000 matches and a limit at 250. Workflow create, update and delete are
  left out on purpose: a run has no caller behind it to check. n8n's n8n node
  (version 1) imports onto it, its `n8nApi` credential left behind with a
  note, its request options dropped by name, and a workflow it names by n8n ID
  blocking until set or mapped (`workflowIds` now lists those too); the
  Audit, Credential, Project and User resources and workflow create, update,
  delete and Get Version stay placeholders with the reason.
- **A public chat.** The Chat Trigger (`kilasflow.chatTrigger`) can be made
  public: while its workflow is active it answers at
  `/webhook/<route>/chat`, as a hosted chat page (`hostedChat`) or as an
  endpoint a chat widget on your own site posts to (`webhook`). It takes n8n's
  parameters and speaks n8n's chat protocol, so a chat or widget moved from
  n8n keeps working: `sendMessage` and `loadPreviousSession`, JSON or
  multipart with files (stored under the run as `data0`, `data1`, … with a
  `files` summary), answered when the workflow finishes (the first item of the
  last node that ran, or `{}` when it put out none, as n8n answers, so a
  guardrails step after the agent has the final word), from a Respond to
  Webhook node, or streamed as newline-delimited
  `begin`/`item`/`end` chunks of the workflow's AI Agents only.
  Authentication is none, basic auth (a realm per chat), or
  `kilasflowUserAuth`: a person signed in to the chat's workspace (who
  reaches the workflow as `user`) or an embed session allowed to run the
  workflow. Earlier messages can be shown from the memory wired into the
  trigger's new Memory input, read with no run, or by a run of the workflow.
  Every limit is the server's: a 128-character session id, 16 KiB of text,
  4 KiB of metadata, ten files held to an allow list by declared and sniffed
  type, the webhook body limit, rate limit and queue bound, 30 messages a
  minute per caller network by default (`webhook.chat_caller_per_minute`,
  checked before the workspace's allowance so a network past its share spends
  none of it; raise it or turn it off behind a reverse proxy, where every
  visitor shares one address), and at most four memory reads in flight per
  workspace (a visitor's read runs no DDL and cannot tell a missing Redis key
  from one of another type). The hosted page runs only the chat widget's
  script under a per-response nonce and Trusted Types, with the author's text
  passed as data; a chat behind KilasFlow sign-in is framed only by this
  instance and origins listed by name. A chat's allowed origins decide which
  sites may send it messages at all, not only which may read the answers: a
  message (JSON or multipart) whose `Origin` the list does not name, `null`
  included, is refused with `403` before it is counted, reads history or
  runs. The instance's own page always may send, and a caller with no
  `Origin` (a server, `curl`) is held to the chat's Authentication instead.
  The instance's own origin is `server.public_url`'s when set, otherwise the
  request's scheme and `Host`: behind a proxy that rewrites `Host` (nginx
  without `proxy_set_header Host`, Vite's `changeOrigin` under `make dev`)
  set `server.public_url`, or the hosted page of a chat with a list is
  refused.
  See [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md).
- **Respond to Chat.** A new node, Respond to Chat
  (`kilasflow.respondToChat`), sends a message into the chat that started the
  run, and the Chat Trigger's response mode **Using Respond to Chat nodes**
  (`responseNodes`) answers through it, with n8n's keys (`message`,
  `operation` `send` or `sendAndWait`, `options.memoryConnection`, and the
  first version's `waitUserReply`). Each message reaches the chat as one
  `begin`/`item`/`end` in the streaming format, read from the run's record
  (again about once a second while the run works, reading only the node runs
  that sent something, so a "one moment" message arrives before a slow step
  ends, and what was said is still sent when the chat times out); a workflow
  with the node saves its progress as it goes even with
  `saveExecutionProgress` off. A node that waits pauses the run until the visitor's next
  message in the same session, which becomes its output (`$json.chatInput`,
  `user` being whoever replied); nothing else resumes it (the resume URL
  answers `404`), and in a chat behind a sign-in the session belongs to the
  signed-in account (for an embed session, to the host's user it was minted
  for), so another account's or customer's message with the same `sessionId`
  starts its own run. A message while the session's run is still answering
  (queued, running, or waiting on a Wait node or a form, within the chat
  timeout of the previous message), or racing another for one wait, is
  refused with `409` rather than starting a second run; a reply is admitted like a new message (`503` while the
  server stops, `429` with the workspace's queue full), and an unreadable
  session is `503`, never a second run. A message with files is `415` while
  the run waits, and a wait unanswered after 24 hours (`limitWaitTime` is not
  read) fails the run, so the session's next message starts a new one. The
  `sessionId` is the only key to a conversation: choose one nobody can guess.
  With the memory option the message is stored in the wired memory as the
  AI's turn, in the chat's session even after an AI Agent. A node outside
  such a chat, a wait inside a called sub-workflow, in a retry
  or in a run a session loaded by hand, and a reply type other than free text
  are refused, by name. See
  [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md#respond-to-chat).
- **Svelte components for embedding.** `sdk-svelte/` (`@kilaslab/flow-svelte`,
  Svelte 5) mirrors the React and Vue wrappers: `<KilasFlowEditor>` and
  `<KilasFlowExecutions>` over `mountWorkflowEditor` and `mountExecutions`,
  the mount options as props, a callback prop for every editor event,
  `refreshSession`, and `save()`, `run()` and `focusNode(id)` through
  `bind:this`. It carries the same shared core (`make wrappers-core-check`),
  runs in CI's wrappers job (`make flow-svelte-check`,
  `make flow-svelte-package-check`) and publishes from its own
  `flow-svelte-vX.Y.Z` tag through the release workflow's `flow-svelte` job.
- **Brand nodes draw the service's own logo, and every node icon is sharper.**
  Supabase, Gmail, Google Sheets, Calendar, Docs and Drive, Gemini, OpenAI,
  Anthropic, Postgres, MySQL, Redis, Telegram, WhatsApp, Discord, GitHub and
  the rest of the 29 services with a logo under a licence this project can
  ship now show that logo on the canvas, in the node picker and in the
  inspector, instead of a generic glyph; an app's tool and trigger variants
  draw the same logo. One-colour logos keep their brand colour (a near-black
  one is drawn in the theme's text colour so it stays visible on the dark
  theme); Gemini, Claude, Mistral, Hugging Face, Cohere and Azure keep their
  full colours. On a step or trigger tile the picture is now drawn straight on
  the tile at half its width instead of small inside a tinted badge, and lucide
  glyphs use a lighter stroke so their detail reads at that size. Logos come
  from Simple Icons (CC0) and Lobe Icons (MIT); see
  `third_party/brand-marks/PROVENANCE.md`. Slack, LinkedIn, Outlook, Pinecone,
  OpenWeatherMap and SerpAPI keep their glyph for now.
- **Extract From File detects CSV or XLSX per file, and the legacy Spreadsheet
  File node's default read imports.** `kilasflow.extractFromFile` has a new
  `auto` operation that reads each item's file as CSV (`.csv`, `.txt`; `.tsv`
  with tabs) or XLSX from its media type and name, and fails the item, naming
  what it saw, when the two disagree, say neither, or name a format it does not
  read such as `.xls` or `.ods`. A new `delimiter` parameter sets the CSV
  column separator (one character or `\t`; an expression is read per item).
  n8n's `spreadsheetFile` reading with autodetect, which five of the most-viewed
  templates use, now imports onto it instead of a placeholder, its `delimiter`
  option carries across (also from n8n's Extract From File), and the node
  exports back as the legacy node reading with autodetect. Writing XLS stays
  refused. A delimiter the node cannot read with, and read options it does not
  implement (`headerRow` off, `fromLine`, `sheetName` and the like), now block
  an imported n8n Extract From File as they already refused the legacy node;
  `includeEmptyCells` on carries, since the native readers always give an empty
  cell as `""`. A workbook part that unpacks past 128 MiB fails the item rather
  than inflating into memory, and a file name's query or fragment
  (`report.csv?v=2`) no longer hides its extension.
- **HTTP Request sends a binary file as its body and builds its query and
  headers from a JSON expression.** `bodyType: binary` streams the item's
  binary property (`inputDataFieldName`, default `data`) as the whole body,
  typed by its media type unless a header sets one and bounded by
  `binary.max_bytes`. `specifyQuery: json` and `specifyHeaders: json` take a
  JSON object or an expression returning one, resolved per item, in the node
  and in the HTTP Request Tool; a list in the query is written as
  `queryParameterArrays` says (indices, n8n's default, or brackets or
  repeat), and a nested object fails the item. In the tool, a `$fromAI`
  value spliced into JSON text (query, headers or a JSON body) stays a value:
  it is escaped into the string the template put it in, and a template whose
  model value could add, drop or rename a key, or set an unnamed header, is
  refused. n8n's `contentType: binaryData` and
  expression-built `jsonQuery` / `jsonHeaders` now import runnable with
  their `queryParameterArrays` option, and
  `allowUnauthorizedCerts` imports with a note instead of blocking: requests
  still verify certificates.
- **Seven more credential types an HTTP Request can sign with.** n8n
  templates that set Predefined Credential Type to `todoistApi`,
  `googlePalmApi`, `virusTotalApi`, `supabaseApi`, `zendeskApi`, `notionApi` or
  `cloudflareApi` now import as a credential to create instead of a blocked
  node. Six are new types and `supabaseApi` is the Supabase Vector Store's,
  which an HTTP Request now signs with exactly as that node does. Each keeps
  n8n's ID and field keys, signs the way its service reads the secret (Zendesk
  as `<email>/token` basic auth; Supabase in `apikey`, and as a bearer token
  only for a legacy JWT key; Notion with `Notion-Version: 2022-02-22`, n8n's
  default, only when the request names none; the Gemini key in
  `x-goog-api-key`), has a test (Cloudflare's accepts a user or an
  account-owned token), is held to its service's host (a Supabase project's
  own host, a Zendesk account's own subdomain) and is never sent over plain
  `http://` except to `localhost` or a loopback address. That last rule now
  holds for the Supabase Vector Store too.
- **Microsoft Outlook node.** `kilasflow.microsoftOutlook` reads and sends
  mail through Microsoft Graph: message get, get many (filters, search, a limit
  or Return All, paged along Graph's next link and bounded at 100 pages),
  update, move, delete, reply (to the sender or to everyone) and send with
  attachments; draft create and send; folder and folder-message listing; and
  attachment download into binary storage, a file at a time up to
  `binary.max_bytes` each, naming the item and link attachments it skips under
  `skippedAttachments`. A new `microsoftOutlookOAuth2Api` credential signs in
  with Connect through the Microsoft identity platform, under the credential's
  own tenant and app registration, always asking for `offline_access`,
  refreshes its token there, and is held to `graph.microsoft.com`; it can act on
  a shared mailbox. A reconnect, for any Connect credential, that signs in as
  another account and brings no refresh token no longer keeps the previous
  account's; a generic `oAuth2Api` credential, whose account is never known,
  drops the stored refresh token on such a reconnect but stays connected on
  its new access token. n8n's Microsoft Outlook node imports onto it (version 2 and 2.1 as
  written, version 1 rewritten where it reads the same); other sign-ins,
  resources, operations and options import as the placeholder with the reason
  named.
- **LinkedIn node and n8n import.** `kilasflow.linkedIn` publishes a post as a
  member or an organization through LinkedIn's Posts API: text, an article link
  with an optional uploaded thumbnail, or an image from the item, uploaded
  through the Images API to an address that must be https on linkedin.com or
  licdn.com. It returns the new post's URN as n8n does. A new
  `linkedInOAuth2Api` credential holds a pasted member access token, confined
  to LinkedIn's hosts. n8n's `n8n-nodes-base.linkedIn` version 1 imports onto
  it under its own parameter names; another resource, operation, media
  category or additional field imports as the blocking placeholder, and an
  article with no Original URL, an organization post naming no organization or
  an unknown visibility blocks activation. Each imported node notes that the
  token is pasted, with the scopes it needs, and expires after about 60 days.
- **Read/Write Files from Disk node, off by default.** `kilasflow.readWriteFile`
  reads the files a path or a pattern (`*`, `?`, `[abc]`, `**`) matches into
  binary data, one item each, and writes an item's binary data to a file,
  optionally appending. It runs only when the operator sets the new
  `files.root` (`KILASFLOW_FILES_ROOT`, empty by default); without it a run
  fails naming the setting. Each tenant works in `<files.root>/<tenant id>/`,
  a leading `/` meaning that folder; `..` and symbolic links that lead out
  (into another tenant's folder included) are refused through Go's `os.Root`
  opened on the tenant's folder. `files.root` may not be, contain or sit
  inside another data folder (`binary.root`, `sql.sqlite_root`, the
  database's folder, `code.cache_dir`, the sidecar's folders, `packs.dir`),
  and deleting a tenant removes its folder (a new `files` purge step). As in
  n8n, `[ ]` and `( )` are literal unless `literalBrackets` is off, and a
  selector that matches nothing fails the item ("No file(s) found", n8n 1.1)
  unless the new `allowNoMatch` option is on. A selector has at most 32
  levels and a walk goes at most 32 deep. A read returns at most 1,000 files
  and 256 MiB per item, with `fileType` beside `mimeType` and `fileSize` as a
  number of bytes (n8n's is a text size), and a file read, written or
  appended to is at most `binary.max_bytes`, concurrent appends included.
  n8n's `readWriteFile` (versions 1 and 1.1) now imports onto it, with a
  non-blocking note that the server needs `files.root` and version 1 setting
  `allowNoMatch`; an option of the other operation is dropped and reported, an
  unknown option or operation imports as the placeholder, and a fixed `{a,b}`
  selector (or `(a|b)` with `literalBrackets` off) is blocked on
  `fileSelector`.
- **YouTube node.** `kilasflow.youTube` reads channels; creates, reads, lists,
  updates and deletes playlists; adds, reads, lists and deletes playlist items;
  reads, searches, updates, rates, deletes and uploads videos; and lists video
  categories through the YouTube Data API v3, signed in with a new
  `youTubeOAuth2Api` Google OAuth2 credential (n8n's type name). Listings page
  through `nextPageToken` for limits above 50 and Return All; an upload sends
  an item's binary field from the run's binary store with YouTube's resumable
  upload, resending what YouTube did not keep and resuming from what the
  session has after a server error or dropped connection (with capped
  exponential backoff and a bounded number of retries), and refuses a session
  on another host. Updates send only the parts they have something for, and a video
  update that sets a status field reads the video first and keeps the status
  settings it does not name, so its privacy is never reset. n8n's YouTube node
  (version 1) imports onto it with n8n's defaults written down and exports back
  in n8n's shape; channel update, banner upload and any member a collection
  does not apply import as the blocking placeholder, and a video update with no
  category imports with a blocking issue on `categoryId`.
- **Pinecone vector store.** `kilasflow.vectorStorePinecone` inserts, searches
  (Get Many), serves a Vector Store Tool (retrieve) and answers an agent
  directly (retrieve as tool) against a Pinecone serverless index over its REST
  API, with a new `pineconeApi` credential (API key, held to `api.pinecone.io`
  and index hosts under `pinecone.io`). The index host comes from describing the
  index and is refused unless it is an `https` host under `pinecone.io`.
  Namespaces, clearing a namespace before an insert, and a metadata filter on
  search are supported; upserts go at most 100 vectors and under 2 MB a request,
  and a search returns at most 100 matches; a record whose metadata is over
  Pinecone's 40 KB fails the insert before a namespace is cleared. n8n's
  Pinecone Vector Store imports at versions 1 to 1.3 in its insert, load,
  retrieve and retrieve-as-tool modes and exports at 1.3 (the tool named by the
  node from 1.3, by `toolName` before); the metadata filter follows n8n's
  precedence, rows over JSON; update mode and options with no counterpart are
  reported by name. Get Many items carry a top-level `id`
  that n8n's do not.
- **Supabase Vector Store.** `kilasflow.vectorStoreSupabase` keeps
  documents in a table of your Supabase project through its REST API: insert
  writes rows (content, metadata, embedding) in batches of 500, and Get Many,
  Retrieve (for a Vector Store Tool) and Retrieve as Tool (for an AI Agent)
  search through the project's match function (`match_documents` by default),
  with a metadata filter, a limit and the option to leave metadata out. A new
  Supabase credential (`supabaseApi`: project URL and service role or secret
  key) is sent only to the project's own host, on every call and redirect, and
  a refusal fails with Supabase's message and never the key. A table or
  function name that is not a plain identifier is refused before any call.
  n8n's Supabase Vector Store imports from versions 1 to 1.3 and exports back;
  update mode imports as a placeholder.
- **Summarization Chain imports from n8n and chunks long text.** Version 2 of
  `kilasflow.chainSummarization` writes one summary per item from the item's
  text values (or a text you name) or from a Default Data Loader on its
  document port, splits long text with its own chunk sizes or a Text Splitter
  sub-node, and summarizes by map-reduce, refine or stuff with prompts you can
  set (`{text}`, `{existing_answer}`). Map-reduce collapses summaries that do
  not fit one combine prompt in groups that do, so one item costs fewer than
  four model calls per chunk. The summary lands
  under `response` (or `output`, as n8n 2.1 writes it) as both `text` and
  `output_text`, the fields n8n's methods answer, and
  an item may split into at most Max Chunks chunks (100 by default, 1000 at
  most), refused before any model call. n8n's Summarization Chain 1, 2 and
  2.1 import onto it, document-loader mode included, with their methods and
  prompts; binary input stays refused, and prompts or settings that cannot be
  honoured are named on import. Version 1 of the chain is unchanged.
- **Gmail sends a question and waits for the answer.** The Gmail node's
  Send and Wait for Response (n8n's `sendAndWait`) mails one recipient the
  message with links to the run's own hosted page and parks the run until they
  answer: an approval (approve only, or approve and disapprove) resumes it
  with `{data: {approved, respondedAt}}`, free text with
  `{data: {text, respondedAt}}`, n8n's shapes. The links are the wait's own
  single-use `/form-waiting/{token}` page; opening one records nothing, and
  only the page's button does, so a mail scanner fetching the links cannot
  answer for the recipient. A second answer is refused, a page accepts only
  the choices it offers, and a form trigger's submitter is never sent on to
  it. `options.limitWaitTime` holds the wait as a timer that passes the input
  items on at the limit. With no limit, where n8n waits for ever, the wait
  lasts the longest one may here, seven days, and a mail still unanswered
  then fails the run by name. The node refuses before sending anything when
  the server has no public URL (the links would name no server) and inside a
  called sub-workflow (which cannot wait), so no mail goes out with links
  nobody can answer. n8n's node imports and exports with its own names;
  a custom form, and a send and wait on the Gmail tool, import as blocking.
- **The Gmail Trigger starts runs with the whole message.** Each new message
  is fetched and emitted as the Gmail node's Get emits it: simplified by
  default, Gmail's own message with every part when Simplify is off, rather
  than only its id and threadId. `options.downloadAttachments` stores each
  attachment as a binary property when the run starts.
- **Respond to Webhook answers with a file.** A new Binary file choice sends
  the first item's file, picked automatically or by binary property name, with
  its type and file name as `Content-Type` and `Content-Disposition` unless the
  node's headers set them (always `attachment`, with the name when the file has
  one). Only the file's reference is published and kept with the run; the
  webhook handler streams the bytes from binary storage, so a split API and
  worker deployment answers with the same file as long as `binary.root` is
  storage both processes share. A run without binary storage, or whose item
  does not carry the file, fails with a reason; a webhook process without it
  answers a generic `503`, and one that cannot read the file a generic `500`,
  logging the reason with the execution id.
  n8n's `respondWith: binary` (automatic or a named `inputFieldName`) now
  imports instead of blocking, and exports back; `jwt` still blocks.
- **Google Calendar and Google Docs tools for the AI Agent.**
  `kilasflow.googleCalendarTool` and `kilasflow.googleDocsTool` offer the
  Google Calendar and Google Docs nodes to an agent, running the nodes
  themselves with their credentials. You choose the resource and the
  operation; on a Calendar call, also whether an update changes one
  occurrence or the whole series, the Additional Fields, Update Fields and
  Options objects themselves, Reminders, Conference Data, whether attendees
  are added or replaced, whether Google sends updates, whether and how the
  event repeats (the RRULE and repeat fields), its visibility and what its
  guests may do, and on an update the Attendees list, which replaces the
  guests, so the model adds guests through Attendees (add or replace)
  instead; and on a Docs update, each edit's kind, object and place, whether
  a replacement matches case, the text a replace-all looks for and the span a
  delete removes. The model fills the rest through `$fromAI`: the calendar,
  the event, its times, title, description, place and the addresses invited
  and the window a read covers, or the document, the text an insert writes, a
  replacement's new text and the index it inserts at. A `$fromAI` or an
  expression in one of your choices is refused when the node is validated and
  again before anything is sent to Google. A Calendar tool call that changes
  one occurrence (an update of an occurrence, or a delete) reads the event
  first and refuses a recurring series' own ID, which would change every
  occurrence. n8n's `googleCalendarTool` and `googleDocsTool` (version 2;
  n8n's version-1 Docs node is not a tool) now import onto them and export
  back at the version they came in; each choice left to the model imports as
  blocking on its own field, and whatever the Calendar and Docs nodes do not
  run imports as the placeholder with the same reason as theirs. A
  `postgresTool` at version 1, which n8n never published as a tool, now
  imports as blocking on its version.
- **Embeddings from Azure OpenAI, Cohere, Mistral and Hugging Face.** Four
  embeddings sub-nodes call their provider's own API, where the Embeddings
  node only spoke OpenAI's `/embeddings`: Embeddings Azure OpenAI (a
  deployment on your resource, the key in `api-key`), Embeddings Cohere
  (`/v2/embed`, 96 texts a call, stored text as `search_document` and a
  search as `search_query`), Embeddings Mistral Cloud and Embeddings Hugging
  Face Inference (a model's feature-extraction pipeline, or an Inference
  Endpoint of your own, once its host is in the credential's Allowed
  domains). Each batches its texts (Mistral also by length, under its token
  limit), honours the model it names with n8n's default when it names none,
  and reports a provider's refusal with its status and message, never the
  key. A new Cohere node starts on `embed-english-v3.0`: Cohere retired the
  v2 embed models, n8n's default among them, on 2026-04-04, so an imported
  node on one is blocked until it names a v3 model. Three credential types
  arrive under n8n's IDs and fields, `cohereApi`, `mistralCloudApi` and
  `huggingFaceApi`, each scoped to its provider by default; Azure uses the
  existing `azureOpenAiApi`. n8n's `embeddingsAzureOpenAi`,
  `embeddingsCohere`, `embeddingsMistralCloud` and
  `embeddingsHuggingFaceInference` import onto them and export back
  unchanged.
- **Vector stores rerank their matches with Cohere.** A new Reranker Cohere
  sub-node (`kilasflow.rerankerCohere`: `modelName`, `rerank-v3.5` by default,
  and `topN`, 3 by default, on the existing `cohereApi` credential) plugs into a
  store's Reranker input. Every store (the built-in one, PGVector, Pinecone,
  Qdrant and Supabase) has a Rerank Results switch (`useReranker`); turned on in
  Get Many, Retrieve as Tool or Retrieve (through the Vector Store Tool), the
  store fetches its limit of candidates, sends their text to Cohere's
  `/v2/rerank` in one call at the credential's address, and keeps the top N,
  most relevant first, each with Cohere's score as `relevanceScore` beside the
  store's own score or distance. No candidates means no call; Cohere's refusal
  fails the node with its status and message, never the key; an answer naming a
  document that was not sent, or one twice, is refused. A store with the switch
  on and no reranker wired is refused when it is saved, naming its Reranker
  port; a reranker wired to a store with it off is refused naming the store
  and the fix, and the switch cannot be an expression. The reranker's
  `modelName` and `topN` may be expressions. A match with no text is sent as a
  single space, so it is still ranked. n8n's `rerankerCohere` imports onto the
  node and each store's `useReranker` and `ai_reranker` edge carry, where they
  were dropped before; an edge n8n ignored (the store's switch off) is dropped
  with a lossy note, and an expression switch is reported. Both export back
  unchanged.
- **Google Sheets signs in with a service account.** The Google Sheets node
  and trigger have a second Authentication choice, Service Account, backed by
  a new `googleApi` credential type (Google Service Account): the account's
  email, its private key (PEM, with `\n`-escaped line breaks, or the whole JSON
  key file) and an optional Workspace user to impersonate through domain-wide
  delegation. The server mints the access token itself with Google's JWT bearer
  grant, posts it only to `https://oauth2.googleapis.com/token` through the
  instance's outbound policy, asks for the least scope each call needs
  (`spreadsheets` for the node, `spreadsheets.readonly` for the trigger,
  `drive.metadata.readonly` for the spreadsheet picker) and keeps the token in
  memory, keyed by a hash of the private key, until shortly before it expires.
  The pickers work with it too, and its test mints a token and asks the Sheets
  API. An n8n Google Sheets node or trigger set to a service account now
  imports with only the usual unbound-credential issue and exports back as
  `authentication: serviceAccount`, and that includes a version 1 step, whose
  sign-in defaults to a service account. OAuth2 nodes are unchanged. A node is now
  asked at compile time only for the credential its Authentication shows,
  which also lets a Discord node set to a webhook compile without a bot
  credential.
- **Airtable node.** `kilasflow.airtable` creates, updates, upserts, gets,
  searches and deletes records through Airtable's REST API with a personal
  access token credential (`airtableTokenApi`, held to `api.airtable.com`).
  Writes go ten records a request with each record paired to its item, a
  refused batch is retried record by record so only the item at fault fails,
  search follows Airtable's page offsets up to a limit and a run reads at most
  100,000 records, requests to a base are paced across every run in the
  process, and a 429 is waited out a bounded number of times, after which the
  run sends nothing more to that base. The base, table and column pickers
  read the base's schema. n8n's Airtable node imports from versions 1, 2, 2.1
  and 2.2; an API key, OAuth2, the base resource and attachment downloads
  import as blocking with advice.
- **A loop may pass through a Wait, so a poll runs.** Ask a service, and while
  the answer is not ready, wait and ask again: the most common loop in n8n
  templates was refused as a cycle because it does not close onto Loop Over
  Items. The compiler now accepts any cycle that runs through a Wait, with the
  back edge drawn onto the Wait or onto the node before it, and the n8n import
  no longer reports such a loop as blocking. A cycle that skips the Wait is
  still refused, and so is a poll with a Merge on it, which would stop at the
  Merge on its second pass. Each pass runs the Wait again; a timed pause
  suspends the run to storage, so a slow poll holds no worker. Nothing counts
  batches here, so a poll may go round at most 100 times in one execution
  (afresh for each batch of a Loop Over Items around it, and with a disabled
  Wait counted too) and the next pass fails the run with a message pointing at
  a Schedule Trigger. A Wait that only throttles a Loop Over Items is not
  counted. The Wait's deadline is now read from the run's clock rather than
  the wall clock.
- **WordPress node.** `kilasflow.wordpress` creates, gets, lists, updates and
  deletes a site's posts and pages through its REST API (`/wp-json/wp/v2`,
  under a subdirectory install too), signing in with a new `wordpressApi`
  credential: the site URL, a username and an application password, sent as
  basic auth and held to the site URL's host. Get Many pages through
  `X-WP-TotalPages` for Return All and asks for no more than a limit needs;
  an ID that is not a whole number of at least 1 fails before any request
  (a menu order may be zero or below), and a refusal names WordPress's code
  and message with the password scrubbed from it. A create, update or delete
  that the site answers with a redirect is not sent on, since following it
  would turn the write into a read and report a change that never happened:
  the item fails naming where the site pointed and the site URL to set. The
  site URL must be `https://` unless the site is on this machine. Category,
  tag and author IDs are text fields that take comma-separated IDs or an
  expression, and a Template collection that is there is always sent, an
  empty one putting back the theme's default, as n8n does. n8n's WordPress
  node (version 1) imports with its defaults written down and exports back as
  it came, its picked ID lists becoming comma-separated text and lists again;
  OAuth2, the User resource, a field the node does not send, a switch that
  skips or may skip certificate checks (true, "true" or an expression) and
  the agent-tool form import as blocking, a create with no title blocks
  until one is set, and a post delete exports with a note that n8n's editor
  lists Delete for pages only.
- **GitHub node.** `kilasflow.github` works on a repository through GitHub's
  REST API, signing in with the `githubApi` credential (a personal access
  token, held to the credential's server host, `api.github.com` or a GitHub
  Enterprise Server's `/api/v3`): issues (create, comment, edit, get, lock),
  files (create, edit and delete as commits on a branch, from text or a binary
  field; get into a binary field or as GitHub's answer, reading a file over
  GitHub's inline limit through the raw media type; list a folder), the
  repository (get, its license, community profile, popular paths and
  referrers, and its issues and pull requests with filters), releases (create,
  delete, get, get many, update), pull request reviews (create, get, get many,
  update), a user's or an organization's repositories, and an organization
  invitation. The owner and repository take a name, a GitHub link in any form
  a browser shows, or an expression; a name or path part that could reach
  another route fails before any request. Listings follow the `Link` header
  for Return All up to 10,000 results and ask for no more than a limit needs;
  a next-page link or a redirect to another host is not followed, so the token
  reaches no other server, and a write answered with a 301 or 302 is not sent
  on. A refusal names GitHub's message with the token scrubbed from it, the
  time a used-up rate limit resets, the permission a token lacks, and for an
  edit made stale by another push (409) or a create over an existing file
  (422) what to do instead. n8n's GitHub node (versions 1 and 1.1) imports
  with its defaults written down: text owners and repositories and n8n's
  picker (list mode) become names, rows of labels and assignees lists, and the
  node exports back at 1.1 as it came; OAuth2 imports set to Access Token with
  a blocking issue to attach a token, a missing required field blocks until
  it is set, and a resource, an operation or a field the node does not send
  imports as the placeholder naming it.
- **Supabase node.** `kilasflow.supabase` creates, gets, lists, updates and
  deletes the rows of a table through a Supabase project's REST API
  (PostgREST), signing in with the `supabaseApi` credential the Supabase
  Vector Store uses (the key held to the project's host, sent as a bearer
  token too when it is a legacy JWT). Filters are built from conditions (eq,
  neq, gt, gte, lt, lte, like, ilike, is, full text with any of the four
  search functions) matching any or all of them, or written as a PostgREST
  query string whose `$1`, `$2` parameters go in as values, and only where a
  value goes; a column or value
  PostgREST would read as structure is quoted, and every part is
  percent-encoded. Rows are sent by auto-mapping the item, less the inputs to
  ignore, or column by column; a custom schema goes in the profile headers;
  the table name is read per item and must stay one path segment. Get Many
  pages a thousand rows at a time until a page comes back empty, so a project
  whose max-rows setting answers short pages is still read in full, and
  Return All fails past 100,000 rows. An update or delete whose filter
  chooses no row by any column, or filters an embedded resource, is refused
  rather than sent. Refusals name the
  table and the operation with PostgREST's code, message, details and hint,
  say an unknown table was not found (and when a custom schema is needed),
  and keep the key out; no redirect is followed. n8n's Supabase node (version
  1) imports with its defaults written down and exports back as it came;
  a node that signs in with OAuth2 keeps its project and asks for a
  `supabaseOAuth2Api` credential, with a blocking issue when it names no
  project, a missing table, select condition or write filter blocks until it is
  set, and an operation, filter mode, condition or search function the node
  does not send imports as the placeholder naming it. `supabaseTool` still
  imports as a placeholder.
- **Facebook Graph API node.** `kilasflow.facebookGraphApi` sends a GET,
  POST or DELETE to a Graph API node and edge, or to the API's root for a
  batch, on `graph.facebook.com` or `graph-video.facebook.com`, with the fields
  to return for a GET, query parameters as a list or as JSON, and for POST an
  item's binary file as a multipart upload streamed from the binary store, up
  to 25 MiB. It signs in with an access token credential (`facebookGraphApi`,
  held to those two hosts) sent as `access_token`, runs once per item, refuses
  `.` and `..` path segments, and fails an item with Graph's error (its codes
  as numbers) on a status outside 2xx. The token never reaches the workflow:
  it is taken out of a list's paging links and hidden anywhere else in an
  answer or an error. n8n's Facebook Graph API node imports from versions 1
  and 1.1, keeping each version's reading of a `%` in the path, and exports
  back at the version whose reading the node has; OAuth2 and
  `allowUnauthorizedCerts` import as blocking, and Continue on fail as lossy,
  because the error fields sit under the error item's `error` object rather
  than at the top of the item.
- **The node picker offers a vector store for the role it plays in a slot.**
  The "+" under an AI Agent's Tools slot now lists Postgres PGVector Store
  and Vector Store as "(as tool)", and the "+" under a Vector Store Tool's
  Vector Store slot lists them as "(retrieve)". Choosing one adds the store
  already in Retrieve as Tool or Retrieve mode, wired to the slot, with its
  embedding input drawn. A store is never offered in a mode that does not
  fit the slot, and the general picker still lists each store once.
- **An API endpoint can stream its AI answer as it is generated.** The
  new response mode *Streaming AI output as it is generated* answers with a
  server-sent event stream: a `delta` event with each piece of text an AI
  Agent or Basic LLM Chain produces, then one `done` event with the run's
  result shaped by *Response Data*, or an `error` event if the run failed.
  *Stream From Nodes* limits the stream to the AI nodes named, so a
  classifier or planning step can stay private, and a name that matches no
  node is refused on save. Deltas carry text only, never a node or model
  name; the stream stays open for the run (up to `execution.max_timeout`)
  rather than the 30-second response timeout, sends a keep-alive every 15
  seconds, and the generated OpenAPI document describes it as
  `text/event-stream`. Only the API Endpoint offers it: n8n's Webhook mode of
  the same name uses another wire format and stays refused. The Basic LLM
  Chain now batches its streamed tokens a few times a second, as the Agent
  already did, instead of one event per token.
- **A streaming endpoint keeps its text when the API and the workers run
  apart.** With separate API and worker processes on PostgreSQL, the API
  process used to hear only that an AI node produced text, not the text, so
  its callers got `done` alone. A delta's text now crosses on the
  live-event LISTEN/NOTIFY channel (split across notifications when long,
  kept in order), and the stream waits for the run's last deltas before it
  sends the result. If the worker dies mid-run and another worker recovers
  the run, the stream sends a `reset` event before the text starts again, so
  a caller does not show half an answer followed by the whole one. The
  `execution.started` event of a recovered run now carries
  `{"recovered":true}` on every live feed.
- **A workflow's Executions tab lists its runs beside the run picked.**
  The tab used to open the workspace-wide executions page filtered to the
  workflow, and reading another run meant a trip to its page and back. It
  now opens `/app/workflows/{id}/executions`: the workflow's runs on the
  left, newest first, each with its start time, status, duration and a
  status-coloured edge, and the picked run on the right with its canvas,
  Stop, Retry, Delete and Debug in editor. The run on screen is in the URL
  (`?execution=`), a newer run joins the list without taking the pane, a
  status filter narrows the list, a retry opens the new run and a delete
  moves to the next older one. The workspace list filtered to one workflow
  links the view. A clean reimplementation inspired by n8n's UX.
- **An unsupported node from an import can be replaced in place.** Its
  panel used to list the importer's capsule (original type, version and the
  whole original node) as fields that could be edited, which changed what an
  export to n8n gave back. It now says what the node was and that the
  workflow cannot run until it is replaced, shows the original settings as
  read-only text, and offers **Replace node**: the node picker puts the chosen
  node in the same place with the same name, so expressions that read it
  still resolve, and keeps every wire the new node has a port for (an error
  output stays an error output). The
  status line says how many wires it could not keep, and one Undo brings the
  placeholder back.
- **An unsupported node says why it cannot run and what to use instead.**
  The n8n importer now stores, on each placeholder, the reason the import
  report gave and, where a KilasFlow node does the same work, a suggested
  replacement (for example Read Binary File becomes Extract From File, and
  Notion the HTTP Request node). One table in the importer holds those
  suggestions, so the import report and the editor's panel say the same
  thing. The panel shows both as read-only text, and **Replace node** opens
  the picker with the suggested node first under Suggested; searching still
  reaches every node. Export to n8n is unchanged: it gives back the original
  node. Placeholders imported before this change show their capsule as
  before and get the suggestion when the workflow is imported again.
  In the import report the suggestion is its own pair of fields on the
  issue, `replacement` and `replacementType`, beside the `reason` rather than
  appended to it, including for the nodes whose reason used to end with one
  (Read Binary File, Start, and the nodes absent on purpose); the CLI prints
  it under the issue and the editor's report under the reason. A vector store
  placeholder keeps the store's mode, so replacing a Weaviate store that was
  an agent's tool with Qdrant keeps its agent and embeddings wires, and a
  mapped node refused for one setting suggests its own node.
- **OpenWeatherMap node.** `kilasflow.openWeatherMap` reads the current
  weather or the five-day forecast for a place named by city name, city ID,
  coordinates or zip code, in metric, imperial or standard units and an
  optional language, one answer per item, with an OpenWeatherMap API key
  credential (`openWeatherMapApi`, sent as `appid` and held to
  `api.openweathermap.org`). An empty or malformed place, or a place or
  language that is a list or an object, fails its item before any call, and a refusal fails the item with the API's message and never the
  key. n8n's OpenWeatherMap node imports from versions 1 and 1.1 with n8n's
  defaults for what the file leaves out and exports back unchanged; an
  operation, format or location the node does not run imports as blocking,
  and a parameter it does not read is dropped and named.
- **n8n Google Sheets steps from versions 1 and 2 import.** Older templates
  name the spreadsheet by its ID and the tab and cells with one A1 range;
  the importer now rewrites that shape onto the native node: the tab from
  the range (the first tab, gid 0, when the range names none, said as
  lossy), Read with the range and header row where version 1 found them
  and dates as serial numbers, Lookup as a filtered read, Append and
  Update or Upsert matching the item's fields to the column names with
  extra fields left out and the key column as the match, and Clear of the
  range. What the native node does differently (it reads once per item,
  returns empty cells and row numbers, and sees every column of the header
  row, and compares update keys as the sheet shows them) is named as lossy;
  a step with no spreadsheet, raw row lists, dotted field paths, a computed
  range or header row, the old Delete and sheet creation stay blocked.
  Version 1's default sign-in, a service account, carries over as one.
- **The OpenAI node draws pictures, speaks text and translates recordings.**
  The image resource's Generate operation sends a prompt to
  `/images/generations` and stores each picture as a file (with its revised
  prompt when the model gives one); the audio resource's Generate operation
  speaks a text in a chosen voice and format through `/audio/speech`; and
  Translate turns a recording into English text through
  `/audio/translations`. Imported n8n OpenAI nodes with these operations now
  run instead of being refused. A step that asked a DALL·E model, which
  OpenAI shut down on 12 May 2026, is pointed at `gpt-image-1` with the
  change named as lossy; one that asked for image links instead of files is
  refused with what to change.
- **An expression that names a missing node says so as you type.** When a
  template reads `$('Name')`, `$items('Name')` or `$node['Name']` and the
  workflow has no node called that, the hint under the field reads `No node
  named "Name" in this workflow` in the error colour, and in a Set node only
  the row holding it is marked and described. The check uses the workflow's
  node names as they are now, so renaming a node to that name clears it. A
  node that exists but sits on another branch is not flagged, because whether
  it ran is something only the run can say.
- **An expression shows its result as you type.** Under an expression field
  the editor now shows what the template gives for an item of the node's last
  run, worked out by the server through
  `POST /api/v1/executions/{id}/eval` a moment after typing pauses, with
  arrows to step through the items. A broken template shows the server's
  reason in red instead of a value; before the first run the field says to
  run the workflow. The suggestions list now offers the `$json` fields the
  node received (or, before it ran, the fields its parents put out).
- **n8n imports name the local credential to attach.** A Gemini, Mistral,
  Groq, DeepSeek or xAI chat model now says to attach an HTTP Bearer Auth
  credential holding the same API key (each provider's OpenAI-compatible
  endpoint takes it as a bearer token), and a MySQL node says to attach a
  `mysql` credential. The template coverage scoreboard counts these templates
  as ready rather than blocked on a credential type KilasFlow lacks.
- **View and download a run's files.** Every file a node produced now has
  Download in the run's attachments, in the editor's last run and on the
  execution page, and View for images, PDF, text and JSON (a long text file
  shows its first 256 kB). The bytes come from the new
  `GET /api/v1/executions/{id}/binary/{binaryId}`, which checks the caller
  may read the execution, embed sessions included. Only those safe types are
  served inline; HTML, SVG and any other type arrive as an
  `application/octet-stream` attachment with `nosniff` and a sandboxing
  content policy, so a stored file never runs in the editor. Files from
  pinned data are listed without View or Download, since no run stored them. The SDK reads one with `getExecutionBinary`.
- HTTP Request authentication and multipart bodies (FEAT-c81kp3). A generic
  `oAuth2Api` credential under n8n's ID and fields: authorization code and PKCE
  sign in through the same Connect popup as the Google types (signed,
  browser-bound, single-use state; S256 PKCE always) against the credential's
  own authorization and token URLs, and refresh like a Google token; client
  credentials are fetched, cached sealed and renewed on expiry by the server.
  Both URLs pass the outbound policy, token requests use the guarded client,
  and errors carry only the status and OAuth error code, never a token, the
  client secret or the answer's body. It has no default domain scope, like
  `httpHeaderAuth`. The HTTP Request node (and its AI tool) gains n8n's
  `authentication` parameter: `genericCredentialType` with `genericAuthType`
  (the default, so existing nodes sign as before), `predefinedCredentialType`
  with `nodeCredentialType`, which signs with any stored type that can sign a
  request — OpenAI, the Google OAuth2 types, a pack's type — and admits only
  that type at compile time, and `none`. A new `multipart` body type sends
  `formParts` text fields and files streamed from binary storage with a
  `Content-Length`, replayable across a 307/308. The n8n importer carries all
  of these as runnable (including pre-v3 `authentication` values and
  `multipart-form-data` bodies), exports them back, blocks digest, OAuth1 and
  predefined types KilasFlow lacks by name, and its credential diagnostic now
  names the KilasFlow credential type to create. The credentials page offers
  Connect for `oAuth2Api`, and the editor offers the predefined type's picker.
  Two predefined types n8n's templates name often are added under n8n's IDs
  and fields: `githubApi` (a personal access token, held to the GitHub server's
  host) and `googleAnalyticsOAuth2Api` (Google OAuth2, `analytics.readonly`).
- Qdrant Vector Store (`kilasflow.vectorStoreQdrant`) and a `qdrantApi`
  credential type: insert (creating the collection when absent, sized to the
  embeddings with cosine distance), Get Many, retrieve for a Vector Store Tool
  and retrieve-as-tool for an AI Agent, all over Qdrant's REST API with no
  client library. Payload keys default to `content` and `metadata`, and a
  Qdrant filter narrows searches. The `api-key` header is held to the host of
  the credential's URL and scrubbed from errors; a Qdrant on loopback or a
  private network needs an `outbound.allowed_private_endpoints` entry. n8n's
  `vectorStoreQdrant` imports onto it with its collection locator, payload
  keys and search filter, and exports back.
- File columns in data tables. A `file` column holds one uploaded file per
  row in the tenant's binary storage, outside every execution's reach and
  untouched by execution pruning; rows, the Data table node, the agent tool
  and exports carry its metadata (`id`, `name`, `size`, `mimeType`,
  `sha256`), never the bytes. `PUT`, `GET` and `DELETE`
  `/datastores/{id}/rows/{rowId}/files/{column}` upload (replacing any file
  the cell held), download and clear a cell, with `datastore:write`,
  `datastore:read` and `datastore:write`; a datastore embed session reaches
  only its own table's files. Downloads are always attachments with an RFC
  6266 filename, `nosniff` and a sandboxing content policy, and HTML, SVG,
  XML and script are served as `application/octet-stream`. A file's type is
  read from its bytes; a column's optional `accept` list (media types or
  `type/*` ranges, which never admit active content) refuses other types
  with 415, and `datastore.max_file_bytes` (`KILASFLOW_DATASTORE_MAX_FILE_BYTES`,
  10 MiB by default, never above `binary.max_bytes`) refuses larger files
  with 413. A file is deleted with its row, the table's rows, the column,
  the table, a replaced or cleared cell, and the tenant, only after the
  change commits. A row write or an import cannot fill a file cell (422),
  file columns filter only on `isEmpty`/`isNotEmpty`, and adding one on a
  server without binary storage is refused naming `binary.root`. The
  dashboard grid shows the file's name with download, upload and remove
  buttons. Migration 000050 adds the `accept_types` column. Reading a cell
  into a workflow item's binary data, and writing one from it, is not
  supported yet.
- Google Calendar (`kilasflow.googleCalendar`), Google Calendar Trigger
  (`kilasflow.googleCalendarTrigger`) and Google Docs (`kilasflow.googleDocs`)
  nodes, with `googleCalendarOAuth2Api` and `googleDocsOAuth2Api` credential
  types signed in through Connect. Calendar creates, gets, lists (time range,
  search, single events, ordering, every page), updates and deletes events,
  with recurrence, attendees and a Google Meet link, and checks a calendar's
  availability; a time without an offset is read in the workflow's time zone.
  The trigger polls for events created, updated, cancelled, started or ended.
  Docs creates a document (in a Drive folder if asked), reads one, whole or as
  its text, and updates one: insert text or a page break, replace all matches,
  delete a range. n8n's `googleCalendar`, `googleCalendarTrigger` and
  `googleDocs` import onto them and export back.
  The trigger reports a new recurring series once, reads all-day events in the
  calendar's time zone, keeps only the seen events its next read can return,
  and starts a new baseline when Google no longer keeps changes back to its
  last check. An event or calendar ID of `.` or `..` is refused before any
  call. n8n's `repeatFrecuency` and `showMeAs` keys, an all-day End as n8n
  sends it, the default one-week window of an n8n 1.3+ Get Many, and Docs
  actions left at n8n's default object and index all import as they ran there.
- Multi-page forms: the Form node (`kilasflow.form`, n8n's "Next Form Page"
  and "Form Ending") continues a Form Trigger into further pages and an ending
  within one execution. Each page is a durable wait served at
  `/form-waiting/{token}` with the wait's own single-use token (exposed as
  `$execution.resumeFormUrl`); a submission resumes the run and redirects the
  browser to the next page. Pages are the server's own escaped markup under the
  hosted-page policy; a Custom HTML field is shown as text only, and a redirect
  ending follows only absolute http(s) addresses. n8n's `n8n-nodes-base.form`
  imports and exports (typeVersion 1); template 2878's shape imports with no
  blocking issue. Custom CSS is dropped and a file-returning ending is refused,
  both by name.
- Wait for a form: a Wait set to resume on a form renders the fields it
  declares (with a title, description and button label) at
  `$execution.resumeFormUrl` and passes the submission on as its items. A form
  Wait with no fields still resumes on the approval page. The n8n importer now
  carries a form Wait's fields instead of noting them as lost. As on n8n, a
  Form Trigger sends the person on to a form Wait (with fields) in the same
  browser, as it does to a Form page. A form page's token is refused by
  `/resume/{token}`, and a hidden field on a page after the first submits the
  value the run rendered, not what the browser posts.
- Form fields gain n8n's checkbox, radio, password, hidden and Custom HTML
  types and the multi-select dropdown, on the Form Trigger as well.
- Gmail threads, drafts, labels, replies and attachments. The Gmail node
  (`kilasflow.gmail`, and its agent tool) now replies to a message in its
  thread, adds and removes labels, marks mail read or unread and deletes it;
  gets, lists, replies to, labels, trashes, untrashes and deletes threads;
  creates, reads, lists and deletes drafts and labels. A send, reply or draft
  attaches the item's binary properties (`options.attachmentsUi`, up to
  10 MiB each and 25 MiB in all) and takes Cc, Bcc, Reply-To and a sender
  name; a read with
  `options.downloadAttachments` stores each attachment as binary. Get Many
  pages up to its limit (500 at most) and applies n8n's received-after,
  received-before and spam/trash filters. n8n's Gmail nodes on these
  resources and operations now import and export instead of blocking.
- Google Shared Drives. The Google Drive node and trigger name
  `supportsAllDrives` on every call and include shared drives' items in every
  listing; a search, create, upload, copy or move takes a shared drive
  (`driveId`, or a search's `filter.driveId`) and `corpora`, and a search
  reads n8n's `searchMethod` and `filter` (folder, files or folders,
  trashed). The new Shared Drive resource creates, gets, lists, updates and
  deletes shared drives. The Drive Trigger runs n8n's other events: folder
  created and updated, a specific file updated, the watched folder itself
  updated, and changes anywhere in a drive, with an optional file type.
  n8n's version-3 Delete File and Delete Folder (`folderNoRootId`) run too,
  and, as in n8n, move the file or folder to the trash unless
  `options.deletePermanently` is set; the node's own Delete still deletes
  for good.
- Character Text Splitter (`kilasflow.characterTextSplitter`) and Token
  Splitter (`kilasflow.tokenTextSplitter`), sub-nodes of the Default Data
  Loader. n8n's `textSplitterCharacterTextSplitter` and
  `textSplitterTokenSplitter` import onto them and export back. The token
  splitter estimates tokens (a word, up to three digits, a run of punctuation
  or whitespace is one; a longer piece is one per four characters) rather than
  counting them with `cl100k_base`, so chunk boundaries differ from n8n's; the
  import reports that as lossy.
- MCP Server Trigger (`kilasflow.mcpTrigger`): the tools attached to it are
  published as an MCP server at the trigger's webhook route, over the
  Streamable HTTP transport, for MCP clients to list and call. The endpoint is
  a webhook binding, so it exists only while the workflow is active and keeps
  the webhook rate limit, body limit, `webhook.require_auth` switch and
  authentication: none, bearer (a new `bearerAuth` mode checked against an
  `httpBearerAuth` credential) or header auth. The handshake and ping are
  answered with no run; each `tools/list` and `tools/call` is one execution
  that builds the tools through the AI Agent's own executors, so the outbound
  policy and credential scopes hold. The legacy SSE transport is refused with
  a 405 that says so. n8n's `mcpTrigger` imports onto it and exports back at
  version 2; an import from before version 2 names the transport change.
- Code Tool (`kilasflow.codeTool`): JavaScript an AI Agent calls as a tool,
  reading the model's input as `query`, as n8n's Code Tool does. It runs on the
  Code (JavaScript) node's own runtime and executor, so the same refusals,
  limits, worker confinement and outbound policy apply. A string answer is
  returned as is, a number as its text, and anything else is n8n's "wrong
  output type returned" error, shown to the model. An optional input schema,
  from an example or written by hand, asks the model for an object and checks
  it before the code runs. n8n's `toolCode` imports onto it and exports back;
  a Python Code Tool imports with its code kept and a blocking diagnostic.
- Data table imports read JSON and NDJSON beside CSV, and large files import
  as a job. `POST /datastores/{id}/rows/import` takes `application/json` (an
  array of row objects) or `application/x-ndjson` (one per line) with the same
  rules as CSV: every row validated first, one transaction, `upsertOn`, and a
  report naming each refused row's line and column. `async=true` answers
  `202` with an import job and writes in the background, taking bodies up to
  16 MiB (a synchronous import stays at 5 MiB and says to go async past it);
  `GET /datastores/{id}/rows/import/{jobId}` reads its state, counts and
  per-row report. A tenant has at most 3 pending imports and a server at
  most 8 across every tenant (`429` past either), a file holding more records
  than the table's row ceiling is refused with `422` while it is read, a job
  whose server stopped reads failed, and finished jobs are kept for 7 days. Reading a job takes `datastore:write`, the scope the import takes.
  Migration 000049 adds the `datastore_import_jobs` table.
- Condition groups on the Data table node and its agent tool: *Condition
  Groups* nests any/all groups up to four levels, compiling into the same
  `{type, filters, groups}` filter the API and the SDK send. A group's join,
  columns and operators are written literally; only values take expressions,
  and a tool's write takes `$fromAI` only in a grouped condition's value. On
  export to n8n a grouped filter leaves flat when it has an exact flat
  equivalent and is otherwise reported as blocking; an *Order By* is now
  reported instead of dropped without a word.
- Data table column types and constraints: `integer` (whole, within
  ±2^53−1), `decimal` (exact, up to 38 digits, read back as text),
  `dateOnly` (a `YYYY-MM-DD` day no time zone moves), `options` (one of up to
  100 allowed values), `json` (any document) and `reference` (a row id of
  another data table in the same workspace, held by a foreign key), beside
  string, number, boolean and date. Any column can be `required` and carry a
  `default`. Deleting a referenced row empties an optional reference and is
  refused (409) while a required one points at it; a referenced table cannot
  be deleted until the column is. Refusals name the column, and in an import
  the line. The API, SDK types, CSV import and export, the Data table node's
  column mapper, the data table agent tool and the dashboard's Add column
  dialog all know the new types. Existing columns keep their types; migration
  000048 adds the constraint columns to the catalogue.
- Durable chat memory. Postgres Chat Memory (`kilasflow.memoryPostgresChat`)
  keeps an AI Agent's conversation in a PostgreSQL database the `postgres`
  credential points at, in n8n's `n8n_chat_histories` table shape (created if
  missing), and Redis Chat Memory (`kilasflow.memoryRedisChat`) in a Redis
  list under the session id with an optional TTL; both store LangChain
  messages, so n8n and this server continue each other's conversations, and
  both go through the deployment's outbound policy. The Chat Memory Manager
  (`kilasflow.memoryManager`) loads, inserts (append or override) and deletes
  (last N or all) messages of any connected memory. n8n's
  `memoryPostgresChat`, `memoryRedisChat` and `memoryManager` now import and
  export. The table name is read in lower case, as PostgreSQL reads the
  unquoted name n8n sends, and `contextWindowLength` is capped at 5000
  interactions, so one read of the customer's store is at most 10,000
  messages whatever an expression resolves to.
- `ai.memory_store` (`KILASFLOW_AI_MEMORY_STORE`): where Simple Memory keeps
  its conversations, `database` (the default) or `memory`. In the database a
  conversation survives a restart and every worker process sees the same
  history, scoped by tenant, workflow and session, bounded by the node's
  Maximum messages and Maximum age, swept every 15 minutes once expired, and
  deleted with its workflow and its tenant (`chat_memory_messages`, migration
  000046). An `api` or `worker` process started with `memory` logs a warning.
- `ai.max_memory_messages_per_tenant` (`KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT`,
  default 100,000) and the tenant setting `limits.maxChatMemoryMessages`:
  how many Simple Memory messages one tenant may keep in the database, across
  all its workflows and sessions, since session ids come from end users. A
  write past it evicts that tenant's least recently written conversations,
  whole, to a hundredth under the bound, never refuses the turn, and never
  counts or touches another tenant's; it is enforced inside the writing
  transaction under a per-tenant lock on PostgreSQL. Zero, negative or
  non-numeric values are refused at boot. The docs now say plainly that Redis
  Chat Memory writes the session key as the raw Redis key, as n8n does, so
  tenants sharing a Redis need their own credential and database and a prefix
  in the Session Key expression.
- **A condition's operator list follows its type.** In IF, Filter and the
  trigger filters, a String row lists only text checks, a Number row the
  comparisons, a Boolean row "is true" and "is false", and so on, the way n8n
  groups them. A row whose type changes keeps its question: "larger than" on a
  number becomes "after" on a date and "length larger than" on a list, and an
  operator the new type has no match for falls back to that type's first one.
  Arrays gain the length checks and dates "after or equal" and "before or
  equal", which the evaluator already ran; before, editing the conditions of
  an imported node that used one of them turned it into "equals". The
  Postgres and MySQL WHERE lists only the comparisons the query builder
  writes, LIKE and ILIKE included, with no value type to pick, since the
  database compares in the column's own type. A node pack can do the same
  with the new `typeOptions.operations` on a `conditions` property.
- **A new Webhook, Form or chat-app trigger gets a path of its own.** A trigger
  placed from the picker starts with a random path (a UUID), the way n8n does
  it, so it lands without the empty-path warning and gets its public URL on
  the first save with nothing typed. A duplicate copies the path as it is,
  since each node's route is minted for that node. An API Endpoint keeps its
  default `/`.
- **Empty required fields are marked while you edit.** A node whose shown,
  required field is empty (an HTTP Request with no URL, a Webhook with no
  path) gets the error badge on the canvas at once, its accessible name says
  which field, and the field itself is outlined with a line saying it is
  required. Before, nothing showed until a run or activation was refused.
  Disabled and pinned nodes are not marked, since they never run. Like the
  server, only a required field with no default of its own (or a list) is
  asked for, so an imported node that leaves defaults out is not flagged;
  blank text counts as empty.
- Documentation: [Build a WASM module pack](docs/src/content/docs/guides/wasm-module-pack.md),
  a tutorial that takes `pkg/sdk/example/fetch` from `sdk.MainCall` through
  its capabilities, credential and manifest to a sealed, installed pack and a
  `SetHost` test, making an HTTP call through an attached credential. The
  example now ships its `pack.json` template and tests, and a loader test
  builds, seals and loads it. The Community nodes guide no longer says module
  packs are unbuilt and shows `MainCall` rather than the legacy `sdk.Main`.
- Embeddable data table grid. A datastore embed session now opens
  `/embed/datastores/{id}` (its `embedUrl`, empty before), and the SDK's
  `mountDatastore` frames it: the table's typed columns, cursor paging with the
  matching total, search, condition filters in the API's filter model, sort,
  CSV export and, with `datastore:write`, inline cell edits, adding and
  deleting rows and CSV import. The frame accepts only a datastore session for
  the table it names, draws the session's branding (deployment defaults now
  fill a datastore session too), never offers column changes, and reports
  `rows-changed` and `error` to the host. The dashboard's data table page is the
  same grid and gains the condition filters and the total.
- Anthropic Chat Model (`kilasflow.lmChatAnthropic`) and an `anthropicApi`
  credential type: a native adapter for Anthropic's Messages API rather than
  its OpenAI-compatible endpoint. The system prompt goes top-level, the agent's
  tool calls and results travel as `tool_use` and `tool_result` blocks, output
  streams as the OpenAI model's does, and thinking (a token budget, or
  adaptive when the budget is 0, the default the current models require) is
  kept across tool turns as Anthropic requires. A refusal, a stream cut off
  before its stop, and a turn whose token limit ran out inside a tool call or
  before any text (thinking counts against it) fail the call rather than
  reaching the next node as an empty answer or a half-written tool call. Input and output tokens reach the AI call log like OpenAI's. The
  key is sent as `x-api-key` with `anthropic-version` and is held to
  `api.anthropic.com`, or the gateway the credential names. n8n's
  `lmChatAnthropic` imports onto it with its options, and exports at 1.3.
- Azure OpenAI Chat Model (`kilasflow.lmChatAzureOpenAi`) and an
  `azureOpenAiApi` credential type (API key, resource name, API version,
  optional endpoint): the node's model is the deployment name, the call goes
  to the resource's `/openai/deployments/{deployment}/chat/completions` with
  the key in `api-key`, and the rest is the OpenAI-compatible adapter. The
  key is held to `*.openai.azure.com` and `*.cognitiveservices.azure.com`
  unless the credential's Allowed domains say otherwise, and a resource name
  that is not a single host label is refused rather than spliced into the
  host. n8n's
  `lmChatAzureOpenAi` imports and exports; Entra ID sign-in is not
  implemented and is reported on import.
- n8n's Embeddings Google Gemini imports onto the Embeddings node, pointed at
  Gemini's OpenAI-compatible API, and the Embeddings node accepts a
  `googleGeminiApi` credential.
- A local model needs no fake token anywhere: the Embeddings node runs with no
  credential, as the OpenAI-compatible chat model already did, and that chat
  model's model list loads from `/models` without one (a new
  `credentialOptional` flag on an HTTP options loader). n8n's `ollamaApi`
  credential, which holds only an address, imports as a note rather than a
  blocking credential issue. Searching "lm studio", "vllm" or "self-hosted"
  finds the OpenAI-compatible chat model, and "ollama" or "gemini" the
  Embeddings node.
- **Follow one item through a node.** In the node view and the run inspector,
  hovering a row in the Input or Output table marks the row on the other side
  that is the same item before or after the node: one row for a node that maps
  items one to one, every item a node split one into, and the one item it came
  from. Items whose lineage the engine could not keep (a node that dropped or
  merged items) are left unmarked rather than guessed. Hover marking works in
  the Table view.
- Fuzz tests for the parsers that read tenant input: `{{ }}` expressions, n8n
  workflow import, data table filters (with SQLite as the oracle for the SQL
  they compile to and for the `like` translation), and the SQL statement
  guard. Each checks an invariant beyond not panicking, such as the filter
  SQL holding no byte of a supplied value or an imported workflow
  re-importing after export, and is seeded from the fixtures and test cases
  already in the repository; `make test` runs every seed. CONTRIBUTING.md
  says how to fuzz one.
- Fuzz tests for API endpoint paths: a parsed pattern reads back unchanged
  from its stored spelling, a request path never splits into a segment that
  changes its shape, and two patterns that both match a request are always
  reported as overlapping, the check that stops an embed session taking over
  another workflow's route.
- An execution-queue load test for PostgreSQL. `make load-test` (with
  `KILASFLOW_LOADTEST_ADMIN_DSN` naming a throwaway server) measures completed
  executions per second, queue wait percentiles, fairness between a noisy
  tenant and quiet ones, the per-tenant webhook allowance and the breaking
  point; the numbers from one 4-core machine are on the new
  [Queue limits](/operate/limits/) page: about 200 light runs a second
  sustained, and at 812 offered a second the queue kept completing about 220
  a second and finished the whole backlog 30 seconds after the flood
  stopped. The admin URL must name this machine unless `-allow-remote-db`
  is given.
- n8n template coverage scoreboard. `make templates` fetches the most-viewed
  public templates from n8n.io (never committed, pinned by digest) and
  `make templates-check` reports how many import ready to run once you attach
  your own credentials (and how many need none at all), which n8n node types
  block the rest and on what, ranked by templates each would unlock. A
  credential counts as attachable only when KilasFlow has that type and the
  imported node takes it. CI measures it on every change and fails if a
  template that imported ready stops doing so.
- Per-workflow execution saving: the engine honours n8n's
  `saveDataErrorExecution`, `saveDataSuccessExecution` (`"all"` or `"none"`),
  `saveManualExecutions` and `saveExecutionProgress` in a workflow's
  `settings`, with n8n's rules (a manual run follows `saveManualExecutions`
  alone). A run that is not kept runs and is stored as usual, so the live
  view, webhook answers, sub-workflow callers, the error workflow, retries,
  notifications and usage metering all still see it; five minutes after it
  ends a sweep deletes the whole row through the retention path. Usage still
  counts it. Waiting runs are never deleted, and wait checkpoints are written
  even with progress off. The compiler refuses malformed values, the n8n
  importer and exporter carry all four, and the editor's Workflow settings
  dialog offers them. Absent settings keep every run, as before.
- API endpoints. An **API Endpoint** node answers one method on one path
  pattern, such as `GET /v1/users/:id`, at
  `/endpoints/<handle>/<version>/<path>`, where the handle is the workspace's
  own and never changes. Literal segments beat parameters, a path answered on
  another method gets 405 with `Allow`, `HEAD` and the CORS preflight are
  answered, and two workflows of one workspace answering the same route is a
  409 at activation. The answer comes from a Respond to Webhook node by
  default; authentication, allowed origins and IP allow-lists work as on a
  Webhook node. `GET /api/v1/endpoints` lists the workspace's active endpoints
  (refused to embed sessions and workflow-bound keys), and a workflow's address
  list shows the endpoint URL. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md).
- Endpoint keys and rate limits. An API Endpoint node set to **API key**
  authentication accepts the workspace's endpoint keys (`kfk1_…`), sent as
  `X-API-Key` or `Authorization: Bearer`. A key can be limited to some
  endpoints (`GET /v1/users/:id`; parameter names do not matter) and to a
  number of requests a minute, and the workflow reads who called as
  `$json.apiKey.name`; the key itself is redacted from the stored run. A
  missing or unknown key is 401 with a `Bearer` challenge, a key outside its
  scope 403, both before a run is queued. Separately, the node's *Rate Limit*
  option caps requests a minute per caller (per key, or per address for an
  open endpoint) with 429 and `Retry-After`. Keys are managed at
  `/api/v1/endpoint-keys` (list, create, revoke); only the hash is stored, the
  token is shown once, a workspace holds at most 100, and they open nothing
  under `/api/v1`. Embed sessions and workflow-bound keys cannot see them, and
  scoped keys may only list them.
- Request validation for API endpoints. The API Endpoint node takes a JSON
  Schema for the body, the query string and the path parameters. A request
  that does not match gets `400` with code `invalid_request` and every failing
  field (`body.items[2].sku`), before a run is queued; values are never echoed.
  Query and path values are converted to the declared integer, number or
  boolean, so the workflow reads `$json.params.id` as a number. The schemas
  are a strict JSON Schema 2020-12 subset, and anything outside it (`$ref`,
  `oneOf`, a misspelt type) is refused when the workflow is saved rather than
  skipped. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#request-validation).
- OpenAPI for API endpoints. `GET /api/v1/endpoints/openapi.json` returns an
  OpenAPI 3.1 document of the workspace's active endpoints: paths and
  parameters, the request schemas, the security each one needs, and the
  `400`, `401`, `403` and `429` answers it can give. An operator can publish
  it per workspace with the tenant setting `endpoints.publicDocs`, which adds
  `/endpoints/<handle>/openapi.json` and a sandboxed reference page at
  `/endpoints/<handle>/docs`; a workspace's own endpoint at either path wins.
  The public copy leaves out endpoints with an IP allow-list and is cached for
  30 seconds.
  The SDK gains `getEndpointsOpenAPI()`. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#openapi-and-docs).
- REST API from a data table. **Create REST API** on a data table's page makes
  a workflow that serves the table at `/endpoints/<handle>/v1/<path>`: list in
  id order with `limit`/`after` paging, get, create, a `PATCH` that changes
  only the columns it names, and delete, answering `404` for a missing row and
  `409` when the table refuses a write, such as a value a unique column
  already holds. Each route checks its request against a schema built from the
  table's columns, so a caller cannot write `id` or the timestamps, and starts
  with API key authentication. Nothing goes live until the workflow is
  activated. The draft is also `GET /api/v1/datastores/{id}/endpoint-workflow`
  (SDK `getDatastoreEndpointWorkflow()`), which saves nothing. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#a-rest-api-from-a-data-table).
- HMAC signatures for API endpoints. An API Endpoint node set to **HMAC
  signature** checks a hex HMAC-SHA256 or HMAC-SHA512 of the exact request
  body, keyed with the secret in a new **HMAC Signature** credential
  (`hmacAuth`), before any run starts. By default the caller also sends the
  time it signed (`X-Signature-Timestamp`) and signs `<timestamp>.<body>`, and
  a request outside the tolerance (300 seconds unless set, at most an hour) is
  refused as a replay; leave the timestamp header empty for senders that sign
  the body alone. The signature may be bare or `sha256=`-prefixed. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#hmac-signatures).
- API monitoring. The dashboard's new **API** page shows, for each route the
  workspace serves, its requests, `4xx` and `5xx` counts, median and 95th
  percentile time to answer and last call over the last hour, day or week,
  and the newest requests under it, each linked to the run it started. The log
  keeps no body, header, query or path value, logs a request under the route
  it matched, skips paths no route matches, and keeps seven days. Also
  `GET /api/v1/endpoints/stats` and `GET /api/v1/endpoints/requests` (SDK
  `getEndpointStats()`, `listEndpointRequests()`). An endpoint serves its
  workflow's published version, so a saved draft changes nothing callers see
  until it is published, and each logged request names the version that
  answered. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#monitoring).
- Endpoint keys on the API page. The **API** page lists the workspace's
  endpoint keys with their prefix, request limit and endpoints, and makes and
  revokes them, so a key no longer needs a call to `/api/v1/endpoint-keys`. A
  new key can be limited to endpoints picked from those that take a key now;
  ticking *Only some endpoints* and none is refused in the form, since the
  server reads an empty scope as every endpoint. The key is shown once, in the
  dialog that made it. Hidden for callers that may not manage keys. See
  [API endpoints](docs/src/content/docs/concepts/api-endpoints.md#api-keys).
- Editor | Executions tabs. The workflow editor's toolbar switches to the
  workflow's own executions in one click, and the executions page, while
  filtered to one workflow, switches back to its editor. Dashboard only; an
  embedding host keeps its own navigation.
- Node view. A double click, Enter, or Open in a node's menu opens the node
  over the canvas in three columns: Input on the left, its parameters in the
  middle and Output on the right, all from the last run in this editor, with
  an Execute step button and the run picker when the node ran more than once.
  Drag a field from the Input schema onto a text parameter and it becomes a
  `{{ $json.field }}` expression. A single click still opens the side rail,
  and on narrow screens the properties dialog stays as it was.
- Run data reads as a table, as JSON or as a schema. The Input and Output of
  a node run, in the editor's Last run and the execution inspector, now open
  on a switcher: Table (one row per item, one column per field, paged at
  10/25/50/100), JSON (the payload, with the engine's `pairedItem` lineage
  hidden unless asked) and Schema (the fields across all items, with a type
  icon and a sample value). A search box filters items and highlights matches,
  the header counts items, a node with several outputs gets one tab per
  branch, and a schema field on the Input side can be dragged into a
  parameter as `{{ $json.field }}`. The view you pick sticks for the next node.
- SerpAPI Tool (`kilasflow.serpApiTool`) and a `serpApi` credential type: an
  AI Agent searches Google through serpapi.com and gets back the answer
  LangChain's SerpAPI tool would pick (answer box, then the specialised result
  blocks, then knowledge-graph and top organic snippets), capped at 4000
  bytes. The key rides in the query string as SerpAPI asks, is held to
  `serpapi.com` by the credential's default domain scope, and is scrubbed from
  any error. Country, language, Google domain, device and no-cache options
  carry n8n's keys. n8n's `toolSerpApi` (the tool in n8n's most-viewed
  template, 1954) now imports onto it, with an unknown option named instead of
  dropped in silence. The credential test calls SerpAPI's free Account API.
- Wikipedia Tool (`kilasflow.wikipediaTool`): an AI Agent searches Wikipedia
  and reads the lead section of the top three matches, answered in
  LangChain's "Page: / Summary:" layout and capped at 4000 bytes. No
  credential; every request goes through the deployment's outbound policy. A
  `language` parameter picks the edition (default `en`). n8n's `toolWikipedia`
  now imports onto it; exporting a non-English edition is named as lossy,
  since n8n's tool always searches English.
- Think Tool (`kilasflow.thinkTool`): a scratchpad an AI Agent can write a
  thought to before it answers. It obtains nothing and changes nothing; the
  thought comes back to the model and stays in the run's tool log. n8n's
  `toolThink` now imports onto it and exports back, with n8n's default
  description when the workflow gives none.
- React and Vue components for embedding. `sdk-react/` (`@kilaslab/flow-react`)
  and `sdk-vue/` (`@kilaslab/flow-vue`) wrap `mountWorkflowEditor` and
  `mountExecutions` as `<KilasFlowEditor>` and `<KilasFlowExecutions>`: mount
  options as props, a callback (React) or an emitted event (Vue) for every
  editor event, `save`/`run`/`focusNode` on a ref, and `refreshSession`, which
  mints and hands over a new token on `session-expiring` and `unauthorized`
  without reloading the frame. A new session for the same workflow is swapped
  in place, including one that arrives before the handshake; anything that
  names a different frame remounts it. Both share one framework-neutral core,
  run in CI as the "React and Vue wrappers" job, and are published from their own
  release tags.
- Keyed CSV import. `POST /api/v1/datastores/{id}/rows/import?upsertOn=<column>`
  makes each row an upsert on a unique column the file carries, so a re-run
  of the same file or a migration that keeps the old system's id updates rows
  instead of repeating them. The report gains `updated`. A row with an empty
  key, a key the file repeats, or a key column that is missing, unknown or
  not unique refuses the import before any row is written.
- Nested AND/OR groups in data table filters. A filter level may carry
  `groups`, more filters of the same shape joined by that level's `type`, so
  `status = open AND (tier = pro OR seats > 10)` is one filter. Writes take it
  in the body as before; `GET .../rows` and `GET .../rows/count` take it as the
  new `filter` query parameter (the object as JSON, instead of the flat
  triples). At most 4 levels deep and 100 conditions; an empty group is a 422.
  The agent's Data table tool takes one level of `groups` on a read, so a
  model can ask "open and (pro or over 10 seats)" in one call.
- Unique data table columns. A column can be marked unique when it is added
  (`"unique": true`) or later with
  `PUT /api/v1/datastores/{id}/columns/{name}/unique`. A write that repeats a
  value answers 409 naming the column; empty cells never conflict; making a
  column unique over rows that already repeat a value is refused and changes
  nothing. An upsert whose filter is one `eq` on a unique column now runs as
  a single `INSERT ... ON CONFLICT` statement, so concurrent upserts of the
  same key make one row instead of one each. Boolean columns cannot be
  unique.
- Usage metering for hosts. Every execution is metered once, when it ends,
  into a ledger that survives execution retention. `GET /api/v1/usage` (tenant
  key) and `GET /api/v1/tenants/{id}/usage` (operator key) return executions by
  trigger and status, node runs, duration, and LLM calls and tokens per model,
  by `day`, `month` or `total` over at most 400 days. The SDK has `getUsage`
  and `getTenantUsage`. Migration `000039` adds the tables.
- Run history in the embed. `/embed/{workflowId}?execution={id}` shows a
  read-only trace of a past run, and `/embed/{workflowId}/executions` lists the
  workflow's runs with status and trigger filters. The SDK has
  `mountExecutions` and `MountOptions.executionId`; the embed protocol stays at
  v2.
- Host metadata on workflows. A workflow carries an optional map of string keys
  and values that only the tenant key or the dashboard may write
  (`POST /workflows`, `PUT /workflows/{id}/metadata`).
  `GET /workflows?metadata=key=value&metadata=key` filters on it, and `/events`
  fan-out returns it. Migration `000040` adds the table.
- Workspace embed sessions. `POST /embed-sessions` takes `workspace: {key,
  value}` in place of `workflowId` or `datastoreId`, and the session may list,
  read, create and duplicate the workflows whose host metadata holds that
  pair, with `workflow:read` and `workflow:write` only. Workflows outside the
  folder answer `404`; creates are filed in the folder by the server and held
  to the session's `allow`; everything else, the editor included, is refused.
  The SDK's `createEmbedSession` accepts `workspace`. Tokens minted before
  still verify.
- Per-tenant limits. The operator sets `limits.maxActiveWorkflows`,
  `limits.maxConcurrentExecutions`, `limits.maxDatastores` and
  `limits.maxRowsPerDatastore` through `PATCH /tenants/{id}`. Activation past
  the first answers `409 active_workflow_limit_reached`; runs past the second
  stay queued until a slot frees; the data table limits replace the
  deployment-wide bounds for that tenant.
- Test runs. A run can be marked as a test from the editor (the flask toggle
  beside Execute), the API (`"test": true`) or the SDK. Node pack requests carry
  `X-KilasFlow-Execution-Id`, `X-KilasFlow-Execution-Mode` and
  `X-KilasFlow-Execution-Test`, so a host API can keep a trial run from reaching
  a real customer. The mark is `$execution.test` in expressions and follows
  retries, sub-workflows and resumes. Migration `000041` adds the column.
- Two metrics per tenant: `kilasflow_tenant_executions_queued` and
  `kilasflow_tenant_executions_in_progress`, following the tenant label mode.
- Debug in editor. A finished run's page opens the workflow with every node's
  output from that run pinned, so Execute replays the run's data without
  calling anything upstream again. Binary, oversized, redacted and data table
  outputs are skipped and named.
- Execute on a workflow that starts at a webhook asks for a sample request as
  JSON (prefilled with the last one used in this browser) and runs with it as
  the trigger's input, instead of running with an empty item.
- The embedded editor shows live run state: nodes light up as they start and
  finish, as on the dashboard.
- The narrow node dialog (under 1024 px) has the Last run section, with the
  same run selector and payloads as the side rail.
- Data table rows can be sorted. `GET /datastores/{id}/rows` takes `sort`
  (`column`, `column:asc` or `column:desc`, repeated, at most five keys), with
  id as the final tiebreaker and NULL first ascending, last descending, the
  same on SQLite and PostgreSQL. Paging stays keyset, so rows written while a
  client pages never shift onto a page already read; a cursor replayed under
  another sort answers `400`. The SDK's `listDatastoreRows` takes `sort`, and
  a column header in the data table page now sorts the whole table, not only
  the rows already loaded.
- Hosts can limit which nodes an embedded editor offers. `allow.nodeTypes` on
  `POST /embed-sessions` lists exact node types or prefixes ending in `*`; the
  node picker shows only those, and a save, publish or run of a document with
  another type answers `403` naming the node. The types the published
  revision already uses and the sticky note are always allowed, and without
  the field a session keeps the whole catalogue.
- Data table listings can return only some columns, and rows can be counted.
  `GET /datastores/{id}/rows` takes `select` (repeated, at most 100 names;
  `id`, `createdAt` and `updatedAt` always come back), and
  `GET /datastores/{id}/rows/count` answers how many rows match the same
  filter triples. Both are open to an embed datastore session on its own
  table. The SDK has `countDatastoreRows` and `select` on
  `listDatastoreRows`.
- The Data table node's Get operation has an Order By option (up to five
  columns, ascending or descending), and the AI datastore tool takes a `sort`
  argument limited to the table's own columns plus id, createdAt and
  updatedAt.
- MCP tools describe themselves better. Every tool carries
  `readOnlyHint`, `destructiveHint` and `idempotentHint` worked out from its
  HTTP method and whether it is guarded; flags with a fixed set of values (an
  execution's `status`, a column's `type`, `skills install`'s `target` and
  `scope`) are `enum`s; every argument has a description; and summaries name
  tool properties instead of command-line flags.
- The MCP tools that read a workflow document from `file` also take
  `document`, the JSON object itself, passed to the verb in memory without
  touching disk.
- `--skills-used` is recorded on publish events (`actorMeta` on
  `workflow publish-events`) and on credential audit rows, not only on
  revisions, through the `X-KilasFlow-Skills-Used` header on activate,
  deactivate and credential create, update, test and delete. A name the
  binary's bundle does not ship is sent anyway and reported in
  `meta.warnings` and on stderr. The server keeps the first 32 names, each cut to 128
  bytes, on every trail.
- The Google Drive Trigger's File Created and File Updated events no longer
  fire for folders, as in n8n; Folder Created and Folder Updated do. File
  Created now pages on the file's creation time.
- `kilasflow mcp serve --http <port|host:port>` serves the same MCP tools
  over the streamable HTTP transport at `/mcp`, so a client that cannot start
  a process — including KilasFlow's own MCP Client Tool — can use them. It
  requires a bearer token of at least 32 characters from
  `KILASFLOW_MCP_TOKEN` or `--http-token-file`, compares it in constant time,
  listens on 127.0.0.1 unless `--http-allow-remote` is given, and refuses
  browser requests from non-loopback origins.
- The MCP Client Tool has a Tools to hide list (`excludeTools`), applied after
  Tools to expose.

### Changed

- **A run whose server died starts again within about a minute.** It took four. Runs that were
  cut off twice make their last attempt one after another, so one that brings the server down
  no longer takes the others with it. Migration `000069_execution_reclaimed_at`.
- **A run that waits for an HTTP Request or an AI model no longer holds up other workflows.** It
  leaves its place until the answer has come. If you set `execution.max_concurrent`, waiting runs
  still count.
- **Code steps are several times faster** at loops, large arrays and JSON. So are runs with many
  items, and large JSON bodies.
- In a container of 1 GiB or more, the server uses spare memory, up to a quarter of the container,
  to answer faster. Scripts and large runs get it back first.
- **KilasFlow fits small containers better.** It uses no more CPUs and script processes than
  their memory allows, large runs take turns, and opening a large run or going on after a Wait
  takes much less memory. We recommend 256 MiB for everyday work, and 512 MiB for many large
  runs at once on SQLite. See [Small pods](docs/src/content/docs/operate/deployment.md#small-pods).
- **On a busy server, small runs go before older large ones** of the same workspace. A run with
  much data can start up to a minute later for that.
- A queued run that other large runs left no memory for starts again, for up to 30 minutes,
  unless it already did something outside, such as an HTTP Request.
- When all large runs wait for each other's memory, one that can start again gives way first,
  so more of them get through on a full server.
- Large request bodies are read in turns. One that gets no turn is answered `503` with
  `Retry-After`, and nothing ran. A caller who takes nothing of a large answer is cut off.
- A run that waits with much data is saved in less space. An older version cannot go on with it.
- A live event with more than 1 MB of data comes without it. Read the run for the data.
- **Files, pictures and data tables fit small servers.** Downloads and imports are read and written
  as they arrive. Edit Image, Compression, Merge, PDFs, spreadsheets, large table reads and steps
  that send files ask for their memory first. They wait for each other, or fail and say why.
- An idle server uses less CPU, and starts new work as fast as before.
- Many workflows in use at the same time take less memory, and start faster.
- Steps you copy or paste together read each other. `$('Name')` in a copy still read the
  original; set that name again if you want it to.
- On SQLite, a long queue no longer slows down taking the next run.
- **Large lists take less time in expressions**, in `map`, `filter`, `sort`, `unique()` and a text
  that `reduce` builds row by row.
- An expression ends when its node's time is up or its run is cancelled.
- A Merge that is switched off passes its first input on. It ended its branch.
- Without `code.javascript_heap_ceiling_mb`, a script may use half the container's memory
  limit, and 1 GiB at most. It was 1 GiB in every container.
- **Execute step** starts with the data of the last run after a reload of the page too.
- `nodes.deny` with `kilasflow.jsCode` takes JavaScript away in every built-in node.
- A CSV for a data table may have semicolons or tabs. One that is not UTF-8 is refused with a hint
  on how to save it. It has two minutes to arrive, no longer five seconds.
- PostgreSQL and MySQL steps warn on the run when they stop at their row limit.
- The n8n import names every expression that cannot run here, and why.
- A form that is refused, for its size for example, answers a browser with a page.
- The node panel leaves out a setting whose only choice is already chosen.
- An export to n8n puts a step with more than two inputs or outputs where the canvas shows it.
- `kilasflow skills install --target codex` writes to `.agents/skills`, where Codex looks. A
  copy in `.codex/skills` stays, and the command says how to move it.
- **Fields and options in the node panels are named in one style**: "Fields to set" instead of
  "Fields to Set". Parameter names and saved workflows don't change.
- **The MySQL node keeps its connections open between runs**, as PostgreSQL and Redis do: up
  to `sql.pool_connections` (10) for each credential in each process, for a minute.
- The API page's request log no longer has holes at thousands of requests a second, and a
  database that is away for some seconds costs no row. Migration `000063` adds a small table.
- A list of texts under a header name in a Respond to Webhook node is sent as one header for
  each text. It was sent as the JSON of the list.
- An n8n import keeps every `Set-Cookie` of a header list. n8n sends only the last one, and
  the reports say so.
- Cookies whose name begins with `kilasflow_` belong to the server. An answer that sets one
  goes out without it, and `Clear-Site-Data` no longer clears cookies from a workflow.
- Google Docs actions, Google Analytics filters, Discord embeds and the Structured Output
  Parser's schema are forms instead of JSON boxes. Saved and imported workflows keep working.
- A Google Docs revision ID saved without a mode counts as required, as in n8n. It was
  ignored before.
- Nodes with four or more inputs or outputs give each one a row of its own.
- **Tidy up** keeps branches in the order of the outputs, and undoing it gives back the
  view you had.
- Undo, redo, **Tidy up** and moving many steps take less than half the time on most large
  workflows.
- **A date an expression makes is in the workflow's time zone**, as in n8n and in the
  Code node. `DateTime.fromMillis()`, `fromSeconds()`, `fromJSDate()` and
  `.toDateTime()` on a number were in UTC, and `DateTime.fromISO()` and `fromFormat()`
  in the offset of their text, so an hour or a day taken from one was off in every
  workflow outside UTC. For a workflow in Asia/Jakarta:

  | Expression | Before | Now |
  | --- | --- | --- |
  | `DateTime.fromMillis(1766457000000).toFormat('HH:mm')` | `02:30` | `09:30` |
  | `DateTime.fromSeconds(1766530800).toISODate()` | `2025-12-23` | `2025-12-24` |
  | `DateTime.fromISO('2026-12-23T18:00:00Z').toISODate()` | `2026-12-23` | `2026-12-24` |
  | `DateTime.fromISO('2026-12-23T18:00:00Z').toISO()` | `2026-12-23T18:00:00.000+00:00` | `2026-12-24T01:00:00.000+07:00` |

  The moment is the same, so comparisons, `diff()` and `toMillis()` answer as before.
  Take out an offset you added by hand, such as `.plus({hours: 7})`. In a workflow in
  UTC, the default, only a text with another offset differs. `{setZone: true}` as the
  last argument keeps the offset of the text, and `{zone: 'utc'}` gives UTC. A column
  that stores no offset, such as `timestamp` in PostgreSQL, now gets the workflow's
  time. `.toDateTime()` without a format on a text with an offset, `$now`, `$today`
  and the Code node are as they were.
- **The app opens with less.** The first page loads fewer files, all asked for
  at once, and the editor's files load while you name a workflow.
- **What stops a workflow from running or being switched on is listed once**,
  over the canvas, and each line opens its node.
- The Form trigger starts with title, description and fields, a new form has a
  first field, and its thank-you text is in view.
- A Data table step's automatic mapping matches names that differ only in
  case, spaces, underscores and hyphens, and its panel shows which columns get
  nothing.
- New Postgres Chat Memory nodes use the table `kilasflow_chat_histories`;
  stored and imported ones keep theirs.
- The step panel says when there are unsaved changes and saves them, and on
  phones it uses the full height under a toolbar of two rows.
- Tab from a newly added step goes into its panel, and N adds the next step.
- The node picker finds nodes by everyday words in English and Indonesian, and
  offers Simple Memory first.
- **The dashboard keeps its place.** The executions list keeps its rows while
  it filters or refreshes, says when it is not being updated, and Back returns
  to the same rows. A run is titled by its workflow and its canvas fits the
  window.
- **Editing a data table keeps your place.** A cell opens with its value
  selected, yes or no and options are picked from a list, times are edited in
  a date field, a column has one menu, and a page holds 50 rows.
- **Expressions are easier to read.** Data, functions, text in quotes and numbers each have a
  colour, and the box grows with its text, so a long expression shows whole.
- **The canvas reads whole and stays still.** Agent slot labels and step names
  are shown whole, messages float over the canvas instead of pushing it down,
  and dropping a node in a large workflow no longer redraws every node.
- **Node forms show only what the chosen operation uses.** Switch rules,
  Summarize fields and reminders are rows instead of JSON,
  and the HTTP Request asks once how it signs in.
- **The node panel keeps what you type** and suggests fields where the caret
  is, and the node picker opens with the steps most workflows need.
- **Hosted forms and dead ends are pages a person can read.** A form sent with
  something missing comes back filled in with the field named, and a form or
  chat address with no active workflow shows a page in a browser; programs
  still get JSON.
- **The API reference follows the reader's theme** and no longer links to
  Scalar's hosted client.
- **Dates in the dashboard follow the app's language**, and a new schedule
  starts in your own time zone.
- **Storing a run costs the database less.** Three indexes of the run history
  that nothing read are gone, and the one on leases holds only the runs that
  have one.
- A Wait, and a *Send and Wait for Response* in Gmail and Telegram, pauses once
  for its whole input also when the node's *On Error* setting is to continue.
  With that setting it paused for each item in turn: three items meant three
  waits, or three messages that each wanted an answer.
- **Poll times that cannot run are refused.** A workflow whose polling trigger
  has an unknown mode, an hour of 25 or a cron expression that never fires no
  longer activates or runs by hand, and the message names the rule. A workflow
  that is already active with such a rule goes on polling, as often as before if
  it has no valid rule, and the server log names it.
- *Every Hour* polls at the minute it is set to (0 when none is), instead of an
  hour after the last poll. *Every X* without a unit or a value is every 2 hours,
  as in n8n; it was every minute, or that many minutes.
- A poll that fails is tried again after 5 minutes, then after 10, 20 and so on
  up to 4 hours, or at its next poll time if that is sooner. The first poll after
  activation starts at 1 minute and never waits more than 15.
- *Every X* takes a fraction: 0.5 hours is every 30 minutes. It was every hour.
- An expression holds at most 128 KiB of text and nests at most 1,000 levels deep.
  A longer or deeper one is refused where the workflow is checked.
- The HTTP Request node fails when a response is larger than
  `outbound.max_response_bytes` (8 MiB by default), and the error names the
  setting. It passed on the first part, marked only by a `truncated` field, and a
  JSON list that was cut arrived as text.
- A new HMAC Signature credential created over the API, the CLI or MCP takes the
  form's defaults for the fields it leaves out, the timestamp header included, and
  refuses an algorithm it does not know. Without the header the signature covers
  the body alone. Send
  `"timestampHeader": ""` for a caller that signs the body alone. Credentials that
  exist stay as they are.
- **A new server has an owner, and asks everybody to sign in.** The first visit
  creates the owner account with an email address and a password, and until then the
  server answers its health and that page alone. There is no setting to turn on and
  no signing key to make. When anybody but the server's own computer can reach it,
  a web proxy on that computer included, creating the owner takes a one-time code
  from its log, as a link that fills it in. The install guide has tested Caddy and
  nginx settings.
  `kilasflow -create-owner` does the same without a browser, and
  `kilasflow -reset-password` is the way back in for an owner who lost the password.
  See [Who can use the server](docs/src/content/docs/operate/security.md#who-can-use-the-server).
  - **A server that ran without a sign-in keeps working as it did.** Its dashboard
    invites you to create the owner account, which turns sign-in on. Clients that
    call the API without a key need one from then on; webhooks, API endpoints, forms
    and chats answer as before. The page says so before you press the button, and
    [the upgrade guide](docs/src/content/docs/operate/upgrades.md#a-server-that-ran-without-a-sign-in)
    has the steps.
  - **A server that asked for a sign-in goes on asking** when `auth.enabled: true` is
    missing after the upgrade: an account, or an API key that has signed a request
    in, is enough. The log says so, and `auth.enabled: false` still opens it.
  - `auth.enabled` takes `auto` (the default), `true` and `false`. The two old values
    mean what they meant. A script that starts a new server and calls its API without
    a key needs `KILASFLOW_AUTH_ENABLED=false`.
  - Signing in works over plain HTTP without `auth.cookie_insecure`, and over HTTPS
    still gets the protected cookie. `auth.signing_key_env` is optional.
  - `.env.example` publishes a new Compose stack on `127.0.0.1`
    (`KILASFLOW_HOST_ADDRESS`). A stack whose `.env` does not name it is published as
    before.
- **Workflows with much data take half the memory on PostgreSQL.** Finished runs
  are saved together, and large ones all went out in one statement. It holds 2 MB
  at a time now, which also lets a quarter more such runs through.
- **On SQLite, reading no longer waits for writing.** Lists, pages and data table
  reads use connections of their own, in place of the one that every write queues
  for. With 32 callers reading and writing a data table at once, the list of runs
  loaded in 2 ms instead of 34, and a third more requests were answered.
- **An API Endpoint answers many times sooner, with nothing to set.** Its workflow
  now runs at once in the process that took the request, instead of through the
  queue, and is saved right before the first node that may write, send or call
  something, under the same promise as before: a server that dies has the run done
  again by another worker. A workflow that only reads is saved after its answer,
  so a crash can lose the record of its last 0.2 seconds. Set *Execution* to
  **Durable** to have every request saved before anything runs. A run shows up
  live, and can be cancelled, once it has taken a second. See
  [Durable or fast](docs/src/content/docs/concepts/api-endpoints.md#durable-or-fast).
- **Large request bodies cost less.** A run that starts in the process that took
  its request uses the body that was read there instead of reading it again, and
  what is stored of its nodes is no longer copied several times on the way to
  PostgreSQL. A 500 KB body takes about a quarter less CPU.
- **Expressions are read once.** The server remembers the ones it evaluated
  lately instead of parsing them again for every item and every run, so a workflow
  that computes over many items takes noticeably less CPU.
- **Webhooks start at once too.** A Webhook, or any other trigger another service
  calls, no longer passes the queue when the server that receives it has a place
  free. One that answers *Immediately* is saved before it is acknowledged, one that
  answers from its run is saved as an API Endpoint's is, and a server that dies has
  either done again.
- **An expression that reads every item no longer slows a node down with their
  number.** `$input.all()` and `$('Name').all()` made their list again for each item
  that read it: 1,000 items divided by `$input.all().length` took two thirds of a
  second of CPU, and take a twentieth now.
- **The PostgreSQL node costs your database less.** A Select, or an Execute Query
  that can only read, is sent as one READ ONLY transaction in one round trip, and
  its connection needs no clean-up afterwards. After any other statement the
  clean-up is one statement in place of eight. In our benchmark an endpoint that
  reads one row answers about 80% more requests a second, and one that writes about
  30% more. Results, errors and the isolation between runs are the same.
- **Runs of one tenant no longer wait for each other in PostgreSQL.** Two rows
  were in everybody's way: the notice that wakes other processes was sent inside
  the transaction that queues a run, and PostgreSQL commits those one at a time
  for the whole server; and every run metered itself on one row of the day and
  held it until it was on disk. Now the notice follows the commit, and a run that
  finds the day's usage row taken uses a share of it (`usage_day_shares`,
  migration 57). On a disk that takes 2.6 ms for a write, API requests from 32
  callers went from 108 to 288 a second. On a disk ten times as fast nothing
  changes there.
- **An idle server asks its database a sixth of what it did**: 54 statements a
  second with 32 workers, where it was 344. Looking for work that is not there is
  one read instead of a transaction with four, a run's live events are relayed to
  other processes together, and a run asks for 38 statements instead of 56.
- **The website is new.** The home page shows the editor running a workflow, the
  install commands, the embedding code beside what a customer sees, the measured
  comparison with n8n and what is not built yet. The site uses the editor's
  colours, typefaces and mark, follows the reader's light or dark setting, and
  its sidebar opens only the group being read. Every page keeps its address.
- **The documentation starts where a newcomer does.** Four short pages lead from
  the install to the editor inside a page of your own, and the last of them now
  needs only Docker, Node and pnpm. Every other guide opens with what it is for.
- **PostgreSQL and Redis nodes keep their connections between runs.** Opening
  one was most of what a short query cost: an endpoint that reads one row
  answers in half the time, and a server handles more than twice as many.
  Connections belong to one workspace and credential, and a PostgreSQL session
  is wiped between two runs. Many runs at once take turns with the connections
  that are kept instead of each opening its own. `sql.pool_connections` (10 for each credential, 0
  turns it off) and `sql.pool_idle_time` (1 minute) set it.
- **Runs over many items, and large bodies, cost far less.** Checking what a
  step stored for credentials decoded and encoded every payload, which was over
  half the processor time of a run over 1,000 items. Credentials are now withheld
  while a step's data is written, and data that passes from node to node is
  written once. Such a run takes about an eighth of the processor time it did.
- **Long loops no longer slow down as they go, and data is copied less.** Each
  pass of Loop Over Items copied everything the loop held, so its cost grew with
  the square of its length. Nodes, expressions and the recorded steps now read
  one copy of a node's data, and a node still gets its own to work on.
- **Less work for the database.** Steps saved as they finish are no longer
  prepared a second time when the run ends, a held webhook request reads its
  run's status less often while it listens for the answer, and an idle server
  looks for queued work 40 times a second at most instead of 10 times per
  worker.
- **Runs over tens of thousands of items are several times faster and fit in less
  memory.** An expression evaluated for each item no longer prepares the whole
  list again for each, whether it reads `$input`, `$('Name')` or `$node`, and
  `first()` and `last()` prepare one item: a run of 10,000 items
  through five nodes took 1.2 seconds and takes 0.3. In a container with a
  memory limit the server now collects garbage before it reaches the limit;
  `GOMEMLIMIT` overrides it.
- **A run no longer waits for the record of each step.** Where steps are saved
  as they finish, they are now written and announced beside the run, and those
  that finish during one write go into the next together, so a loop pays for a
  few statements rather than several per step. A server that stops in the middle of a run may lose
  the record of its latest steps (1,000 at most, with a database that cannot keep
  up), as it already lost the step in progress; what is recovered, and from
  where, does not change. A trace too long for one statement, from about 2,000
  steps on SQLite and 4,000 on PostgreSQL, no longer fails to be stored.
- **`kilasflow api` and the MCP `api` tool ask for confirmation on more
  operations,** as the verbs that wrap them do: `create-tenant`, `update-tenant`,
  `create-tenant-api-key`, `create-tenant-user`, `disable-tenant-user`,
  `enable-tenant-user`, `set-tenant-user-password`, `create-api-key`,
  `revoke-api-key`, `create-endpoint-key`, `delete-endpoint-key`,
  `create-embed-session`, `set-datastore-column-unique`, `clear-datastore-file`,
  `create-variable`, `update-variable` and `delete-variable`. A script that calls
  one through `api` adds `--yes` (`confirm: true` over MCP).
- **PostgreSQL compresses what runs store with lz4.** Saving a run over a 500 KB
  body takes the database half the processor time it did. This applies to what is
  written from now on and rewrites nothing already stored; a server without lz4
  (before PostgreSQL 14, or built without it) keeps its default compression.
- **`kilasflow api` asks for `--yes` on five more operations.** `publish-workflow-version`,
  `create-schedule`, `update-schedule`, `delete-schedule` and
  `delete-datastore-rows` now have guarded verbs, and an operation id a guarded
  verb wraps needs the same consent whichever name reaches it: add `--yes` to a
  script that calls one of them (`confirm: true` for the MCP `api` tool). The
  first four also need a tenant-wide key, as the server already required.
- More of n8n's most-viewed templates import with only credentials left to attach.
  A Chat Trigger's opening messages marked as an expression without `{{ }}` import
  as text.
- `server.public_url` must now be an absolute `http` or `https` URL when it is set: the
  server refuses to start on a value such as `flows.example.com` or `https://`. Such a
  value already named no origin, so the embedded editor, a hosted chat's own page and
  KilasFlow user auth on a chat refused this instance's own requests with nothing in
  the log to say why.
- A webhook trigger's `allowedOrigins` option (the CORS allow-list) now also
  separates entries with newlines and tabs, where it took only commas and
  spaces, and ignores a trailing slash on an entry, so an origin pasted from
  the address bar (`https://shop.example/`) matches the browser's `Origin`.
- Every empty list uses one empty-state composition (a glyph chip, a title, a
  line of what to do and at most one action), including the Executions tab
  of a workflow, which had its own.
- Hand-made overlays in the editor (node and edge toolbars, the node context menu, expression suggestions, the run-issues toast, the node picker, the node view, the small-screen property sheet and the shortcuts dialog) sit on the overlay surface with the --kf-shadow-2/3 elevation tokens instead of Tailwind's stock shadows; a lint keeps it that way. Clean reimplementation inspired by n8n's elevation UX.
- **One type scale.** Tailwind's `text-*` utilities now map to the six sizes
  of the UI, 11/12/13/14/16/20 px (`text-2xs` is new, `text-sm` is the 13 px
  body size, `text-base` 14 px), and every arbitrary `text-[…]` size is gone,
  so no text is smaller than 11 px. Node subtitles, port labels and
  key-value field names are in the sans face; mono is left to expressions,
  code, JSON and ids. Table headers are sentence case.
- Inspector: fixed values in key-value rows, Set rows and condition operands now read in the interface font; only expressions (and Set rows of array/object type, which hold JSON) keep the monospace face. Clean reimplementation inspired by n8n's inspector UX.
- Corners use three radius steps: 4px for chips and badges, 6px for controls (buttons, inputs, menu items; was 8px) and 10px for surfaces (cards, panels, nodes; cards were 14px). Tailwind's radius utilities map onto the --kf-radius tokens. Clean reimplementation inspired by n8n's tighter corners.
- **Canvas visual pass.** Sticky notes take their seven colours from one
  token formula in both themes (the same hue, theme lightness), and the
  inspector's colour swatches are the notes themselves in the current theme.
  The item count on a wire is a sans pill on the raised surface. A tile's
  lift and its invalid halo are theme tokens, so light tiles no longer carry
  a dark-tuned shadow. An integration whose brand colour is a red that would
  read as an error draws in the app colour instead.
- Saving a workflow, importing one, deleting a workflow, credential or data table, saving a credential or data table, and a working credential test now confirm in the root toast; a failed test keeps its reason in the dialog. Clean reimplementation inspired by n8n's notification UX.
- **Toasts, menus and dialogs.** One toast system is mounted at the root for
  every page and the embedded editor, styled with the theme tokens and
  announced through a polite live region. Every copy button confirms (or says
  it could not copy) in a toast instead of an inline line of its own, and a
  data table export confirms there too. Menus, popovers, selects and tooltips
  sit on the overlay surface with the level-2 shadow; dialogs and sheets use
  level 3. Dialogs take one of three widths (400, 560 or 720 px) and never
  scroll sideways. Tooltips are no longer inverted.
- The inspector no longer draws a frame around a whole list of conditions,
  rules, fields or assignments: each row keeps its own card, so the IF,
  Switch and Set panels stack at most two bordered boxes.
- n8n's Split In Batches version 1 and 2 import without a blocking entry when
  no node reads the loop's context; one whose `noItemsLeft`,
  `currentRunIndex` or `maxRunIndex` another node reads is still blocking, and
  the entry names the readers.
- The Google Sheets OAuth2 credential's default scope adds `drive.file`, which
  Delete Document needs. A credential connected before this keeps working for
  everything else; connect it again to delete spreadsheets.
- The WhatsApp Business Cloud node's Media resource: Upload (the item's file,
  at most 25 MiB), Get Media URL (n8n's Download, `mediaUrlGet`), Delete, and
  a Download Media of its own that fetches the file into a binary field with
  the same token, only over HTTPS from Meta's media host. Send takes a media
  message's file from the item's binary data too, uploading it first. A `429`
  is waited out for Meta's `Retry-After` up to three times, and a refusal
  names Meta's message, type, code, subcode and trace ID, with `code` as a
  number on the error item. n8n's WhatsApp node now imports its Media
  resource and Send from binary data instead of the placeholder, and drops
  n8n's Request Options, naming any that was set.
- The editor's test chat for a Chat Trigger moves from the floating card in
  the canvas's corner into a dock under the canvas, beside the run it
  started, and the dock replaces the AI logs strip there. Its Chat column
  shows the session (`Session 1a2b3…`, a click copies the whole id), Reset
  session, replies as text on the page with Copy, your messages with Send
  again and Copy to input, and Try again on a failed run; ↑ in an empty input
  brings back what you sent. Its Logs column lists the run's steps in the
  order they ran, with each one's status and time, live while it runs; a step
  selects its node, and the run's model and tool calls sit beside the list.
  A reply's Show in logs shows that message's run instead of the latest. The
  dock collapses to its header strip, its top edge and the line between the
  columns resize it, and it remembers all three. **Open chat** sits beside
  Execute workflow at the bottom of the canvas (and replaces it when the chat
  trigger is the only trigger), and the Chat Trigger node has an Open chat of
  its own instead of Execute step. A workflow without a chat trigger keeps
  the AI logs alone, in the same dock.
- The editor's motion follows its timing tokens. The node picker slides in
  over 220 ms and out over 140 ms instead of popping out; fit view, the zoom
  buttons and keys, zooming to a node and Tidy up move the viewport over
  280 ms; and Ctrl or Cmd + wheel zooms 1.25× per 100 px of wheel travel
  about the pointer, where a mouse notch zoomed 4× on a Mac. A trackpad
  pinch zooms as before. Sheets enter and leave on the same panel and exit
  timings.
- With *reduce motion* set in the operating system nothing slides, scales,
  spins or marches, while hover and press colours still fade, over 120 ms at
  most (the old setting cut every transition, colour included, to nothing,
  and still played each keyframe for a frame): the viewport jumps, dialogs
  and menus appear at once, the node picker fades over 120 ms, and spinners,
  skeleton pulses, run badges and running edges stand still.
- The node inspector slides in over 220 ms and out over 140 ms instead of
  appearing and vanishing in one frame. The canvas beside it takes its new
  width in one step and the view pans so the selected node stays in sight;
  on a canvas of more than 150 nodes that pan is a jump, because animating it
  there stalled frames for 130 to 250 ms while the inspector opened. While
  the inspector leaves it lies over the canvas and lets clicks through.
  With *reduce motion* set it fades over 120 ms at most.
- The node inspector and the node picker open more smoothly beside a large
  canvas. The inspector's fields are built in the frame after its column
  opens, the picker draws the rows that fill its panel first and the rest a
  few at a time, and the canvas has a layer of its own, so a panel sliding over
  it no longer has every step under it painted again. On a 300-node canvas in
  CI the picker's entrance went from 3 or 4 frames of over 33 ms to none, and
  the inspector's from a longest frame of 83 to 133 ms to one of 33 to 67 ms.
- The placeholder for a webhook's address in the node inspector is as tall as
  the address, which wraps in the narrow panel, so the fields under it stay
  put when it arrives. At the default width they used to move down 30 px.
- The workflow editor, an execution's page (and the run beside a workflow's
  Executions tab), an execution's graph and a webhook's address in the node
  inspector load behind skeletons instead of a line of "Loading…" text: blocks
  in the loaded layout (the editor's 40 px toolbar row and its canvas with
  faint step tiles; the run's heading, figures, graph and node rail), with a
  sheen that sweeps every 1.4 s, so the content lands where its placeholders
  were. The sentence is still read out to screen readers. The dashboard
  lists, the data store grid and the version history draw their skeletons the
  same way instead of pulsing, and with *reduce motion* set every skeleton
  stands still.
- Every transition and animation in the dashboard and editor takes its timing
  from the motion tokens: hover and colour feedback 120 ms (was 150 ms);
  menus, popovers and selects (100 ms) and tooltips (150 ms) 180 ms in and
  140 ms out; dialogs and the node view 220 ms in and 140 ms out (100 ms);
  the canvas ports 120 ms on the standard curve. `pnpm lint:tokens` fails on a
  raw `duration-*` or `delay-*` class, an `ease-in`/`ease-out`/`ease-linear`
  utility, an entrance or exit without token timings, or a time written into
  a transition or animation.
- A `whatsAppApi` credential saved with no allowed domains may now also be
  sent to `lookaside.fbsbx.com`, the host Meta serves WhatsApp media from, so
  an HTTP Request can fetch the URL Get Media URL returns. The Graph API
  version the node and the credential's test call is pinned in one place.
- Importing an n8n OpenAI node on its Assistant or Thread resource now says
  that OpenAI shut the Assistants API down on August 26, 2026, and how to
  rebuild the step with an AI Agent, instead of pointing at an HTTP Request
  that would call the retired endpoint.
- The Notion node's Block: Get Many outputs each block with `parent_id`, the
  ID of the block it was read under (the asked-for block for its own
  children), as n8n's node does. With Also Fetch Nested Blocks on, the limit
  now counts nested blocks too and reading stops once it is reached, every
  block read at any depth counts towards the 10,000 bound, and a child page's
  own content is no longer read.
- The dashboard's filters are the app's own styled select instead of the
  browser's native one: State, Tag and Sort on the workflow list, Status and
  Workflow on the executions list, the status filter of a workflow's
  Executions view, and the workflow map in the n8n import dialog. Each opens
  with Enter, Space or the arrow keys, moves with the arrows, picks with
  Enter and closes with Escape, and writes the same URL query as before. The
  n8n import dialog's file and the data table's CSV import are a "Choose
  file" button with the chosen file's name beside it, still the native file
  input underneath (Tab reaches it, Enter or Space opens the picker), and a
  file can be dropped on it. Durations, revisions and column counts in the
  dashboard lists are right-aligned tabular figures.
- The rest of the dashboard's pickers are the styled select too, so none
  draws the operating system's menu in the dark theme: the credential form's
  Type and every field with a list of choices (an SSL mode, a key type), the
  sidebar's language switcher, and in a data table the row form's options
  field, the filter's match, column and operator, and the column dialog's
  Type and "Points into". Each keeps its label, its required and invalid
  state and its hints; a credential's Type stays locked while editing or when
  a node chose it, and an empty "Choose…" entry is offered exactly where it
  was before. The workflow editor's own pickers are unchanged.
- The workflow editor's and the embed's pickers are the styled select too:
  every list in a node's inspector (an options property, a resource
  locator's mode and list, a mapper's mode and columns, a condition's
  combinator, type and operator, a Set row's type and true/false value, a
  collection's "Add option"), the credential and sign-in way pickers, the
  workflow settings dialog's error workflow, timezone and saving rows, the
  run data's page size, the import report's credential picker (its types
  grouped as before) and the embedded run list's status and trigger filters.
  Values, labels and what is saved are unchanged, and "New … credential" and
  "Add option" still act without becoming the shown value. A focused select
  keeps its keys from the canvas as a native one did, so Backspace or Delete
  there no longer deletes the selected node and a typed letter no longer
  runs a canvas shortcut; on any styled select, a named key such as Tab or
  Delete no longer picks an option whose label starts with its name (an
  option called "Table" or "Delete"). A closed select's list is not built
  until it is first opened.
- The Notion node's Block: Get Many has Simplify Output, off by default: each
  block gets `root_id`, loses its created and edited times and creator, and
  has its text as `content`, as n8n's node gives it from version 2.1. A
  rich_text block keeps its type object beside `content`. Importing n8n's
  Notion 2.1 or 2.2 writes down n8n's default (on); a saved Simplify Output
  used to make the node a placeholder, and an unsaved one listed blocks
  unsimplified.
- The dashboard and the editor are set in Atkinson Hyperlegible Next, with
  JetBrains Mono for expressions, code, JSON and ids, in place of Geist and the
  viewer's own monospace font. Both keep look-alike characters (0 and O, 1, l
  and I) apart at the canvas's 11 px. The binary serves them, 73 KB for a page
  in a Latin script, and nothing is asked of a font CDN. Running text is a
  little narrower than before. Interface text in Cyrillic and Vietnamese, which
  Geist covered, now uses the system font, as Thai and Chinese always did. An
  embed whose host picked `system` or `serif` keeps that for its text and gets
  the new font for code.
- Icons come in three sizes, 14, 16 and 20 px, and draw the same 1.5 px
  line at each of them, instead of a 2-unit stroke that thinned or thickened
  with the icon. The 12 px icons (compact buttons, copy and remove actions,
  the chat panel's tool rows, the datastore grid's column and file actions)
  are 14 px now, and so are the canvas zoom controls (10 px before) and the
  glyphs in a node's run badge, which grows from 18 to 20 px to hold them.
  A node's glyph on the canvas keeps its tile size and zooms with the canvas,
  so its line scales with it. `pnpm lint:tokens` fails on any other icon
  size.
- **Wires between nodes are smooth curves.** A main wire was drawn as a
  stepped line, so two nodes whose handles sat a few pixels apart got a small
  kink in the middle of the wire. A wire whose target is ahead of its source is
  now one smooth curve, whatever the vertical offset, still ending in its arrow.
  A wire that runs backwards (a loop back to an earlier node) is routed out,
  down under both nodes and back in, with rounded corners, so it never crosses
  a node; its label sits on the part that runs under them. Attachment wires
  (model, memory, tools) keep their dashed curve. Saved workflows and the edge
  type names are unchanged.
- **An n8n import switches off the nodes no trigger reaches, instead of
  refusing the workflow.** n8n saves and runs a workflow with nodes left beside
  its flow (a leftover branch, an example, a chain whose trigger was deleted,
  an agent nothing feeds with its model and tools) and never runs them. The
  importer now imports each such node switched off, with one `lossy` note
  saying it is not connected to any trigger, so n8n never ran it; blocking
  issues about that node's own configuration (a credential to attach, an
  unsupported-node placeholder) become `lossy`, because a node that never runs
  cannot stop the workflow. It only does this when a trigger reaches at least
  one other node, and never for a node that an edge the import could not carry
  would have reached, or for an unsupported node that nothing feeds and what
  follows it, since that may be a trigger the import could not carry (a GitHub
  Trigger, say), whose issue keeps blocking; a node n8n had already switched
  off keeps its own flag and gets no note. Export writes the switched-off nodes
  with `disabled: true`, so they show switched off in n8n. The compiler accepts a disabled node no trigger reaches,
  leaving it out of the input, port, tool-name and loop checks, and a manual
  run leaves it out of the graph, so it never runs and an edge out of it cannot
  hold up the node it feeds. An enabled node no trigger reaches is still
  refused as disconnected, so a workflow built here is checked as before.
- **A required field is reported once, by its label, and the badge and the
  run agree on what "empty" means.** A required parameter now counts as
  missing when it is absent, blank text, an expression with nothing to
  evaluate (empty, or only `{{ }}`, which is what typing `=` into an empty
  field leaves), a resource locator with nothing chosen, an empty list, or a
  list-valued fixedCollection with no entry (`config.required`; before, only
  an absent or null value was, so `url: ""` passed the compiler and failed in
  the node's validator or the run). "Blank" is one explicit set of white-space
  characters on both sides. The editor's live check is a port of the same
  rule, and both read one shared fixture
  (`internal/property/testdata/required.json`), so a node badged while you
  edit is exactly a node activation refuses. The issue reads `node "http": url
  is required` instead of `node "http" requires parameter "url"`, and when the
  node's own validator only says the same thing (`url is required`, or
  `toolDescription is required so the model knows when to call it`) it is
  folded into that one issue, keeping the validator's wording, instead of a
  second `configuration is invalid` line. In the editor each empty field is
  its own issue named by its label ("Tool description is required"), with the
  validator's reason kept after it when the server gave one; a node with
  several lists them all on its badge and accessible name; a field the server
  refused is listed once ("Call API: URL is required") and leaves the list the
  moment it is filled, without a save or a run. A refusal for a pinned or
  disabled node, which the live check does not look at, stays listed until
  the server is asked again. Fields where a blank value has a meaning at run
  time are no longer required: the Question and Answer chain's Question, the
  Information Extractor's Text, the Text Classifier's and Sentiment Analysis's
  Input Text (left empty, each reads the item's `chatInput`), Host Event's
  Events (left empty, the trigger listens for nothing), and PostgreSQL's
  Schema (left empty, the table name is not qualified and the connection's
  `search_path` decides). The Data table node's table picker is hidden, and
  no longer required, for Table: Create and Table: List, which act on no one
  table.

  **Upgrade:** the stricter rule applies where a person is checking a version
  on its way in: `POST /workflows/validate`, activation, publishing a version
  (rolling back to an earlier one included) and a manual run. There a
  workflow with a blank required field, on any branch, is now refused with a
  `config.required` issue naming the field, where before it was accepted
  (and the node failed only if it ran). A version that is already active is
  not refused at run time: its webhook, schedule, poll, host-event,
  sub-workflow and error-workflow runs, a resumed wait and the retry of such
  a run recompile it under the earlier rule (only an absent field is
  missing), so nothing that runs today stops after the upgrade. Its next
  activation or publish applies the new rule, so open such a workflow in the
  editor, where every blank required field is badged, and fill or remove it
  before publishing. Anything that matches the compiler's message text should
  now look for `<field> is required` instead of `requires parameter
  "<field>"`; the `config.required` code and the issue's path are unchanged.
- **A credential's name is capped at 120 characters.** Creating a
  credential, or renaming one, through the API, the dashboard or an embedded
  editor is now refused with a 422 on `name` ("Name must be at most 120
  characters; this one has N.") when the name, trimmed of surrounding
  whitespace, is longer than 120 characters. Characters are counted, not
  bytes, so a name in a non-Latin script gets the same 120. A credential
  saved earlier with a longer name keeps it: it still lists, runs and
  refreshes, and an update that sends the same name back is accepted. In a
  node's credential picker a long name stays inside the panel, cut off with
  an ellipsis, with the full name in the select's tooltip.
- **The Gmail Trigger emits the whole message, not only its id and
  threadId.** With Simplify on (the default) each item is the simplified
  message the Gmail node's Get emits, which still carries `id` and
  `threadId`, so expressions that read them keep working. With
  `simple: false` the item is Gmail's own full message resource (`payload`,
  `headers`, every part), not n8n's parsed-mail shape (`text`, `html`,
  `from.value`…), so expressions written for n8n's unsimplified trigger
  output need rewriting.
- **Save is the editor toolbar's one filled button while there is something
  to save.** It now carries its label and fills with the accent colour as
  soon as the workflow has unsaved changes; once saved it drops back to an
  outline, so the canvas Execute is the only filled control left. The back
  arrow beside the workflow name shows a tooltip like the other icon buttons.
- **The import report reads each cause once, and a node's name shows the
  node.** The report was a five-column table that put the reason past the
  right edge of the drawer, and a workflow with five nodes of one unsupported
  type repeated the same sentence five times. It is now a list: the reason
  first and wrapping, then the nodes it hit ("3 nodes: …", six names and a
  count of the rest), the source type with its versions, and the field. In
  the editor's import report and paste report, a node's name selects it and
  moves the view to it; a node deleted since stays plain text. The
  post-import dialog no longer scrolls sideways.
- **Editor controls name their keyboard shortcut.** Hovering Undo, Redo,
  Tidy up, Save, Add step, Execute, Keyboard shortcuts and the canvas zoom and
  fit buttons shows the key that does the same thing, printed for the
  platform (`⌘Z` on a Mac, `Ctrl+Z` elsewhere; Undo and Redo used to show
  `⌘` everywhere). Each also carries the key in `aria-keyshortcuts`, and the
  canvas zoom buttons now ease like the zoom keys do.
- **One tab style across the editor's side panels.** The node inspector's
  Parameters | Settings, the run panel's Node data | Console and the version
  history's Versions | Publish timeline now draw their tabs the same way:
  28px tall, 13px at weight 500 in every state, and a 2px `--kf-selection`
  underline under the selected tab. The version history used the generic line
  tabs (14px with a foreground underline), and the other two changed weight
  when selected, which nudged their neighbours. The version history keeps the
  library's keyboard handling.
- **On/off settings are switches, and Fixed | Expression shows both modes.**
  A boolean node parameter (Send headers, Follow redirects…) and the node's
  Disabled and Display note in flow settings are now switches instead of
  checkboxes in a bordered box; a parameter's label still turns it on and off.
  The control above a field that says how its value is given now reads
  "Fixed | Expression" as one 24 px switch with the mode in force filled,
  instead of a small mono "fixed"/"expr" chip; Set and key-value rows and the
  tool-input columns ("Fixed | Model") use the same control. Screen readers
  hear the same switch, name and state as before.
- **Node colours say what a node does, and the tile around it stays neutral.**
  The building blocks are drawn in six family colours (trigger, AI, flow,
  data, utility, and integrations), so a canvas reads by role at a glance;
  an integration such as Slack or Postgres keeps its brand hue, evened out to
  the theme's glyph lightness so a black or neon brand colour still reads.
  The tile outline and the ports no longer take the node's colour: every
  tile idles in one neutral outline, ports match the edges, and a port you
  hover or drag from lights in the selection colour. Node picker rows are
  40 px tall, the row the keyboard is on shows a selection rule on its left
  edge in both themes, and a category's heading stays in view while you
  scroll through its rows.
- **Typing `{{` turns a text field into an expression everywhere.** A plain
  field, a Set row and a key-value row now follow one rule: typing `{{`
  switches to Expression with the closing braces added and the caret left
  between them, and a lone `=` in an empty field opens an empty expression
  (a pasted `={{ … }}` drops the `=`). A multi-line Set or key-value value
  stays multi-line once it is an expression. A field that already held a literal `{{`
  while Fixed stays Fixed when edited, which is how such text is kept.
  Before, only Set and key-value rows switched, and any edit to a row that
  held `{{` flipped it. A Set row now puts its name beside a type select that
  reads in full ("String", not "stri") and the Fixed/Expression switch beside
  the value it changes, and a yes/no field reads On or Off instead of
  Enabled or Disabled.
- A step's credential picker can make a new credential in place: its list
  ends with "New … credential", and the "no credential yet" hint opens the
  same form over the canvas with the type already chosen. The saved
  credential is attached to the step at once; the editor no longer sends you
  to the Credentials page and away from unsaved work. The form itself is now
  one component shared with the Credentials page.
- The node view's empty Input and Output panes carry an Execute step
  button, so a step can be run from the place that says it has no data yet.
- A step that can sign in more than one way (HTTP Request: basic, header,
  bearer, query or custom auth) asks for the way first, under
  Authentication, and then shows the saved credentials of that way only,
  instead of a credential picker for every type at once.
- A workflow is turned on and off with one switch: in its row on the
  Workflows page (in place of the Activate/Deactivate button) and in the
  editor's header, beside the word Active or Inactive (in place of the power
  icon).
- The editor canvas has one filled button: Execute workflow, now at the
  bottom centre on every screen size (it was phone-only). The toolbar's Add
  step and Execute became outlined, with their shortcuts in the tooltip, and
  toasts sit above the canvas button. The canvas grid dots use the
  `--kf-grid-dot` token at 1.5 px, so the grid reads in both themes.
- The node picker opens as a full-height panel on the right edge of the
  editor, with a visible title, instead of a centred box over a blurred
  canvas, so the canvas stays in view while you choose the next step.
- Fair claiming across tenants. A free worker takes the oldest queued run of
  the tenant with the fewest runs in progress, so one tenant's burst no longer
  holds every worker while others wait.
- The web editor builds on SvelteKit 3.1, TypeScript 6 and Vitest 5.
- **Breaking:** `--skills-used` is only accepted by verbs that write to the
  server; a read given it fails with an unknown flag (exit 2) instead of
  dropping the value. To upgrade, drop the flag from read commands in scripts
  and agent prompts; nothing was ever recorded for them.
- **Breaking:** MCP tool names use underscores throughout:
  `workflow_get-version` is now `workflow_get_version` and
  `workflow_publish-events` is `workflow_publish_events`; no other tool
  changes name. To upgrade, rename them wherever a client lists tools by name —
  an auto-approve or allow list, an MCP Client Tool's Tools to expose or Tools
  to hide, a prompt. A call to an old name is refused with invalid params
  naming the new one, rather than run.
- Simple Memory is durable by default: its conversations are kept in the
  server's database rather than the process, so they survive a restart and
  are shared by worker processes. Set `ai.memory_store: memory` for the old
  in-process behaviour. The chat panel's memory notice no longer says a
  restart forgets the conversation.
- **The Indonesian editor speaks one language.** The descriptions and settings of
  28 common built-in nodes, the settings every node has and the true/false
  branches are translated, where only the editor around them was. Nodes keep
  their English names (Set, If, Merge) and are also found by an Indonesian word.
  A workflow is now called "otomasi", and terms that read stiffly in Indonesian
  (trigger, run, expression, credential, error) stay the ones people use. English
  is unchanged.
- **A failed step says what went wrong first.** The run view and the editor show
  the sentence the service answered with; the method, path, status and error code
  are folded under "Technical detail".
- **An embedded run reads for the host's customer.** The run's id is folded under
  "Technical detail" and a node's panel shows the node's name instead of its type
  id; the dashboard keeps both in view. A step that put out one item opens as its
  fields rather than as a table with JSON in its cells. On a phone, a run's start time no longer
  runs into its duration in the embedded list.
- **An embedded editor has one Execute button**, the one on the canvas. The
  toolbar's second one is gone there, and a session minted with `testRuns` shows
  a "Test run" label in place of a switch that could not be switched. The
  dashboard's editor keeps both.
- **Searching the node picker finds a node by what it does.** The labels of a
  node's operations count, and so does a query whose words are all there but not
  side by side. A pack can add search words of its own with `aliases`.
- **The embedded data table reads like a table, not a schema.** Columns have
  titles ("Full name", "Created") without their types, dates and yes or no follow
  the reader's language, and a UUID is cut to eight characters with the whole
  value on hover.

### Fixed

- **A Merge after an IF or a Switch was skipped, with every step after it**, when the branch
  that was not taken had two or more steps, and the run read succeeded. Compare Datasets too.
  0.1.0 has this fault.
- **A Merge in a Loop Over Items ran for the first batch only, and the loop stopped there.** It
  runs for every batch now. 0.1.0 has this fault.
- **A Loop Over Items with two ways back**, such as both arms of an IF, put items through its
  steps twice, or never ended. It now waits for everything that leads back to it.
- **Runs that append to one Google sheet or Excel worksheet at the same time keep each other's
  rows.** One could write over the other's, and both read succeeded. Excel also appends below
  a sheet's only heading. Separate server processes can still choose the same row.
- **A finished run is not repeated when the database was away or the disk full.** It is stored as
  soon as that works again. It started over a minute later, and sent its requests twice.
- **Execute Sub-workflow hands over the files on the items**, and returns those of the sub-workflow.
- **A loop that pauses in every round no longer fills the disk.** It kept a full copy of its run for each
  Wait after an interval or until a time. 0.1.0 has this fault. A loop that waits for an approval, a
  form, a webhook or a chat answer still does, until the run is deleted, and runs from before the
  upgrade keep their copies: `execution.retention` clears both.
- **No step deletes or changes rows because an expression came to nothing**: Google Sheets' Delete and
  Clear, patterns in data tables, PostgreSQL, MySQL and Supabase, row limits, and Increment. The
  step fails instead. 0.1.0 has these faults.
- **A Wait with an amount that comes as text waits**, and so does its *Limit wait time*. 0.1.0 went on at
  once, without the call or the approval.
- **MySQL and MariaDB store today as today.** In Asia/Jakarta, `{{ $today }}` went into a `DATE` column as
  the day before, and a row that Select read could not be written back. 0.1.0 has this fault.
- **Columns with a dot, a comma, a colon or a space at the end are found**, such as `No. HP`, in Sort,
  Summarize, Aggregate, Remove Duplicates, Merge, Compare Datasets, Split Out and Edit Fields.
  They found nothing and did not say so.
- **Dates keep their day and their form on the way through a workflow.** In Jakarta `{{ $today }}`
  did not equal today's date in a condition, and a date inside an object got quotation marks or was
  refused by HTTP Request, data tables, SQLite and MySQL. Conditions also read `2026-02-01T05:30`.
- **Loop Over Items works through more than 100 batches.** It failed at the 101st. A loop the old
  editor made keeps its *Maximum iterations* of 100: raise it.
- **Schedules keep to their time zone.** The Schedules page showed 09:00 in Jakarta as 09:00 UTC,
  and pausing the schedule there moved it. A time that the clocks jump over runs when they do,
  7 is Sunday, and a schedule fires once after a long outage.
- **One polling trigger whose service does not answer no longer delays the others.**
- **AI steps work with more models and servers**: tools with Gemini's thinking models, *Maximum
  tokens* with OpenAI's reasoning models, errors sent with status 200, answers in a code fence,
  and documents of several hundred chunks. The MCP Client lists every page of a server's tools.
- **A rate limit in the middle of several items is waited out**, in Telegram, WAHA, Slack, Discord,
  Outlook, Excel and Google. The step failed, and running it again sent the first messages twice.
- **Many waits that end together go on in time.** With 1,000 on a small server, the last run
  went on more than a minute late. A wait that ended while the server was down goes on as soon
  as it starts.
- **The editor keeps what you type.** Emptying an expression field moved the focus to the page,
  where Backspace deleted the step. `1.05` in a query parameter or header was saved as `15`,
  and *Save mine anyway* saved the version that had been refused.
- **A short network drop no longer shows "Run failed"** while the run goes on. The editor says
  that the server does not answer, and shows the real end when it comes.
- **A file that comes without a type gets one**, from its name or its first bytes. *Transcribe
  audio* and the steps that look at a picture refused voice notes and photos from Telegram.
- **A trigger's *Only run when* uses the workflow's day.** In Jakarta, a condition on today
  dropped every call between midnight and 07:00.
- **The Date & Time node writes Luxon's tokens**, counts in its Timezone, and adds months as
  Luxon does. The [upgrade guide](docs/src/content/docs/operate/upgrades.md#what-changed) has
  a table. A month added with `.plus()` in an expression follows the same rule.
- **An imported Date & Time node keeps its format, defaults and time zone.** *Get current date*
  gave yesterday until seven in the morning in Jakarta. Import such a workflow again.
- **An export to n8n writes what n8n's nodes read.** The JSON of Edit Fields and Respond to
  Webhook, the SQL of version 1 database nodes, large numbers in bound values, and Ollama and
  Gemini embeddings went out wrong or not at all.
- **The import and export reports name what stays behind**: an extractor's optional
  attributes, *Duplicate Item*, a trigger's *Only run when*, a query's row limit and others
  went missing without a line.
- Saving a step with a long list of small items takes less memory, and so does a Wait in such a
  run. The memory a server sets for its large runs counts both in full now. On a small
  server, a very large run with a Wait can fail for that now, with a message that says why.
- Stop and Error keeps n8n's error object, a version 1 PostgreSQL node its number format, a
  Webhook with several methods n8n's default of GET and POST, and an MCP Client Tool its time
  limit.
- **Response headers of a Webhook or API Endpoint go with every answer of the workflow.** They
  were sent only with an immediate one.
- Whole numbers above 2^53, such as another system's IDs, are no longer rounded after a Wait
  or in a queued run.
- After a Wait, a run keeps its history from before the wait when the server dies, and a
  manual run keeps what it changed in `$getWorkflowStaticData`, for itself alone.
- `parseInt`, `parseFloat` and `Number` read text as JavaScript does: `parseFloat('12px')` is 12.
  `Array.from(list, fn)` uses its function.
- An error in an expression names a list or an item. It wrote all of it into the log.
- A column mapped by hand has a Fixed/Expression switch, and `{{` typed there makes an
  expression. Clearing a number or a date leaves the column out instead of writing 0.
- A step's badge and the Logs column count its runs, not its tries, and the page of a run says
  how many attempts failed.
- **Files keep their names and their letters.** Extract From File reads CSV and JSON saved by Excel or
  Notepad, the Email and RSS triggers read other character sets, and names with quotes, accents or
  repeats survive Send Email, HTTP Request and Compression.
- Data tables: an update of more than 32,000 rows no longer ends in an error, filters on
  `createdAt` miss no row, `like` works on every column of PostgreSQL, an export that breaks off
  shows as failed, and a negative number is exported as a number.
- PostgreSQL steps take a number for a text parameter, and give bytes that are no text as hex.
  Insert and Update work in a workflow made over the API, by the CLI or by an agent.
- *Run to this node* with another input runs every step that the input can reach.
- A Wait for an approval with a time limit takes the answer, and its page says until when it waits.
- When a server dies while a workflow waits for a sub-workflow, the sub-workflow runs again once,
  not twice.
- A step that sends a `POST` no longer fails now and then with `EOF` because the service closed an
  unused connection.
- The JavaScript of Code steps: `sort` keeps equal items in order, `-0` counts as in Node.js,
  `break` in code that never runs leaves the loop alone, and `throw { message }` shows its message.
- A Code Tool gets a query that the model sends as a number. It got an empty text.
- WAHA, Telegram and other packs send a JSON field built by an expression as an object, no longer
  as text.
- An expired Google sign-in names the credential in the run's error and says to connect again.
- An n8n import keeps the settings of older If, Filter, Set, Merge, Markdown and HTML nodes, and an
  export writes number conditions and Merge by fields as n8n reads them.
- **An agent connected over MCP sees the rows of a Data table step**, and the whole answer of a
  workflow it calls as a tool. Clients that speak revision 2024-11-05 can connect.
- The CLI says where a JSON file is broken, and that an address needs `http://`. `kilasflow api
  --query` warns about a parameter the operation does not have.
- A server started with another encryption key than its credentials were saved with says so.
- Values that PostgreSQL cannot store, blank emails and blank event types answer `422`, no longer
  `500`. A schedule for a workflow that does not exist answers `404`.
- **An embedded editor stays with its run and its unsaved work when the session is renewed.** It
  showed "Run failed". Copying and pasting steps works in Chromium, and `unauthorized` is sent
  again until the session is renewed.
- In the editor, steps moved with the arrow keys are saved, *Delete* on a panel's switch or
  button leaves the step alone, and a double click on a button leaves its dialog open.
- More than 100 rows of a data table can be deleted at once, and a value that does not fit its
  column stays in the cell with the reason.
- On SQLite, a request waits up to 5 seconds while another program, such as a backup, writes to
  the database. It failed at once. A full disk answers `503` with `Retry-After`.
- On SQLite with a slow disk, clearing old records and old runs holds up webhooks far less. With large
  runs and little memory a webhook can still get a `503`. More memory or PostgreSQL avoids that.
- A server with many finished Waits finds the ones whose time is over without reading the others.
- Webhooks that are answered at once take less memory when many come and the database is slow.
- On a small server, a large run that finds no memory at a Wait starts again, and a Code step's wait for
  memory no longer counts toward its time limit.
- In a small container, Code steps that wait for memory begin in the order they came.
- A calculation or a dotted field name past 1,000 levels fails its step with an error.
- When a service refuses a node pack's call, the run shows the service's own sentence first.
- Undoing **Tidy up** on 300 steps no longer stops the page, and an imported Switch with six or
  more outputs no longer covers the step above it.
- Connecting an OAuth2 credential again while a run refreshes its token keeps the new sign-in,
  and a refresh no longer writes over a credential saved or deleted meanwhile.
- **`workflow validate` reports an expression that reads a name with no value**, such as
  `{{ $foo.x }}`, and `pack validate` a credential or parameter that points at nothing.
- A list filter that cannot be read is refused with `422` and no longer left out. `isEmpty` and
  `isNotEmpty` on rows take no value.
- A run refuses an input that is not a JSON object, with `422`.
- `kilasflow` prints the server's reasons for a refusal, up to 20. The MCP tools speak of their
  properties, such as `confirm`, and no longer of flags.
- `editor.run()` in an embedded editor says why when it starts nothing. It answered `ok`.
- The server no longer warns at boot about the CLI's own variables, such as `KILASFLOW_TOKEN`.
- A Wait whose saved state cannot be read no longer holds up the ones after it.
- Large numbers stay as they are written where a run's data is masked.
- A panic in a database driver no longer leaves a connection open on the MySQL server.
- **`$('Node').item` finds its item behind a node that a loop leads back to**, such as an HTTP
  Request that is tried again, and behind the error output of a Database Transaction. The run
  failed there with "the item being processed lost its lineage".
- Response headers of a Webhook trigger are exported to n8n. They were lost.
- Changing a credential's `hostname` asks for its stored secret again.
- Deleting a workflow also removes its polling state.
- An n8n import no longer loses a value without saying so. Database writes from every
  version of the PostgreSQL and MySQL nodes keep their columns, HTTP Request versions 1
  and 2 keep their method and body, a Wait keeps its limit, and a flat schema becomes an
  Information Extractor's attributes. Whatever a node here cannot evaluate is named in
  the import report, and is `blocking` where it decides what the node does. Import a
  workflow again, or compare it with the original, if you imported it with 0.1.0.
- A form whose workflow pauses for up to two minutes shows its next page or its ending,
  instead of "Form submitted" at once.
- The page shown while a form's workflow is still working continues by itself, and a
  reload of a form's ending shows the ending again.
- Expressions inside the rows of Google Docs and Discord export to n8n correctly.
- On a narrow screen, Escape in an open list closes the list, not the whole node panel.
- A step's toolbar stays whole on a phone.
- **A step of a cancelled run no longer goes missing from its history on SQLite.** When a
  run was cancelled at the very moment one of its steps was being stored, SQLite's
  driver skipped the write and reported success.
- <a id="dates-in-expressions"></a>**Dates in expressions are written and read as Luxon does it**, which is what
  the patterns in imported workflows expect. Some gave a wrong value without an
  error. These answer differently now, here for a workflow in Asia/Jakarta:

  | Expression | Before | Now |
  | --- | --- | --- |
  | `toFormat('Z')` | `+07:00` | `+7` |
  | `toFormat('ZZ')` | `+0700` | `+07:00` |
  | `toFormat('ZZZ')` | `ZZZ` | `+0700` |
  | `toFormat('S')` at 250 ms | `2` | `250` |
  | `toFormat('DD')` | `December 23, 2026` | `Dec 23, 2026` |
  | `DateTime.fromISO('2026-12-23')`, `'2026-12-23'.toDateTime()` | midnight UTC | midnight in the workflow's zone |
  | `DateTime.fromISO('2026-12-23T09:30')` | an error | 09:30 in the workflow's zone |
  | `DateTime.fromISO(text, {zone: …})`, `DateTime.fromFormat(text, pattern, {zone: …})` | the zone was ignored | text without an offset is read in it |
  | `(1766457000).toDateTime('s')`, and `'us'`, `'excel'` or a pattern | the format was ignored | read in that format |
  | `DateTime.fromFormat('09:30', 'HH:mm')` | 09:30 in the year 0 | 09:30 today |
  | `DateTime.fromFormat(text, 'yyyy-MM-dd HH:mm:ss.SSS')`, or with `+7` for `Z` | an error | read |
  | `'2026-12-23T09:30+24:00'.toDateTime()` | a date that failed the run when it was saved | an error in the expression |

  `format` is the same as `toFormat`, and `fromFormat` reads `Z`, `ZZ` and `ZZZ`
  the same way. A zone may also be an offset: `'UTC+7'` or the minutes, `420`.
  New tokens: `ZZZZ`, `D` to `DDDD`, `t` to `ttt`, `T` to `TTT`, `f` to `fff`, `F` to `FFF`,
  `MMMMM`, `LLLLL`, `ccccc`, `EEEEE`, `W`, `WW`, `G`, `GG`, `GGGGG`, `u`, `uu`, `uuu`, `kk`,
  `kkkk`, `qq`, `yyyyyy`, `o`, `ooo`, `X` and `x`. Put words in single quotes. A workflow
  that wrote an offset for an API with `ZZ` and wanted `+0700` needs `ZZZ`. The Code node is as it was.
- **Documents are stored when a trigger starts the workflow.** A form, a
  webhook, a schedule or a chat ran as far as the Default Data Loader; the
  Vector Store behind it, and its embeddings, never ran, and the run read
  succeeded. Only a manual run stored anything, and in a loop it stored the
  first batch alone. The store now runs for each batch, and is skipped when the
  loader read nothing. Look at such a workflow before you upgrade: it will call
  the embeddings API and write to the collection, and clear it first where
  **Clear Store** is on. A run that read succeeded can now fail at the store, and
  a webhook that answers with the last node answers with the store's output. A
  Default Data Loader that is switched off hands over nothing. With
  two loaders on a store inside a loop, the store runs once and the loop can
  stop there, so the steps after it are skipped. 0.1.0 had this too.
- **Files work after a pause.** Once a run had gone on after a Wait, a Send and
  Wait for Response, a form page or a review, the nodes that open or make a file
  failed, saying the run or the install had no binary storage: approve a
  picture, then post it, could not work. An AI Agent answered without seeing the
  picture, and an HTTP Request on *Autodetect* handed on a file as text. The run
  now has its files after the pause as before it, whichever worker goes on with
  it. 0.1.0 had this too.
- **A webhook that answers from its last node no longer answers with a chat
  model's settings.** A model, embeddings node or tool runs even where the node
  it serves is on a branch nobody took, or fails and the workflow goes on. When
  it was the last to succeed, its settings were the answer: the provider's
  address, the model's name and the credential's id, though not the key in it.
  The answer is now the last step that ran, for a webhook, an API Endpoint, a
  form and a chat. 0.1.0 had this too.
- **A workflow that answers what it receives no longer answers itself.** The
  Gmail Trigger started for the mail its own workflow sent and for drafts, so
  "reply to every new mail" replied to its own reply at the next poll, to the
  customer again, without end. It leaves both out, unless its search or label
  filter asks for them; mail you send to yourself still arrives. The Slack
  Trigger leaves out what its own app posts, shares or reacts to, and the
  WhatsApp Trigger what became of the messages you sent; each has an option that
  brings them back.
- **A mail server that takes the connection and then says nothing is given up on.** Send
  Email, the Email Trigger (IMAP) and a credential's test end with the run, on Cancel and
  after 30 seconds of silence, and the error says to check the port and the encryption. A
  server that has the whole message gets ten minutes to accept it, and a slow mailbox hands over
  what a poll had time to read.
- Cmd/Ctrl+Enter, a chat message or a host's `run` right after Save is no longer
  lost: it waits for the save that is on its way.
- A run that runs out of time while it waits for another process to refresh an
  OAuth2 token is told of its deadline, not that the refresh could not be
  claimed.
- Sending a hosted form twice, or reloading its thank-you page, no longer
  starts a second run; the button says "Sending…".
- A data table made while a step was open shows in the step's list at once.
- Typing the closing braces of an expression no longer doubles them.
- A chat shows its address as soon as it is made public and saved.
- Wires of Switch and Text Classifier stay on their own rule when rules are
  added or removed.
- An agent's Memory and Tools "+", and the "+" of the last step, are no longer
  covered by a toolbar or the panel.
- A refused data table cell keeps what was typed, and Ctrl+S saves a sticky
  note while it is being written.
- An API's error in a run names the field that was wrong.
- While the server restarts, the app keeps its navigation and opens the page
  you asked for once it is back; an embedded editor can load again after an
  error and recovers when its host renews the session.
- The dialog that shows a new key once cut off its Copy button, and one long
  variable made Settings wider than the window.
- An edit in a data table went back to the first page, and a search without a
  match said the table had no rows.
- JSON typed in a node's field is saved by Ctrl+S from inside the field.
- Google Drive's Share and Delete act on the folder named in the step, not on
  the incoming item's `id`.
- Gmail's Search and Filters work together, and dates without an offset use
  the workflow's time zone.
- Forms accept decimals in number fields, and turning off the attribution also
  applies to the thank-you page.
- Focus returns to where it was after dialogs, renames and the shortcut list,
  which now closes on Escape.
- A refused activation lists each problem once, and pasted or added steps land
  clear of others and in view.
- A step moved with the arrow keys is an unsaved change, so it is saved.
- When a sign-in ends while a workflow has unsaved changes, the page stays and
  offers the sign-in in a new tab; it used to leave and drop them.
- The pages that create the owner account and sign in say what is wrong in the
  visitor's language.
- The pictures of the RSS, Email, text classifier, extractor, summary,
  sentiment, Q&A and retriever nodes show on the dark canvas; they were drawn
  black.
- **The Google Drive node takes a link wherever it takes an id**, also one that
  comes from the data, as a listed file's `webViewLink` kept in a sheet. It was
  sent to Drive as an id and not found. The name of the file's field among the
  node's options is read too.
- **An import from n8n reads a lone `=` as n8n does.** A Drive folder written as
  `=1AbC` kept the `=` in its id, and a Google Sheets column whose text has
  `{{ }}` without being an expression was run as one; it is kept as text, and the
  import says so.
- **An answer or a file past the size limit names the settings that raise it**,
  `outbound.max_response_bytes` and `binary.max_bytes`.
- Publishing a revision, in the version panel or over the API, registers its
  triggers with their services, as activating does. Going back to an older revision
  whose trigger the running one no longer had could leave a workflow active without
  receiving anything. When a service refuses, the revision that was running keeps
  running and the panel says why.
- A custom node whose output panics as it is written no longer ends the server
  from an endpoint or webhook that runs in the process that took the request:
  its run fails, and the next one starts.
- An n8n node with an operation KilasFlow does not have no longer imports as
  another one. It is blocking in the report and cannot be activated. n8n's Send
  Email node set to *Send and Wait for Response* imported as a plain send, with
  nothing in the report. Such a node failed on every run because it had no
  message to send, or, when a text or HTML body from an earlier setting was
  still in it, mailed that and carried on without waiting for an answer. A Send
  Email node already stored with an operation it does not have is refused at
  activation.
- An n8n node that KilasFlow has no equivalent for, and that was switched off in
  n8n, stays switched off and no longer keeps the workflow from activating.
- A mail that the server accepted counts as sent even if the server then closes
  the connection without a goodbye. The Send Email node failed there, so a retry
  sent the mail again.
- Send Email accepts recipients with a name, such as
  `"Doe, Jane" <jane@example.com>`.
- Expressions in the options of n8n's Send Email node, such as CC, import as
  expressions instead of plain text.
- A form's dropdown choice that is an expression is no longer empty in an export
  to n8n.
- **Polling triggers poll when their Poll Times say.** The Gmail, Email (IMAP),
  Google Calendar, Drive and Sheets, and RSS triggers polled every minute on
  *Every Day*, *Every Week*, *Every Month* and *Custom*, and read only the first
  of several poll times. They now follow all of them, in the workflow's timezone
  or the server's default. The first look still comes right after activation, so
  what arrives before the first poll time is not missed. The editor shows Poll
  Times as a form; it showed an empty group.
- **New poll times take effect when you publish them**, also when a poll is
  running at that moment. Before, a trigger that polled once in two hours kept to
  the poll it had planned.
- **The Google Calendar trigger works when it polls rarely.** Google keeps changes
  for some weeks, and less for some calendars. A trigger that asked further back
  started over and reported nothing. It now reads the calendar itself and reports
  every event created or updated since its last poll, and the cancelled ones that
  Google still returns. A single cancelled date of a repeating event starts one
  run, not two.
- **A poll that finds many items emits all of them.** The RSS trigger lost every
  new entry past the 20th in one poll, the Gmail trigger every message past the
  first 100 changes, or past the newest 25 after a long pause. The rest now
  follow a minute later. An RSS feed with more than 200 entries no longer emits
  its old ones over and over.
- **The Gmail trigger's filters hold for every poll.** Search, sender, labels and
  read status counted for the first poll only; after it, any new mail started a
  run. A search with a quote left open no longer swallows the filters after it.
- **The RSS trigger starts over when its feed URL changes**, instead of starting
  runs for what the other feed already holds. The first entry of a feed that was
  empty at activation now starts one.
- A weekly or monthly time in an imported n8n Cron node that leaves out its hour
  runs at 14:00, n8n's default, instead of midnight.
- Dates compare in expressions. `{{ $now > $today }}`, `<`, `>=` and `<=` were
  always false, and `{{ $now - $today }}` gave nothing, without an error; an IF
  built on one took the wrong branch. They now compare by instant and subtract
  to milliseconds. `==` between two dates still asks whether they are the same
  instant, and `$now` stays the same instant for all of a node's fields.
- The Sort node, and Summarize's Min and Max, put date values in time order
  when they have different offsets or fractions of a second.
- An expression previewed against a run reads `$now`, `$today` and `DateTime` in
  the workflow's time zone, else in `execution.default_timezone`, as the run
  did. It always answered in UTC.
- `$execution.test` is there in JavaScript code (Code, Code Tool, Sort by code),
  as in an expression. It was undefined, so a script that checked it called real
  services in a test run.
- A bug that made a node panic no longer stops the whole server, and the runs
  of everybody else with it. The node fails with "the node stopped because of a
  bug in KilasFlow", Continue on Error and the error workflow work as for any
  other failure, and the details are in the server's log only. Such a node is
  not tried again, even with Retry on Fail, since it may have sent something
  already. A trigger that panics while it is polled fails that poll alone.
- A sub-workflow whose output cannot be stored ends as failed. Its run stayed
  "running" and was started again when its lease ran out.
- A tool that stops because of a bug tells an MCP client only that it failed.
- A WebAssembly node pack built with `pkg/sdk` runs. Its answer was refused with
  "neither a list of items nor a list per port". A module that prints a bare list
  still works.
- A WebAssembly pack in `item` mode, the default, runs for every input item. It
  did not get past the second.
- A WebAssembly pack says which input item each of its output items came from, so
  `$('Node').item` works after it. A pack in `batch` mode runs as one call also
  when it continues on error.
- An **Embeddings** node (OpenAI, OpenRouter, Gemini or a local Ollama) that is
  only attached to a vector store no longer has to be fed items. A store built
  in the editor was refused with "requires an incoming main connection"; an
  imported one worked.
- A field that is only a date, such as `{{ $now }}`, is written without quotation
  marks: in Edit Fields (Set) as a string, in a message, a query parameter, a CSV
  or an Excel file.
- Importing an n8n Gemini or Mistral chat model, Gemini embeddings or the Google
  Gemini node names the credential the node here takes. It named one that the node
  refuses.
- **A Coding Agent's prompt can be an expression.** `{{ $json.chatInput }}` was
  refused as an empty prompt, so a chat could not talk to the agent.
  `examples/workflows/coding-agent-chat.json` is a chat with one.
- **The Coding Agent has an icon that says what it is**: a robot between code
  brackets, where it had a folder.
- **`make` works in a Coding Agent's run** where the server has a user of its own:
  the run had lost that user's number.
- **Model calls behind an MCP Server Trigger count.** A tool that asks a model of
  its own, such as the Vector Store Tool, left those calls out of the run's AI
  log when an MCP client called it, so usage metering missed their tokens.
- **An agent exported to n8n keeps its output parser connected.** The switch
  that gives n8n's agent and LLM chain a parser input was left out, so n8n
  dropped the parser when it opened the file.
- **A tool that returns nothing no longer ends the agent's run.** Its empty
  result went to the model with no content, which OpenAI refuses.
- **An endpoint or webhook that ends on a data table answers with its rows.**
  With *Respond* on *When the last node finishes*, a workflow whose last node read
  or wrote a data table answered with the node before it, which was usually the
  caller's own request, headers included. It now answers with the rows, and so does
  a chat, whose visitor used to get an empty answer. A workflow in which nothing
  after the trigger put out an item echoed the request too; it now answers `[]` for
  *All entries* and otherwise `500 {"message":"No item to return was found"}`, as
  the documentation said it would.
- **A run no longer gives up on a token refresh just before it could do it
  itself.** With several servers, a run that found another one renewing the same
  OAuth2 token waits for it, and takes over when that server has died. A database
  that answered late at the end of the wait, two minutes, ended the run with
  "another server has been refreshing its token for too long" instead.
- **The editor says what each parameter is for again.** Every node describes its
  parameters, and since the editor's fields were redrawn none of it was shown. A
  question mark beside a field's name, there when the pointer or the keyboard is
  on the field, opens the description under it. An API Endpoint set to *Fast* says
  what that gives up without being asked.
- **A double click near the right edge of the canvas opens the node.** Its first
  click brought the side panel in over the node, so the second one landed on the
  panel: it selected the panel's text and the node stayed shut.
- **The server no longer warns about settings that are Docker Compose's.**
  Setting `KILASFLOW_HOST_PORT` or `KILASFLOW_IMAGE` in `.env`, as the Compose
  files ask, made it log that the key "matches nothing and was ignored".
- **A workflow can log somebody in with a cookie.** A Respond to Webhook node that
  sent `Set-Cookie`, or a header such as `X-Token`, answered its caller with the
  text `[redacted]`. The caller now gets what the workflow wrote, also when another
  process ran it. Whoever reads the run sees `[redacted]` in those headers, and now
  also for a token inside a JSON body, which was shown in full before.
- An execution's canvas names an agent's ports as the editor does, in rows,
  instead of printing three or four names over each other.
- **An object an expression builds leaves out what is not there.**
  `{{ { name: $json.name, reason: $json.reason } }}` with no `reason` sent
  `"reason": null`, which many APIs read as "clear it". The member is now left
  out, as `JSON.stringify` does it; a `null` you write yourself is still sent.
- **A node pack shows the service's own words in more cases.** An error body such
  as `{"error":{"message":"…"}}` or a problem+json `detail` now ends the node's
  error message, where only a flat `message`, `error` or `description` did.
- **A SQLite path with a `#` in it is refused at start.** SQLite reads `#` as the
  end of the file name, so kilas-flow filled another file than the one you named,
  without its usual safety settings, and the check that keeps workflows away from
  its own database watched the wrong name. The message says which file to move.
- **PostgreSQL nodes work through a connection pooler in transaction mode,**
  such as PgBouncer or Supabase's pooler on port 6543. Queries failed there with
  "prepared statement already exists" or "does not exist".
- **A whole number read from a database is a number to the next node.** An
  integer column of PostgreSQL, MySQL or SQLite, and a data table's `id`, made
  `{{ $json.price * 2 }}` empty, `{{ $json.id > 0 }}` false and
  `{{ $json.qty + 1 }}` text, and failed a strict number condition in IF, Filter
  and Switch, although the run's data showed the number. Integers past 2^53
  still keep every digit when they are passed along.
- **The server's memory no longer grows with every run.** The live event feed
  kept the output of every step of every execution until the process ended. A
  finished run's events are now kept for a minute, and 64 MiB of them at most,
  and those of a run gone quiet without ending for an hour; the stored run is the lasting record, as before.
- A Chat Trigger imported from n8n no longer blocks on a text that n8n marked as an expression but that has no `{{` in it, such as an opening message written `=Hi there!`. n8n's editor adds the `=` to any field switched to Expression and shows such a value as the text after it, so the opening messages, title, subtitle, input placeholder, Get Started label, allowed file types and custom CSS are carried as that fixed text and the chat activates. A text with `{{` in it, allowed origins (which n8n reads without evaluating them) and a text starting `==` are still expressions and still block. See [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md).
- The docs say what a new user can install. The install quickstart, the embed
  quickstart's released path and the SDK guide named `v0.2.0` before it was
  released, so their commands failed; they now start from what works on any day
  and say how to pick a release. `.env.example` no longer says that nothing was
  ever released. [Upgrading from 0.1.0](docs/src/content/docs/operate/upgrades.md)
  gains migrations `000053` and `000054` and the later changes that need an
  action, and a test fails when a migration is missing from it. Pages that
  described embed themes, tenant notifications and the n8n import score as they
  were months ago are corrected.
- A collection's options in the properties panel now follow the parameters as the panel shows them, defaults included. An option that depends on a parameter left at its default, such as a public Chat Trigger's page title under the default hosted mode, was shown as "set but does not apply to this operation".
- An HTTP Request imported from n8n asks only for the credential its
  authentication actually uses. n8n keeps a credential chosen under an earlier
  setting in the node's credentials map (a `googlePalmApi` beside the
  `anthropicApi` the node names, a generic `httpHeaderAuth` beside a
  predefined `facebookGraphApi`) and never reads it, yet the import asked for
  every listed type and blocked when one of them had no KilasFlow
  counterpart. The leftover types are now named in a dropped note, a node set
  to None asks for nothing, and every listed type is still asked for when the
  mode or type is chosen by an expression. A node that lists only leftovers
  still blocks on the type its setting names. The modes follow n8n's
  versions: Basic, Header, Query, Digest, OAuth1 and OAuth2 Auth are read only
  by version 1 (a later node keeping one sent its request unsigned, and now
  imports with None and a note), and client certificates only from version 3.
  The same holds for both HTTP Request Tools, and the template scoreboard
  counts the credentials a node uses, the way the import asks for them.
- **Clearing old runs holds up a busy SQLite server far less.** With
  `execution.retention` set, the sweep that runs every fifteen minutes deleted
  its batches back to back, and SQLite has one connection to share: in a load
  test, clearing 8,500 runs kept webhook callers waiting for up to 23 seconds.
  On SQLite a sweep now works in batches of about 50 ms and rests three times
  as long after each. Two indexes keep those batches short however long the history is.
- A batch of any Loop Over Items no longer starts afresh the 100-pass count of
  a poll through a Wait that the Loop Over Items is not wrapped around, so a
  poll that feeds batches on every pass still stops at its cap.
- A node that ran on an earlier pass of a loop keeps that run as its output
  when a later pass leaves it behind, so a Merge after the loop is handed the
  last real result instead of nothing (the skipped pass is still a row in the
  trace).
- Text that read below 4.5:1 on a live page in the light theme: the canvas
  credit link (2.6:1), the breadcrumb separator (2.9:1), and the Failed and
  Succeeded badges over the page background (4.4:1). The light danger and
  success colours are a step darker, and the canvas badges use a semibold
  weight instead of bold, so every page keeps to three weights.
- The workflows, executions, credentials, data tables, API keys, variables, schedules and endpoint keys lists offer a row's actions the same way: at most one inline icon button, then a "⋯" menu. Deleting and revoking moved into that menu, and no row shows a red button any more; the confirmations are unchanged. A schedule that a Schedule Trigger node manages shows no buttons, only its link to the editor.
- After a row is deleted or revoked, keyboard focus moves to the next row's menu button, or to the list's heading when no row is left, instead of being lost to the top of the page.
- The right rail (inspector, version panel, node picker) opens at its 360px default on a first visit instead of the 320px minimum.
- Right-clicking a node near the canvas's right edge keeps its menu open. Opening the inspector panned the canvas to the node, and that pan closed the menu before anything in it could be chosen; the canvas now moves once the menu is closed. The menu itself is kept inside the canvas the inspector leaves.
- **While its database is away, the server asks callers to try again.** A
  webhook delivery that arrived while PostgreSQL restarted was answered `404`,
  the answer for an address that does not exist, which some senders take as a
  reason to stop. An API key, a signed-in session or a chat's visitor was
  answered `401`, as if the sign-in were no good, and the page of a waiting
  form said that the form was gone. All of them are now `503` with
  `Retry-After`. Nothing was accepted and lost before, and nothing is now.
- A Code node's run no longer stands still until its time limit, which
  happened rarely and under load. A fault in Go 1.26 and later
  ([go.dev/issue/81759](https://go.dev/issue/81759)) could stop the worker
  process that ran the code; the worker no longer reads in the way that meets it.
- **A retry with an `Idempotency-Key` no longer repeats the work of a server
  that was killed.** The answer a key replays was recorded after the run or the
  row it is about, so a server killed between the two left work that the
  retry, once the key's two-minute lease was over, did again. A run, a tool call
  and a datastore insert now commit together with their answer. A repeated
  `POST /events` whose first try ended halfway reaches, within five minutes,
  only the workflows the first one did not, also when it carries no `eventId`.
- A row, credential, variable or schedule that meets a database going away is
  answered `500` and can be sent again. It could be answered `422`, as if the
  request were wrong.
- **A webhook delivery is no longer lost when the server or its database dies
  while accepting it.** The delivery's identifier was remembered before its run
  was stored, so when a crash fell between the two, the sender's retries were
  answered as duplicates for five minutes and nothing ever ran. A retry now
  finds that out and runs the delivery, once. The same holds for an event a
  host publishes with an `eventId`, where a publisher that hung up was enough.
  An API Endpoint does the same, where it used to answer `404`.
- Skeleton rows in the light theme are dark enough to read as placeholders (1.3:1 on the page, was 1.18:1).
- **A short Wait no longer fails its run when the database is slow.** When
  storing the wait took longer than the wait itself, because the database was
  away for a few seconds, the run ended with "the deadline is in the past". The
  pause is simply over then, and the run goes on.
- Start and last-called timestamps in the executions and API tables use tabular figures, and a sticky note's image chip reads in the sans family. Clean reimplementation inspired by n8n's table and canvas UX.
- A Date & Time node exported to n8n put a format's, a rounding's or an
  extraction's date under `magnitude`, which n8n reads only for adding and
  subtracting, and its tokens under Custom Format without setting Format to
  custom, so n8n ignored both; a unit, rounding, part or zone written as an
  expression was dropped. Each now goes out under the name n8n reads.
- A Date & Time node's rounding and comparison now cross to and from n8n's
  version 2 as n8n reads them. Rounding down exported its unit under `to`,
  which n8n reads only for rounding up, so n8n rounded to a month; the unit
  now goes under `toNearest` when rounding down and `to` when rounding up, in
  n8n's singular names (`day`, `hour`). Importing read `to` whatever the
  mode, and an absent unit as this node's day where n8n's default is a month;
  both now follow n8n. A comparison's units went out as `timeUnit`, which
  n8n's comparison does not read, and n8n's list of units came in as nothing,
  so a difference in hours imported as one in days; they now cross as n8n's
  `units` list. A comparison in several units, which n8n splits across them
  (1 day and 3 hours) where this node gives each unit the whole difference,
  imports with a blocking issue asking for one unit.
- A parameter in a Supabase string filter is always one value. Inside parentheses or braces it
  must be the whole value, or sit inside a value in double quotes, as in
  `or=(name.ilike."*$1*")`. Anything else is refused before any request.
- The Question and Answer Chain fills `{context}` in a custom System Prompt
  Template with the retrieved documents (or the item's context field) and
  then sends the question alone as the user turn, as n8n's chain does;
  `{input}` there is the question. Only placeholders written in the template's
  own text are filled, never ones an expression returns. A template without
  `{context}` keeps the reference text beside the question as before. An
  expression in the template is now evaluated per item; it used to be sent to
  the model as its unevaluated marker. Importing a chain before version 1.5
  renames its template's `{question}` to `{input}`, as n8n does when it runs
  one.
- The Information Extractor, Text Classifier, Summarization Chain (version 1)
  and Sentiment Analysis now evaluate an expression in their System Prompt
  Template for each item; it used to reach the model as the unevaluated
  expression. The Summarization Chain's together mode makes one call and
  takes the first item's value.
- The canvas's library credit link renders at the type scale's 11px floor instead of the library's 10px.
- Deleting a schedule, or several ticked workflows, asks in the app's own dialog instead of the browser's confirm box: in the app's language and theme, with a failure shown where it was asked, and with focus on the next row afterwards. When some of the ticked workflows cannot be deleted the rest still go, and the ones that stay remain ticked with the reason; one failure used to stop the rest and leave deleted rows on screen.
- A node whose settings are invalid keeps its "!" mark on the canvas after a run. The badge of the last run used to take its place, which left a red ring as the only sign, hard to tell from a red logo such as Gmail's; the mark now moves to the other corner.
- An imported n8n Extract From File text or JSON read with no destination
  field now writes to `data`, n8n's default, instead of the native node's
  `text`, so the nodes after it find the file's contents. A read's `encoding`
  of UTF-8 and `readAsString` on no longer block the import.
- Microsoft Outlook and Google credentials now refresh under the same
  cross-replica lease generic OAuth2 credentials use, so two servers sharing a
  PostgreSQL database no longer both spend one Microsoft refresh token, which
  Microsoft rotates and refuses the second time. A refreshed Microsoft token is
  also stored when the run that asked for it is cancelled mid-refresh.
- An imported n8n workflow whose Auto-fixing Output Parser had its own repair
  model no longer leaves that model standing wired to nothing, which run and
  activate refused as a node cut off from the trigger. The wrapper already
  merged into the parser it wrapped, repairing through the chain's model; a
  model that fed only the wrapper is now left out with a note, and a model
  that also feeds something else stays.
- An imported AI workflow tool that called an n8n workflow ID now says so as
  a blocking entry, as the Execute Workflow node does; it used to import clean
  and fail when the agent picked the tool. An Execute Workflow node that takes
  its sub-workflow from JSON, a file or a URL is reported too.
- **A run no longer runs twice when the machine wakes from sleep.** A wall clock
  that jumps ahead by more than a worker's lease (a laptop waking, a paused
  virtual machine resuming, a large NTP correction) made every running
  execution look abandoned, so another worker of the same server started it
  again beside the first and its HTTP calls and messages went out twice.
  Workers now notice the jump and give the living ones a lease's time to renew,
  and a server that was paused (`docker pause`, a suspended machine) renews the
  leases of its own runs before it looks for abandoned ones.
- **The template coverage scoreboard counts an HTTP Request's predefined
  credential as attachable.** An HTTP Request in Predefined Credential Type mode
  takes the one signing type it names (OpenAI, Mistral and the rest), and the
  compiler already accepted it, but the scoreboard only looked at the node's
  fixed credential list and counted those templates as blocked.
- **An n8n Merge with unconnected inputs imports runnable when it appends.**
  n8n lets a Merge declare more inputs than are wired (say ten inputs fed by
  nine RSS reads) and, in append mode, adds nothing for an empty one; the
  import refused those workflows because KilasFlow requires every declared
  input to be connected. An appending Merge now imports with its connected
  inputs renumbered 1..n in their original order and `numberInputs` set to n,
  with one `lossy` note, so it appends the same items in the same order and
  exports that way. Other modes, where an input's number decides the result,
  keep the gap and the compiler's refusal, and so does a switched-off Merge
  or one wired into an input past those it declares.
- **A webhook test no longer fails at random.** The check that a failed MCP
  tool's answer leaks nothing looked for the text `500` in the whole answer,
  including the random execution id it had just verified, so it failed whenever
  that id happened to contain `500`. It now reads the answer without the id.
- **A Google Analytics credential has its Connect button in the dashboard.**
  The credential editor did not count `googleAnalyticsOAuth2Api` as a Google
  type, so it showed no Connect button and showed the token fields Connect
  writes. It now signs in like the other Google types.
- **`workflow validate` catches broken expressions and missing nodes.** It
  accepted `{{ $('Nope').item.json.x }}` and `{{ $json.path + }}` as valid.
  Every expression is now read without running it, and a template that does
  not parse, or a `$('…')`, `$items('…')`, `$node["…"]` or `$node.…` naming a
  node the workflow does not have, is a blocking diagnostic naming the node
  and the field by its label, with a JSON-pointer `field` into the node's
  parameters. A node that exists but is not upstream is not reported, and
  neither check gates activation or a run, so an upgrade does not stop a
  workflow that already runs. The canvas marks the node for an unclosed
  `{{`, an unknown root, an unknown node name or a body that is not a
  JavaScript expression (`{{ $json.path + }}`, `{{ $json.a ) }}`), and the
  field or Set row says the last as `Syntax error at “)”` or `The expression
  ends before it is complete`. Forms only the server's parser reads, such as
  `$json.items.0`, are left to validate, so the canvas never flags what the
  server runs. The canvas also reads node names the way validate does: an
  arrow parameter named `$node` is the item, not a node, and `$node.Name`
  and `$ ('Name')` are names. The editor now also accepts
  `$fromai(…)` and `$fromAi(…)`, the other spellings n8n uses, which it
  flagged as unknown roots although the server runs them.
- **A failed expression says which mistake it is, and where.** A node read by
  `$('X')` or `$items('X')` that has no output now fails with
  `no node named "X" in this workflow` (a typo or a deleted node) or
  `node "X" did not run before this one in this execution` (an untaken branch
  or a later node), where both used to read "names a node that has not
  produced output in this run". The parameter is named as the editor labels
  it — `parameter "Fields to Set → x"` instead of
  `parameter "assignments": "assignments": index 0: "value"` — and a template
  that stops after an operator reads `expression ends where a value is
  expected` instead of `unsupported syntax at ""`.
- **Every n8n import issue about a node names its n8n type and version.**
  Issues raised by a node's parameter translator, the connection pass and the
  graph checks carried no type, so the import report read "CheckCommand · v0"
  or "Workflow · v0". Each now carries the node's n8n `type` and `typeVersion`
  as n8n wrote it (4.2 stays 4.2). An issue about no node, or about a node that
  named no version, leaves `typeVersion` out of the JSON instead of sending 0,
  and the report shows no version for it.
- **A condition row's values can be expressions.** In the If and Filter
  editors (and a trigger's "Only run when"), typing `{{ $json.total }}` into a
  condition's left or right value saved it as plain text, so the run compared
  the literal `{{ $json.total }}` with the other side and "is greater than
  100" never matched. Typing `{{` (or a lone `=`, or pasting n8n's `={{ … }}`) into a
  condition value now turns it into an expression, as in every other field,
  and each value has its own Fixed/Expression switch; a stored expression
  shows as its template rather than `[object Object]`. It is saved in the same
  shape the n8n importer writes, so an editor-made If and an imported one run
  and export alike. A value already saved as text stays text: switch it to
  Expression to have it evaluated.
- **A Wait set to resume "On webhook call" resumes on any body.** Posting an
  ordinary JSON body such as `{"ok":1}` to `$execution.resumeUrl` answered
  `500 wait.failed "approval resume failed"`; only an empty body or the
  engine's own `[[{"json":…}]]` shape resumed. The call is now a webhook call:
  any JSON value, a form, text or no body resumes, and the Wait passes on one
  item of `{headers, params, query, body}`, as n8n's Wait does. A body shaped
  like items stays a body. The call takes `webhook.max_body_bytes` (`413`
  past it), `Authorization` and `Cookie` reach the item as `[redacted]`, and
  an output that cannot be stored answers `400` rather than `500`. A caller
  that posted the `[[{"json":…}]]` shape, or an empty body that used to
  resume with one empty item, now finds its payload under `body` of the one
  item, so read `$json.body` after the Wait.
- **A generated REST API writes every data table column type.** The API
  builder gave integer, decimal, dateOnly, options, json and reference
  columns a string-or-null body schema, so an integer column could not be
  written at all: a number was refused 400 and a string 409. Each column now
  gets the schema of what the table takes (integer: a whole number within
  ±(2^53−1); decimal: a decimal string or a number; dateOnly: a `date`;
  options: one of its options; json: any value; reference: a row id from 1),
  so a bad value is a 400 naming the field rather than the table's 409, and
  the published OpenAPI document shows the same schemas. Every column stays
  optional and nullable. An API made before this keeps its old schemas: make
  it again, or edit its body schemas.
- **An imported n8n PGVector store keeps its column names and distance
  strategy.** `options.columnNames` now sets the node's ID, Embedding,
  Content and Metadata columns, where a template with custom columns used to
  run against the default ones, and `options.distanceStrategy` (cosine,
  inner product, Euclidean) now picks the pgvector operator a search ranks
  and scores by, where every search used to rank by cosine. A strategy
  outside those three is refused rather than run as cosine. n8n's load mode
  imports as Get Many with its prompt as the query, and export writes the
  columns and strategy back under `options` and Get Many's query as load's
  prompt. n8n's collection table is carried but not honoured, and the
  import report now says so.
- **`docker compose down` lets runs finish.** The server drains for
  `server.shutdown_timeout` (15 s) on SIGTERM, but Docker's stop grace is 10 s,
  so stopping or upgrading the Compose stack killed it mid-drain and its runs
  waited for their leases to expire. `compose.yaml` now sets
  `stop_grace_period: 20s`, and a test keeps it above the default timeout.
- **A webhook waiting for its workflow's answer no longer gets an empty
  `200` when the server shuts down.** A trigger in `lastNode` or
  `responseNode` mode (and an API endpoint that answers from the graph) used
  to be released with every other request at the signal and returned without
  writing, which net/http sent as an empty `200`, so the sender recorded a
  delivery as answered. Such a caller now keeps waiting through the drain,
  still bounded by `webhook.response_timeout` (`504`), and gets the run's
  real answer if it finishes in time. It stops waiting a quarter of
  `server.shutdown_timeout` (at most one second) before the window ends and
  answers `503` with a problem body and no `Retry-After`, because the run may
  still finish and an automatic retry would run it twice. A run the shutdown
  itself interrupts (settled `cancelled`) is answered the same `503`, not the
  generic `500` of a workflow that failed. A delivery the shutdown reaches
  before it is accepted (arriving after the signal on an open connection, or
  still being checked) no longer answers `404` "No active workflow is bound"
  or `500` with an error logged: it gets `503` with `Retry-After: 5`, because
  nothing was claimed or queued. A signal or a hang-up between the
  duplicate-delivery claim and the queue can no longer leave a claim with no
  execution, which answered every retry in the five-minute window as a
  duplicate of a run that never existed. The same holds for API endpoints and
  form submissions. A caller that hangs
  up is still never written to, and event streams are still released at
  the signal.
- A webhook body nested more than 1,000 levels deep is kept as text, and its delivery runs like
  any other. An MCP Server Trigger refuses a tool call whose arguments nest that deep.
- Connect works on an OAuth credential whose refresh token has stopped
  working. Connect read the credential through the token refresh, so a Google
  (or generic OAuth2) credential whose refresh token was revoked, expired or
  rotated away answered Connect with that refresh's own error and could only
  be reconnected after editing it. Connect now reads the credential as
  stored, and replaces its tokens.
- A number column in a data table takes finite numbers only, from CSV import and from every
  writer that sets a value.
- A data table with one column now exports a row whose value is empty or
  unset as `""` rather than as a blank line. CSV readers skip blank lines, so
  importing such an export, into this app or anywhere else, silently dropped
  those rows.
- **The import report no longer labels an issue "v0".** Issues the
  importer raises about an expression or a connection carry no node type,
  and the report showed their empty version as "v0". An entry with no type
  now shows no version.
- **Import n8n reads a template download as it is saved.** n8n's template
  site wraps a workflow in the template's own record, and the importer
  refused that file as a workflow with no nodes. The dialog takes the
  workflow out of the envelope, and the template's title becomes the
  workflow's name unless one is typed.
- **An imported Python Code node shows its suggested replacement.** The
  node's "Suggested replacement" read "What this server suggests instead…",
  the property's own description, while the suggestion the importer had
  worked out for that code ("A Filter node does this without code.", or the
  general advice) was stored with the node and only shown in the import
  report. The panel now shows the stored text, and falls back to the
  description only when there is none.
- **The API Endpoint and Webhook panels ask only for the credential the
  chosen Authentication mode uses.** They used to offer every credential type
  at once, so an endpoint set to API key or None still showed a credential
  picker that did nothing. The Form Trigger gets the same fix, and an API
  endpoint's address is now labelled *Endpoint URL*.
- **Imported n8n transcriptions ask whisper-1 and keep their language.** n8n
  stores no model on a transcription and keeps the spoken language among its
  options; the import now writes `whisper-1` and carries the language, where
  before the step fell to the node's chat model and lost the language. An n8n
  OpenAI image or audio node that left its operation unset is now read as
  n8n's own default (generate) rather than as a chat message. A transcription
  also sends the temperature when the node sets one between 0 and 1, the
  range the speech endpoints take; one set higher for a chat model is left
  out rather than refused by the provider. Exporting a step built here that
  left its operation unset now writes the operation it runs (analyze or
  transcribe), since n8n would read the gap as generate, and a provider error
  that echoes the API key is scrubbed before it is shown.
- **Credentials with the same name can be told apart in a node's picker.**
  Each one carries the first detail that tells the group apart: the hosts it
  may be sent to, the account it is connected as, or when it was added, and
  failing all three a number in the order they were made. A long credential
  name is cut short inside the picker, with the whole name on hover, instead
  of pushing the inspector sideways.
- **A node picker group heading sits flush with the top of the list.** While
  scrolling, a strip of the rows underneath used to show above the pinned
  heading.
- **n8n agents and chains with the output-format switch on and no parser
  connected import ready to run.** n8n treats the parser input as optional
  and answers with the model's text, as the imported node does, so the
  switch is now a note instead of a blocking issue. A parser that was
  connected and did not import still blocks. This was the agent's biggest
  blocker in n8n's most-viewed templates (14 of them).
- The MCP server (`kilasflow mcp` and the MCP Server Trigger's endpoint) treats a request
  without an id as the notification it is in JSON-RPC: it answers `202` and runs nothing.
- With `webhook.require_auth` on, an open MCP Server Trigger is refused with
  the authentication modes it offers (Bearer auth or Header auth) rather than
  the Webhook node's (Basic, Header or JWT auth), which it does not have.
- A shutdown no longer cancels the runs a process is in the middle of. On
  SIGINT/SIGTERM the workers stop claiming at once, so a queued run stays
  queued for another replica, and a run already executing keeps going until
  `server.shutdown_timeout` (counted from the signal) less a settle margin of
  the smaller of 2 s and a quarter of it; only a run still going then is
  cancelled, and it is written as cancelled with its lease released as
  before. A rolling restart used to cancel even a 200 ms HTTP call at the
  first millisecond of a 15 s window. The HTTP server and the workers now
  drain side by side inside one window rather than one after the other, a
  worker-only process (`--role worker`) now waits for its runs instead of
  exiting under them, and a run claimed just as a shutdown cancels it is
  settled as cancelled instead of being left `running` until its lease
  expires. `server.shutdown_timeout: 0` still cancels at once.
- End-to-end suite: each PostgreSQL-backed test server now gets a database
  of its own, created and dropped by the harness
  (`e2e/fixtures/pg-database-driver.go`). Servers that shared one database
  were one install, so parallel tests executed each other's runs, and a server
  stopped at the end of its test settled another test's run as cancelled
  (`datastore-pg.spec.ts` "rename-table holds on postgres" failed once that
  way). The DSN's role now needs CREATEDB.
- A claim no longer gets slower as the queue grows. The fair-claiming pick
  grouped every queued run to choose a tenant, and the candidate select read
  every execution the tenant had ever run, finished ones included, so on
  PostgreSQL a claim cost more the deeper the backlog and the longer the
  history: about 8 to 13 ms at 3,000 queued runs over 20,000 finished ones,
  and the load test's throughput fell from 188 to 54 runs a second as its
  backlog grew. Migration 000051 adds a partial index over queued runs
  (`idx_executions_queued_tenant`), the pick walks it one tenant at a time,
  and the queued and expired-lease halves of the candidate select are two
  indexed queries; the same claim now takes under 1 ms. Claim order and
  fairness are unchanged. SQLite keeps the grouped pick.
- `nodepackgen validate` refused every module pack ("declares neither
  resources, a trigger nor a module") although the server loads them; it now
  accepts what the loader accepts, and refuses what the loader's registration
  refuses (a module pack with a broken subtitle template no longer validates
  and then fails the boot). A pack with neither resources, a trigger nor a
  module is still refused.
- A run data pane whose items carry no fields (a manual trigger's `{}`) says
  so, instead of showing an empty schema or a table with only its # column.
- A CSV import is one transaction. Rows used to be written one by one after
  validation, so a row refused while writing (a value another request had
  just taken in a unique column, or the row ceiling) left the rows above it
  in the table. Now the import answers 422 naming the file line and saying
  that no rows were imported, and the row ceiling is checked for the whole
  file before any row is written. A keyed import (`upsertOn`) is one
  transaction too: a refused row rolls back the updates and inserts above it.
- Repeated filter triples on `GET /datastores/{id}/rows` all apply. The
  server read `columnName`, `condition` and `value` as comma-separated, so a
  second repeat was silently dropped and a filter value holding a comma was
  split in two.
- A Loop's run badge counts its items once, not once per port. Filter, Remove
  Duplicates, routers and nodes that received nothing no longer warn when they
  put out no items, and the Last run selector agrees with the badge. After an
  edit, the badges of the edited nodes and everything downstream fade and say
  they are from before the edit.
- The web client sends one `metadata=` parameter per pair when filtering
  workflows; two pairs were sent as one.
- An output parser whose schema cannot be read now fails with that reason,
  not "jsonSchema is required", and a script runtime that cannot remove the
  disk-reading `require` refuses to start.
- `?trigger=hostEvent` on the execution list was refused with 422; it filters
  now.
- `$('X').item` pairs exactly after IF, Switch, Set, Filter, Sort, Merge and
  Loop / Split in Batches nodes, in expressions and in the Code node. It used
  to refuse there whenever two ports, two runs or two items shared one
  origin. Each delivered item now records the address it was handed from
  (node, port, run and position, the `from` field of `pairedItem`), and
  `.item` follows those addresses back to X. A Merge item made from two items
  pairs with the one on the path from X. It still refuses when both paths
  reach X, when the item came from an earlier run of X in a loop, or when its
  lineage was lost on the way, and it now refuses an item that came round X —
  down IF's other arm or Merge's other input — where it used to answer with
  the item of X at the same position or sharing a trigger item. Executions suspended before this change have
  no recorded addresses and pair as before: exactly, or with a refusal, never
  by guessing.
- The MCP Client Tool pointed at an SSE endpoint now fails saying it looks
  like an SSE endpoint and naming the streamable HTTP endpoint to use, instead
  of quoting the server's HTML 404 page.
- Importing an n8n MCP Client tool reads n8n's own `include` parameter.
  "All except" now hides the excluded tools instead of exposing every tool,
  and a tool that reached its server over SSE (version 1, version 1.1's
  default, or `serverTransport: sse`) is reported as lossy. Export writes
  `include`, `includeTools`/`excludeTools` and `serverTransport:
  httpStreamable`.
- The five specialised chains (Information Extractor, Text Classifier,
  Summarization, Question and Answer, Sentiment Analysis) and the OpenAI and
  Google Gemini app nodes keep an AI call log, as the AI Agent and Basic LLM
  Chain do. Usage metering counts tokens from that log, so these nodes' model
  calls and tokens were missing from `GET /usage`; they are counted now. The
  calls also show in the AI logs panel.
- A model call in the AI call log says why it was made (`purpose`: `step`,
  `answer` or `repair`), and the AI logs panel tags an agent's turns and a
  chain's repairs, so two calls to the same model for the same item no longer
  read as the same row. A node that tolerates failures, and so runs once per
  item, logged every item's calls as item 0; they now name their own item,
  live and stored, across a wait as well.
- A streamed answer from an OpenAI-compatible chat model (OpenAI,
  OpenRouter, Ollama, Azure OpenAI) that stops before the provider says it is
  done (no `data: [DONE]` and no `finish_reason`) fails the call with "model
  stream ended before the answer was complete", as the Anthropic model's does,
  instead of reaching the next node as a finished reply or a half-written tool
  call. An error the provider reports inside the stream, or a `finish_reason`
  of `error`, fails it too, with the provider's message. A run cancelled
  mid-stream is reported as cancelled, not as a cut-off stream. A
  `finish_reason` of `length` is still a short answer, as it is unstreamed.
- Editing a boolean cell of a data table stored false for anything but the word
  "true", "yes" and "1" included. It reads yes and no, and refuses other text.
- An embedded editor no longer links a run to the dashboard's page of it, which
  its frame cannot open.
- The editor says when an active workflow still runs an older revision than the
  one saved last. It read "All changes saved" beside "Active" while production
  ran the version before. It now reads "Saved, not live yet", with one button,
  Publish changes, that puts the saved revision live and saves first when it has
  to. An embedded editor shows the button to a session with `workflow:publish` or
  `workflow:activate`, and tells its host with `workflow-published`.
- An embedded editor's data table picker and column list show the tables its
  session was granted, by the published revision or the mint's `allow`. They
  refused every embed session, so a granted table could be saved but not chosen.
- Automatic mapping in a Data table node says which incoming fields it did not
  save because the table has no column for them: a warning on the run, in the
  editor and on the run's page.
- A Data table insert, update or upsert with automatic mapping fails when none of
  the item's fields is a column. It used to write a row of empty cells and
  succeed. An item with no fields still inserts an empty row.
- A node that needs a credential starts with it selected when exactly one that
  fits is available, in place of none.
- Common refusals of a save or an activation are in the editor's language, a
  refused activation names the steps to fix, and an issue about a step goes away
  when the step is deleted.
- "Run succeeded" adds how many steps ran when the run did not go through all of
  them. An embedded editor's test-run label no longer looks like a button.
- After an activation that failed and was rolled back, the editor's switch shows
  the workflow as inactive, which it is.

### Security

- **One expression could stop the whole server, and every run in it.** 0.1.0 has this fault.
  Such an expression now fails its node with the limit it met, and the server goes on. See
  [all limits](docs/src/content/docs/reference/expression-grammar.md#limits).
- **A service named in `outbound.allowed_private_endpoints` always gets its host name as the
  list has it.** In 0.1.0 the `Host` header could differ from it, which could mislead a service
  that decides by that header.
- A sign-in with **Connect** counts only for the credential as it was when Connect was pressed.
  If somebody changed it meanwhile, press Connect again.
- **A Coding Agent's confinement covers file attributes and other processes'
  settings.** A run changes the mode, the owner and the times of files in its own
  folders only, and it opens no terminal.
- An embed session, and an agent token bound to one workflow, cannot save,
  publish, activate, run or retry a workflow holding the KilasFlow node, the
  owner's published revision included; a tenant-wide agent token may use it
  only to list and read. The node reaches every workflow and execution of the
  workspace, and a run carries no caller of its own.
- A wait's resume links are for the tenant's own key and signed-in members:
  `GET /executions/{id}` leaves out `resumeUrl` and `approvalUrl` for them, and
  keeps `resumeAt` and `waitingChatMessage`. The tenant's own key and a
  signed-in member read the links as before.
- An API endpoint with no authentication now counts a caller toward its *Rate
  Limit (per caller)* before the workspace's own webhook allowance is touched,
  so one caller past the limit no longer uses up the allowance of the
  workspace's other endpoints. With `webhook.require_auth` on, the refusal of an
  endpoint without authentication no longer names the workflow behind it.
  `kilasflow mcp serve --http` refuses a `--timeout` of zero or less, since one
  call without a deadline would hold every other client's.
- Files sent with a public chat message are no longer kept as base64 in the
  execution's stored input. They are written to binary storage before the run
  is queued, and the execution names them by id, so deleting the execution
  deletes them and the executions API never serves the contents. A
  retry gets copies of its own, or is refused with `409` when the files are
  gone; a file over `binary.max_bytes` is refused with `413` before anything
  runs; files whose run was never stored are swept after an hour. A split API
  and worker deployment must share `binary.root` for chats that take files, and
  its workers should be upgraded first. Executions recorded by an earlier build
  keep their copy until they are pruned, but it is no longer served. See
  [Chat Trigger](docs/src/content/docs/concepts/chat-trigger.md).
- `kilasflow mcp serve --http` no longer lends the server's filesystem to
  whoever holds the bearer token. A tool argument that names a path on the
  server's machine — `file`, `dir`, `out`, `out_dir`, `body_file`,
  `input_file`, an `@<file>` value of `body`, `input` or `parameters`, a pack
  to validate, a skills target — is refused over HTTP with a message saying
  how to send the content inline instead, and is left out of the tool list;
  `pack_validate`, `skills_install` and `skills_check`, which have no other
  use, are not listed, and `auth_logout` is never a tool over HTTP. An
  operator who wants file access passes `--http-allow-paths <dir>`: paths then
  resolve inside that one directory through `os.Root`, so `..`, an absolute
  path elsewhere and a symbolic link that leads out are refused, and a
  directory that holds the CLI configuration file or a token file is refused
  at start. Over stdio nothing changes.
- What an MCP client sends as a tool's argument always reaches the command as that argument.
- **A tenant's waiting runs are limited.** With `execution.max_queued_per_tenant` runs waiting
  (10,000 by default), its next delivery answers `429` with `Retry-After: 30` and nothing is
  queued. An MCP Server Trigger does the same. Schedules, polls and runs started from the
  editor or the API are not refused.
- MCP Server Trigger: a tool that fails tells the MCP client only `The tool failed. Reference:
  <execution id>`. The reason is in the execution's AI call log, on the trigger's run. A refused
  credential is `401 Authentication failed.` whichever mode the trigger uses.
- Errors from a model provider, an MCP server, Slack, Discord, WhatsApp or the OpenAI media
  endpoints are cleared of secrets before they are shortened, so no part of one is left.
- **A timestamped HMAC-signed request to an API endpoint runs once.** The
  same signature sent again while its timestamp is still accepted is
  answered as a duplicate, with the first run's execution id once known, and
  starts no run, whatever method, path or query it carries (with an empty
  body, the address tells calls apart). If the check cannot be made the
  request is refused with 503 rather than run; if the run could not be
  queued, the retry runs. The record is kept in the database, so the guard
  holds across server processes. A body-only signature names no single
  request, so this guard does not apply to it.
- Expired webhook delivery claims are swept every hour.
- A workspace can no longer hold more than 100 endpoint keys when several
  are created at the same moment. Creates now count the keys and insert one
  at a time per workspace on PostgreSQL.
- An embed session with `workflow:activate` or `workflow:publish` can no longer
  activate an API endpoint the router would choose over another workflow's for
  some request. A literal route such as `GET /v1/users/me` beside another
  workflow's `GET /v1/users/:id` used to be accepted, and that path then
  reached the session's workflow. A session may also no longer activate a path
  made only of parameters. Endpoints a workflow already served are kept, so
  routes like these that a session activated before upgrading stay until the
  tenant deactivates them. The tenant's own key may still activate overlapping
  routes. A webhook or endpoint conflict answered to an embed session no longer
  names the other workflow.
- An API endpoint whose HMAC signature covers the body alone (no timestamp
  header) now refuses a request with an empty body. Every empty body had the
  same signature, so one seen request could be sent again to any method, path
  or query of the endpoint. Endpoints that sign with a timestamp still accept
  an empty body.
- A workspace endpoint key (`kfk1_…`) sent to an endpoint or webhook that
  does not use API key authentication is now withheld from the workflow and
  the stored run, as it already was on endpoints that check keys. A host that
  sends its key on every call no longer shows it to workflows that would
  otherwise be able to read it.
- The MCP server no longer offers `auth_login`. Store a token with `kilasflow auth login` in a
  terminal, or start the server with `KILASFLOW_TOKEN`. `auth_logout` and `skills_install`,
  which change files on the server's machine, need `confirm: true`.
- An API endpoint's per-caller rate limit now counts an IPv6 client by its
  `/64` rather than by its exact address, so a client given a whole `/64`
  can no longer reset its count, or fill the per-workspace caller table, by
  changing address.
- `outbound.allowed_hosts` bounds every outbound request, also mail over SMTP and IMAP, a
  credential's **Test** button and the registration of a trigger's webhook. A deployment that
  sets it has to list every host its integrations call, including token endpoints such as
  `oauth2.googleapis.com` (a `*.googleapis.com` entry covers it).
- The private-address guard covers more ranges. The [list](docs/src/content/docs/concepts/safety-boundaries.md#outbound-http)
  has them all, and `outbound.allow_private_networks` still opens them.
- An expression stops after 10 million steps and fails its node with an error that says so,
  and it ends with its run. A map over 100,000 items or a sort over 10,000 fits easily.
- An embed session's confinement now covers the workflow's error workflow
  (`settings.errorWorkflow`), which has to be one the session may use. The one that the
  published revision names is allowed, so documents that already used it keep working.
- What the text functions of an expression may build is limited: `repeat`, `padStart` and
  `padEnd` make 16 MiB at most, and `JSON.stringify` indents by ten at most, as in
  JavaScript. Past that the node fails with an error.
- The time it takes to read an expression grows with its length alone.
- Template literals nest at most 32 deep inside one another's `${ }`.
- **Moving a credential to another server asks for its secrets again.** An update that changes
  the address a secret goes to (scheme, host or port), or widens `allowedDomains`, must send
  every stored secret again or clear it. Otherwise it answers `422`, with one error on each
  `fields.<secret>` that is missing. This covers the types of node packs too. Another path on
  the same server, or a narrower scope, needs nothing. A Google or OAuth2 credential has to be
  connected again after such a move.
- A generic OAuth2 refresh now spends its refresh token under a lease every
  replica sees (a row in `idempotency_keys`), not only the process's own lock,
  so two replicas never both send a refresh token that a rotating provider
  retires on first use; the other replica waits and uses the token the first
  stored. A lease whose holder died expires after two minutes. No migration.
- A scoped key bound to one workflow, or an embed session, can retry, cancel and delete only
  the runs of its own workflow. It can still read the runs of sub-workflows, and gets `404`
  for anything else on them.
- The option lists of a node, such as the workflows and data tables to choose from, are held
  to what a scoped key or an embed session may see. A request that names another workflow
  answers `403`.
- Go dependencies updated (golang.org/x/crypto, x/net and other modules),
  and CI fails on any reachable Go vulnerability (govulncheck).
- Vulnerable transitive JavaScript dependencies in the web editor, SDK and docs
  were patched; `pnpm audit` reports none.

## [0.1.0] - 2026-12-07

### Added

- AI logs. Every model call and tool call an AI Agent or Basic LLM Chain makes
  is now kept with the node's run and shown in an "AI logs" panel under the
  canvas, on the execution page and in the editor while a run is in flight.
  The calls are a tree: a tool call sits under the model call that asked for
  it. Each call shows its messages or input, its response or output, token
  counts, duration and finish reason. Selecting a chat model or a tool attached
  to an agent shows the calls made through it instead of its configuration.
  `GET /api/v1/executions/{id}` returns the log as `aiLog` on the node run, and
  the `ai.*` events carry each entry as `call`. The log is bounded: 8 KiB per
  text field, 512 KiB of content and 1,000 calls per node run, and whatever is
  cut is marked with its original size. Secret values of the credentials the
  node resolved are replaced with `[redacted]`; request headers and image
  contents are never recorded. Migration `000037` adds the column.
- An Overview page, first in the sidebar. It shows how many workflows,
  schedules and credentials the workspace holds and how many are active, and
  how the executions that started in the last 24 hours went (succeeded,
  failed, running or queued, waiting), with the five newest failures. Every
  figure links to the list it counts. A workspace with no workflow is shown
  one step to its first workflow instead of zeroes. The figures come from a
  new operation, `GET /api/v1/overview` (`get-overview`, `getOverview()` in
  the SDK), which counts only the caller's tenant. Opening the app still
  lands on the workflow list.
- A theme choice in the sidebar: System, Light or Dark. It is remembered per
  browser and applied before the page first paints. Dark stays the default,
  and the operating system's preference is followed only when System is
  chosen. An embedded editor whose host names no `theme` follows the viewer's
  choice; a `theme` the host names always wins.
- The new schedule dialog reads the cron expression back in plain words
  ("At 09:00, Monday to Friday") and lists its next three runs, both from the
  server's scheduler, and has a Time zone field that writes the `TZ=` prefix.
  Run times are labelled with their zone in the dialog and in the schedule
  list. Two operations serve it: `GET /api/v1/schedules/preview`
  (`preview-schedule`) and `GET /api/v1/schedules/timezones`
  (`list-schedule-timezones`). The description is available in English and
  Indonesian.
- Settings has a "Node packs, embedding and tenants" section that says these
  are set by the instance's operator and links to the pages that explain how.
- Executions can be retried and deleted from the dashboard. A finished run's
  row menu, and its own page, offer "Retry with original workflow" and "Retry
  with current workflow"; the new run links the one it retries. Finished runs
  can be deleted one at a time or as a selection, behind a confirmation that
  says how many runs go and how many stay because they have not finished. The
  list gains a start-date range, keeps a row's controls in view at every width,
  opens a run from anywhere on its row (or from the workflow name with the
  keyboard), and shows the execution id as secondary text instead of a column
  that needed sideways scrolling. The editor's executions button opens that
  workflow's own executions.
- `DELETE /api/v1/executions/{id}` removes a finished execution with its
  node-run trace, waits, partial-run plan and stored binary payloads. A run
  that is queued, running, cancelling or waiting answers `409`; an embed
  session and a scoped API key are refused with `403` whatever scopes they
  hold. `kilasflow exec delete <id> --yes` drives it.
- `POST /api/v1/executions/{id}/retry` accepts `{"useCurrentRevision": true}`
  to run the workflow's newest revision (`kilasflow exec retry
  --current-revision`), and every retry records the execution it retries as
  `retryOf` on the execution and in the listing.
- `GET /api/v1/executions` takes `startedAfter` and `startedBefore` (RFC 3339,
  half-open); `kilasflow exec list` gains `--started-after` and
  `--started-before`.

- The node picker finds a node by other names for it. Every node has search
  aliases, including the name the same node has in n8n: "edit fields" finds
  Set, "delay" finds Wait, "dedupe" finds Remove Duplicates, "email" finds
  Gmail and Send Email, "csv" finds Convert to File. A row found this way says
  which name matched. The aliases are part of each node's definition, so
  `GET /api/v1/node-types` and `kilasflow node describe` return them too
  (`codex.aliases`, an existing field that was always empty).
- When a search in the node picker finds nothing, it offers "Use HTTP Request"
  as a row you can add with Enter, for a service that has an API but no node.
- Pressing Tab or N, or clicking Add step, with one step selected adds the new
  node connected to that step and placed after it.
- Deleting a node in the middle of a chain reconnects the node before it to the
  node after it, and one undo brings the node and both connections back. This
  happens only when the node has exactly one incoming and one outgoing main
  connection: a node with several inputs or several connected outputs is
  removed with all its connections, and connections from an error output or to
  a model, memory or tool are never carried over.
- "Execute step" on a node's toolbar and context menu runs that node and what
  it needs, and nothing after it; "Execute previous nodes" stops before it. A
  node above it whose output from the last manual run still holds is fed from
  that run and marked "from the last run" instead of executing again. On the
  API this is `destinationNodeId` and `destinationMode` on
  `POST /api/v1/workflows/{id}/run`; the record names the run it built on as
  `reusedExecutionId`, and a fed node's run reads `reused`.
- Execute now runs the canvas as it is, unsaved edits included, without saving
  it and without creating a revision. The new
  `POST /api/v1/workflows/{id}/run-draft` runs a document sent in the request.
  It needs `workflow:write` and `workflow:run` together and applies every check
  a save does. `GET /api/v1/executions/{id}/document` returns the document an
  execution ran, and the execution page replays a draft run from it. Draft runs
  are stored in the new `execution_plans` table (migration `000036`), which
  execution retention and tenant deletion remove with the executions.
- Pinned data can be edited: the node toolbar and context menu open a JSON
  editor for a node's pinned items, which refuses text that is not a list of
  objects, binary attachments, and more than 256 KB, each with the reason. The
  node toolbar gains pin and unpin buttons.
- The SDK gains `runWorkflowDraft`, `getExecutionDocument`, and
  `destinationNodeId` / `destinationMode` on `runWorkflow`.
- Running a workflow from the editor now shows the run on the canvas as it
  happens: each node shows running, success with its item count, a warning or
  an error, connections show how many items they carried, a node inside a loop
  counts its runs, and a node suspended in a timer wait says when it resumes.
  After the run, selecting a node shows its input and output from that run in
  a "Last run" section under its parameters. An embedded editor shows the
  finished run only.
- A run refused by validation now answers Execute with a notification listing
  each blocking node and the reason; clicking one opens that node.
- Nodes on the execution replay now show their run state by shape as well as
  colour: a spinner and a ring while running, a check with the item count on
  success, a triangle for a warning, a thick outline and a × for an error, a
  dashed ring and a clock while waiting. A disabled node is dimmed, dashed and
  struck through, and a pinned node carries a pin. The states stay apart in
  greyscale, their animations stop under reduced motion, and each one has an
  accessible name.
- The credential form renders each field as the control it calls for:
  PostgreSQL's SSL mode, MySQL's TLS and JWT's key type and algorithm are
  selects, ports and the Redis database number are number inputs, the SMTP,
  IMAP and Redis flags are switches, a JWT public key is a multi-line box and
  HTTP Custom Auth's JSON is a code editor you can read while you type, which
  refuses to save JSON that does not parse. A required field left empty is
  named under the field. `GET /api/v1/credential-types` reports a `kind`
  (`string`, `number`, `boolean`, `options`, `json`, `multiline`) and, for an
  options field, its `options`, for every field, a node pack's included.
  Values are sent and stored as strings exactly as before, and a stored value
  an options list does not name is kept.
- Google credentials show the OAuth redirect URL to register in Google Cloud,
  with a copy button and a note when it is a loopback or private address, and
  the credential list and form say whether a Google account is connected.
  `GET /api/v1/credential-types` reports `oauthRedirectUrl` for the OAuth
  types, and a credential of such a type carries `connected`: true when a
  refresh token is stored. No token or part of one is returned.
- A connected Google credential says which account it is: "Connected as
  ada@example.com" in the credential list and form. After a sign-in KilasFlow
  asks Google for the account's email address with the scopes the credential
  already has (Gmail's profile for Gmail, Drive's "about" for Drive and both
  Sheets types), so the consent screen is unchanged. A credential reads back
  with `connectedAs` when the address is known. One connected before this
  change, or whose scopes do not answer that call, still says "Connected".
  The address is forgotten when the credential is disconnected or its client
  ID changes, and a value a client sends for it is ignored.
- The JWT credential form shows the Secret field for a passphrase and the
  Public Key and Private Key fields for a PEM key, instead of all three.
  `GET /api/v1/credential-types` reports the rule as `visibleWhen` on a field.

- Slack, Discord and WhatsApp Business Cloud nodes, and the Slack and WhatsApp
  triggers, with n8n's parameter names, so `n8n-nodes-base.slack`, `discord`,
  `whatsApp`, `slackTrigger` and `whatsAppTrigger` import and run. Slack sends
  and updates messages and reads a channel's history; Discord sends as a bot
  or through a webhook; WhatsApp sends text, media by link or ID, a location
  and templates with text variables. Anything else those n8n nodes do imports
  as a placeholder that names it; the list is in the n8n migration guide. The
  Slack Trigger checks Slack's request signature and refuses a timestamp more
  than five minutes off, and the WhatsApp Trigger answers Meta's callback
  check only for the right verify token and checks `X-Hub-Signature-256` on
  every delivery; a request that fails either never starts a run. New
  credential types `slackApi`, `discordBotApi`, `discordWebhookApi`,
  `whatsAppApi` and `whatsAppTriggerApi`, each held to its vendor's host, with
  a connection test for the four that are sent anywhere. The WhatsApp
  Trigger's callback is entered in the Meta app by hand: it is not registered
  for you.
- Right-click a node on the canvas (or press Shift+F10 or the context-menu
  key on a focused node) for a menu with Open, Rename, Duplicate, Disable or
  Enable, Pin data or Unpin data, Copy and Delete. Each item runs the same
  action as its shortcut, a read-only canvas offers only Open and Copy, and
  the menu closes when the canvas is panned or zoomed.

- An Edit Image node (`kilasflow.editImage`), and n8n's Edit Image node imports
  onto it with its parameters unchanged. It resizes, crops, rotates, blurs,
  borders, writes text, composites (Over), creates a picture, reports format
  and size, and runs several operations in order, on PNG, JPEG, GIF, BMP, TIFF
  and WebP input, with no ImageMagick on the host. Draw, shear, transparent and
  WebP output are not supported and fail by name. Text is drawn in Go Regular.
  A picture over 32 MiB or 40 million pixels is refused.
- Extract From File: a **Replace item data** option (`replaceJson`, off by
  default) for the JSON operation makes the JSON object in the file the item's
  whole data instead of writing it to a field. A file that holds an array or a
  single value fails the node and says which.
- n8n import: the legacy Move Binary Data node maps onto Extract From File
  (binary to one JSON field) and Convert to File (JSON to binary). Modes with
  no native equivalent, including its default of replacing the item's whole
  JSON with the file's, import as a placeholder that says why.

- First run: an empty workflow list offers three sample workflows (a manual
  run, a webhook that answers its caller, and a chat agent on a local Ollama
  model). "Use this" creates the sample as your own draft and opens it in the
  editor, with a note on the canvas saying how to run it.
- The n8n import dialog takes a URL as well as a file or a paste. The browser
  reads the address, so it must serve the JSON itself and allow cross-origin
  reads (raw GitHub and gist links do).
- The Help menu gains Documentation and shows What's new in the app: the
  newest entries of this changelog, read when the web app is built.

- Documentation: an [Embed quickstart](docs/src/content/docs/guides/embed-quickstart.md)
  that goes from a built binary to the editor embedded in the reference host on
  another origin, with a workflow saved and run. CI runs the page's commands as
  written and does its browser steps (`e2e/tests/embed-quickstart.spec.ts`), and
  runs every command of the SaaS integration playbook against a server with
  authentication on (`e2e/tests/saas-playbook.spec.ts`). `make
  docs-snippets-check` type-checks those pages' SDK calls against the SDK and
  checks that every other page's `js`/`ts` blocks parse.
- A Redis node (`kilasflow.redis`) and a `redis` credential type, with n8n's
  operations and parameter names, so `n8n-nodes-base.redis` imports and runs:
  Delete, Get, Increment, Info, Keys, List Length, Pop, Publish, Push and Set
  over strings, hashes, lists and sets. The credential's host goes through
  the outbound guard on every connection, like a database host: a loopback or
  private address is refused unless its exact `host:port` is in
  `outbound.allowed_private_endpoints`. Keys returns at most 10,000 names and
  says when it stopped there, a reply is bounded by
  `outbound.max_response_bytes`, and each command by `outbound.timeout`.
  (binary to JSON, including its default of replacing the item's whole JSON
  with the file's) and Convert to File (JSON to binary). Modes with no native
  equivalent import as a placeholder that says why.
- RAG on the default SQLite install. The Vector Store node now stores and
  searches documents in SQLite itself, per tenant and collection, where it used
  to refuse without PostgreSQL and pgvector. A search there is an exact cosine
  scan, suited to a few tens of thousands of chunks per collection; PostgreSQL
  with pgvector stays the scale path. The node gains a Query field for Get
  Many and a Clear Store switch for insert. n8n's Simple Vector Store
  (`vectorStoreInMemory`) imports onto it with its memory key as the
  collection, and exports back; `embeddingsOllama` imports onto the Embeddings
  node at Ollama's OpenAI-compatible address. Migration `000035` adds the
  `vector_store_documents` table, which tenant deletion covers.
- Rename a workflow from its title in the editor, and edit its settings
  (execution timeout or no limit, error workflow, timezone) in a Workflow
  settings dialog. Both edit the draft, so they undo and save with the rest
  of the document.
- A Help menu in the dashboard sidebar: the API reference, the OpenAPI
  document, what's new (the changelog), the running version, and the
  editor's keyboard shortcuts while a workflow is open.
- First run: `/` and `/app` open the workflow list, where `/` used to show a
  status card that Settings → About this instance already carries. The boot
  log's `http server listening` line names the editor URL
  (`editor=http://localhost:8080/app/workflows`, or `server.public_url` when
  set).
- Embed theming. Session `branding` takes `theme` (`light`, `dark`, or
  `system` to follow the viewer), `fontFamily` (`default`, `system`, `serif`)
  and `radius` (0 to 16 pixels), validated at mint and again in the frame. The
  editor, its canvas and its dialogs switch together.
- Workflow contracts. `GET /api/v1/workflows/{id}/contract` returns, for the
  revision a call would run (active, or the latest draft), the JSON Schema of
  the input the sub-workflow trigger declares (its expected fields, open to
  additional properties) and of the output the document declares in
  `settings.outputSchema`, each with a `declared` flag. It reads with
  `workflow:read`, so a host can build a model's tool definition from it.
- Variables: a tenant's own key/value pairs, read by every workflow as
  `{{ $vars.KEY }}` and by the Code node's `$vars` (n8n's Settings →
  Variables). Managed under Settings → Variables or through
  `GET/POST /api/v1/variables` and `PUT/DELETE /api/v1/variables/{id}`.
  A run reads them once when it starts; a store that cannot be read fails the
  run rather than running it with an empty `$vars`. Keys follow n8n's rule
  (letters, digits and underscores, at most 64 characters), values are plain
  text of at most 4096 bytes, and a tenant holds at most 500. Embed sessions
  and workflow-bound keys are refused. Migration 000033 adds the table.
- Trigger filters. The Webhook, Host Event and pack triggers take an optional
  `triggerFilter` (the IF/Filter conditions shape, its expressions read the
  trigger item) checked before anything is queued. A webhook delivery it
  refuses is answered `200 {"filtered": true, "reason"}`, queues nothing and is
  counted as filtered; a host event it refuses appears in the publish
  response's `filtered` list with `reason: "filter"`. Migration 000032 stores
  the filter with each host-event subscription.
- Tenant notifications over a durable outbox. A tenant's settings gain a
  `notifications` section naming one endpoint and its events
  (`execution.failed` by default; `execution.completed`,
  `workflow.activated` and `workflow.deactivated` on request). The event is
  written to a new `outbound_events` table (migration 000034) in the same
  transaction as the change it reports, and a leased dispatcher in every
  worker process posts it through the egress policy, signed like the inbound
  `standardWebhooks` preset (`webhook-id`, `webhook-timestamp`, `v1,`
  HMAC-SHA256 over `timestamp.body`) with a secret derived per tenant from
  `notifications.signing_key_env`. Delivery is at least once, retried with a
  capped exponential backoff and jitter, each attempt bounded by
  `notifications.timeout`, and dead-lettered after
  `notifications.max_attempts`. `GET /api/v1/notifications/deliveries` lists
  the tenant's events with attempts, last status and next retry (the endpoint
  shown as scheme and host only); the log is
  kept for `notifications.retention` (a week by default) and removed with the
  tenant. Nothing is written while no signing key is set. See
  [Notifications](docs/src/content/docs/operate/notifications.md).
- Host-declared confinement for embed sessions. `POST /embed-sessions`
  accepts an optional `allow: {credentials, datastores, workflows}`, each a
  list of ids (at most 50) or `"tenant"`, for a workflow session. Every id is
  checked against the minting tenant and an unknown or another tenant's id
  answers 404; `"tenant"` opens the whole kind as a flag in the token and is
  refused with 403 unless the minter holds tenant-wide authority. The token
  carries the union of the set derived from the published revision and the
  declared one, so save, publish, activation, restore, run and retry accept
  both, and the embedded credential picker lists exactly that union. Without
  `allow` a session is confined exactly as before, and tokens minted before
  the change verify unchanged.
- Allow or deny built-in node types per deployment or tenant. `nodes.deny` and
  `nodes.allow` (environment `KILASFLOW_NODES_DENY` and `KILASFLOW_NODES_ALLOW`)
  take entries written `type` or `type=tenant`, like `packs.visible_to`, and a
  tenant's own lists are the new `nodes` section of its settings
  (`PATCH /api/v1/tenants/{id}`, `allow` and `deny`). A hidden built-in is absent
  from the catalogue and refused as `node.not_available` at compile, activation
  and claim. Allow lists add up, deny lists add up and win, and the error
  trigger and sub-workflow trigger can never be denied (a deny entry refuses the
  boot, and the tenant API answers 422). A tenant setting can add to the
  deployment's lists but never lift a deployment deny.
- Actor identity in embed sessions. `POST /embed-sessions` accepts an optional
  `actor: {id, displayName}` (id 1 to 128 characters, display name at most 64),
  signed into the token. Revisions, publish events and manual runs or retries
  the session causes record it as actor kind `embed`, with the display name as
  `actorLabel` and the host's identifier as the new `actorId`; the version
  panel shows it as "{name} (embedded)". Executions now carry `actorKind`,
  `actorLabel`, `actorKeyId` and `actorId` for manual runs and retries,
  whoever queued them. The actor is host-asserted, never verified, and
  `actorId` is returned to anyone who can read the workflow's history, so
  hosts should send an opaque id rather than an email. Migration 000029 adds
  the columns with no backfill. Rolling it back drops `actor_id` and the
  execution actor columns, but revisions and publish events already written
  with actor kind `embed` keep that kind.
- Per-tenant settings. `PATCH /api/v1/tenants/{id}` (operator key only) merges
  a settings patch into the tenant's stored document, section by section, with
  `null` removing a field or a section; `GET /api/v1/tenants/{id}` and the
  listing return `settings` and `settingsVersion`. Unknown keys are refused
  with `tenant_settings_unknown_key`, rejected values with
  `tenant_settings_invalid` (both 422), and a write that keeps losing to a
  concurrent one with `tenant_settings_conflict` (409). The first section is
  `rateLimit` (`runPerMinute`, `webhookPerMinute`, `eventsPerMinute`), which
  overrides the deployment's `ratelimit.*` defaults for that tenant. A change
  applies at once on the serving process and within 5 seconds on every other.
  Migration 000030 adds two columns to `tenants`. The SDK gains
  `updateTenant`.
- Credential key rotation. `security.secondary_encryption_key_env` (default
  `KILASFLOW_ENCRYPTION_KEY_SECONDARY`) holds the previous key during a
  rotation: it opens what it sealed and seals nothing. `kilasflow
  -reseal-credentials` seals every stored credential and captured trigger value
  again under the primary key, across tenants, logs what it resealed, and exits
  non-zero naming any row no configured key opens. `security.legacy_seals`
  (`open` by default, or `refuse`) stops payloads stored before this release
  opening at all, once a reseal reports none left. See [Key
  rotation](/operate/key-rotation/).
- A credential audit trail: every create, update, delete and test of a stored
  credential, and every Google Connect, is recorded in `credential_events` with
  who did it (the signed-in user, or the API key's name and id). The Google
  callback is attributed to whoever started that Connect.
- `GET /api/v1/credentials/{id}` lists the workflows whose draft or published
  version attaches the credential (`usedBy`, left out for scoped API keys), and
  the credentials page's delete dialog lists them before deleting.
  `kilasflow credential delete` takes `--force`.
- The CLI reference's examples run as written, and CI runs them. Every shell
  example in the [Agent CLI](/reference/cli/) page is executed against a booted
  server (`make smoke-cli-examples`), the ids a server issues are shell
  variables (`$WORKFLOW_ID`, `$EXECUTION_ID`, ...), and a command that is
  expected to fail says so in a trailing `# exit N`. The page's exit-code tables
  and the node catalogue's size on the registry and "What KilasFlow is" pages
  are generated from the binary (`make generate-docs-facts`), as is the
  credential-type count on the credentials page, which now lists the two Google
  types it had missed. `make smoke-cli`, which existed but ran nowhere, is now
  part of the smoke job.
  `mcp_catalogue`, `mcp_transport` and `unexpected_shape` are named in the
  error-code vocabulary.
- Code (JavaScript) (`kilasflow.jsCode`): n8n JavaScript Code nodes run, on
  goja, an ECMAScript engine linked into the binary, with no Node.js process
  involved. An imported Code node keeps its source byte for byte and runs, and
  one imported earlier as the placeholder runs without importing again; a new
  one can be added from the palette. The code gets both of n8n's modes and its
  roots (`$input`, `items`, `$json`, `$('Node')`, `$node`, `$workflow`,
  `$execution`, `$now` and the rest), Luxon, lodash, Node's `crypto`, `Buffer`,
  `URL` and `util`, `Intl`, timers and `console` (kept with the run, in the
  execution page's Console tab and the `code.console` event);
  `this.helpers.httpRequest`, `getBinaryDataBuffer` and `prepareBinaryData`,
  each carried out by the server under the egress policy; and
  `$getWorkflowStaticData`, saved as n8n saves it. The Sort node's Code
  comparator runs on the same runtime. What the engine would run differently
  from V8 is refused by name at import and at validate, and a use that cannot
  be seen until the code runs fails by name then. Every script runs on a fresh
  engine, in a worker process apart from the server, confined on Linux by
  namespaces and landlock as far as the kernel allows, under the
  `code.javascript_*` limits. Python Code nodes still do not run. See the [Code
  (JavaScript)](/guides/code-javascript/) page.
- The canvas Chat panel renders replies as markdown (lists, emphasis, code,
  links), streams the reply while the model writes it, shows each tool call as
  a collapsible step, and links every reply to its execution. Markup in a reply
  is shown as text, never rendered. A run refused by validation lists each
  blocking issue by node name, and clicking one opens that node. Sending from a
  canvas with unsaved edits saves them first.
- The execution event stream names every event it sends: `execution.waiting`,
  `webhook.response` and the eight `ai.*` progress events are now named frames,
  and a type a client does not know yet arrives as `execution.event` with its
  real name in `type`.
- Open-source project files: `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`,
  `SECURITY.md`, this changelog, GitHub issue forms and a pull request template.
- Opt-in JavaScript sidecar (`sidecar.enabled`): operators can load programmatic
  community n8n packages and run their `execute()` in per-tenant Node processes,
  through the same egress policy as native nodes. Off by default; see the
  [JavaScript sidecar](/operate/javascript-sidecar/) page for the runtime image,
  the trust model and what it does not protect.
- `code.go_binary`, `code.cache_dir` and `code.cache_max_bytes` configure the Go
  Code node: which `go` command compiles it, where compiled artifacts and
  wazero's translations of them are kept, and how much disk they may use. The
  cache directory defaults to `./data/codecache`, inside the data volume the
  container image already persists, so a Code node's compiled artifact survives a
  restart — which matters most on a deployment with no toolchain, where a lost
  artifact cannot be rebuilt. Both caches are keyed on the runtime version, so an
  artifact built against an older host contract is rebuilt rather than loaded.
  Setting `code.cache_dir` to an empty value keeps every cache in memory, exactly
  as before.
- Scoped agent tokens: `POST /api/v1/api-keys` accepts `scopes`, `workflowId` and
  `expiresAt`, so an agent gets a key that can do one family of things —
  `workflow:read|write|run`, `datastore:read|write` — optionally bound to a
  single workflow and with an expiry. `GET /auth/me` reports all three. One
  middleware arm beside the embed gate refuses a scoped key the operations a
  person keeps: activation and publishing, deletion, import, `/tenants`, key
  management, embed sessions, credential mutation, datastore schema work,
  approvals, and everything no arm names. A key bound to one workflow reads
  another as `404`, so it cannot probe for ids it does not hold; a tenant-wide
  key and a browser session are unaffected.

- Fourteen guarded verbs — `workflow activate|deactivate|delete`, `credential
  create|update|delete`, `datastore create|rename|delete|clear|columns …`,
  `tenant delete` — behind two gates: `--yes` is consent and a tenant-wide key
  is authority, so a scoped agent token is refused with `scope_denied` whatever
  the flag says, and neither gate sends a request when it refuses.

- The debug primitives an agent's loop was missing: `workflow validate --file`
  (compile a document without saving it), `workflow duplicate`,
  `exec retry`, `run --revision` (pin a revision) and `debug eval`
  (evaluate an expression against one execution's stored node outputs, read-only,
  under the runtime's own evaluator and environment allowlist).

- Every workflow revision and publish event now records who made it —
  `actorKind`, `actorLabel`, `actorKeyId`, exposed on both listings — and the
  `X-KilasFlow-Skills-Used` header a CLI sends on mutating calls is stored as
  `actorMeta`, so the skills that actually get used are measurable.

- `kilasflow mcp serve`: an MCP server over stdio whose tools are generated from
  the command tree — one per verb, its flags as the tool's properties, and
  `confirm: true` on the guarded ones. A tool call becomes the same invocation
  the CLI dispatches, so the adapter can never describe a capability the CLI does
  not have.

- `kilasflow skills list|show|install|check|export`: the agent skills bundle
  ships **inside the binary** and these five verbs read it, install it into a
  harness directory (`--target claude|codex|agents|dir:<path>`, `--scope
  project|user`, project by default), compare an installed copy with the binary's
  and exit non-zero on drift, and export it as the harness index or a
  deterministic tarball. They are local: no server, no credential, and no
  checkout — which is what makes them work from the distroless image. See
  [`kilasflow skills`](/reference/cli/#kilasflow-skills).

- Two agent skills: `kilasflow-ai-agents` (wiring a chat model, memory, tools and
  an output parser into an agent by AI connection kind; choosing a model node and
  its credential, including a local OpenAI-compatible server; the retrieval
  ingest graph) and `kilasflow-flow-patterns` (loops over batches, files as
  binary references, and a parent calling a child workflow). Both are listed in
  the router skill, and a test fails when a skill is missing from it.
- Every skill ships `references/EXAMPLE.md`: a minimal, connected, validated
  example, fenced as `json kilasflow-workflow` or `json kilasflow-request
  <operation-id>`. `go test` and `make skills-check` compile each workflow
  through `kilasflow workflow validate` and send each request body to its real
  operation against an in-process server holding the shipped catalogue, so an
  example that drifts from the product fails the build. The examples show the
  stored shape of every complex property kind (assignment collection, resource
  locator, resource mapper, fixed collection, key/value), and the n8n example
  is exported and imported again by a test.
- The skills checker refuses a skill that cites the product's own source tree
  (`internal/`, `nodes/`, `cmd/`, `web/src/`, `sdk/`, ...) and a test resolves
  every `(docs: <slug>)` and `skills show <skill> --reference <FILE>` citation,
  so the bundle points an installed agent at pages it can read.

- Pack-trigger lifecycle templates can send a structured parameter (a list or
  an object) as JSON through `{{ .ParameterJSON.<key> }}`, and a `set` request
  can `capture` values from its JSON answer (`capture: {key: "data.id"}`) for
  its `check` and `remove` to read as `{{ .Captured.<key> }}`. Captured values
  are sealed at rest with the credential encryption key, in a new
  `webhook_routes.lifecycle_state` column (migration 000023), and nothing is
  kept without that key. A trigger's HMAC check can take its secret from a
  captured value (`secretCapture`); such a trigger refuses deliveries until the
  secret has been kept.

- Google Sheets (`kilasflow.googleSheets`) and Google Sheets Trigger
  (`kilasflow.googleSheetsTrigger`): n8n's Google Sheets nodes import onto
  native nodes and run. The node reads, appends, updates, appends or updates,
  deletes and clears rows with n8n's operation names, pickers for the document
  and the tab (or an ID or link), and the same column mapper as the database
  nodes; a read keys each row by its header and adds the sheet's own
  `row_number`. The trigger polls on the leased cursor for `rowAdded`,
  `rowUpdate` and `anyUpdate` by comparing row fingerprints, so it needs only
  read access to spreadsheets; it watches up to 20,000 rows and starts a new
  baseline when its settings change. Two OAuth2 credential types,
  `googleSheetsOAuth2Api` and `googleSheetsTriggerOAuth2Api`, use the existing
  Google Connect flow and refresh, and ask for the least scope each node needs
  (`spreadsheets`, or `spreadsheets.readonly` for the trigger, plus
  `drive.metadata.readonly` for the spreadsheet picker). Service-account sign-in, creating
  or deleting spreadsheets and tabs, and the version 3 node shape are refused by
  name at import, and a trigger set to emit the old or both versions of a row
  imports as the new version with a note. The Google Sheets Tool for the AI
  Agent is not part of this change.

- Vector Store Tool (`kilasflow.vectorStoreTool`): an AI Agent tool that
  answers a question from a vector store. It takes a vector store in the new
  **Retrieve (for Vector Store Tool)** mode on its Vector Store port and a chat
  model of its own on its Chat Model port; when the agent calls it, it embeds the
  question, takes the closest documents (Top K, default 4) and returns the
  model's answer drawn from them. Both the internal vector store and the
  Postgres PGVector Store have the retrieve mode: it takes only the embeddings
  sub-node and has a single `ai_vectorStore` output. n8n's
  `toolVectorStore` imports onto it and exports back.

- `kilasflow node options` takes the parameters a property's list depends on:
  `--param name=value` (repeatable, a string) and `--parameters` (a JSON
  object, `@file.json`, or `-` for stdin), beside the existing `--credential`.
  A chat model's model list, which needs the `baseUrl` it is listed from, now
  loads through the verb; the same two flags are on the MCP `node_options`
  tool as `param` and `parameters`.

### Changed

- Help → Documentation and the Settings pointers open the published
  documentation site (<https://kilaslab.github.io/kilas-flow/>) instead of the
  docs folder on GitHub.

- The new schedule dialog's workflow field is searched by typing. Activated
  workflows come first; a workflow that is not activated is listed as such and
  cannot be chosen, so the dialog no longer opens on a workflow that cannot
  be scheduled. Nothing is preselected unless exactly one workflow is
  activated.
- Dashboard forms say what is wrong under the field it is about, in words. A
  refused schedule, data table, column, variable, workflow name or API key
  label shows its message under that input instead of at the foot of the
  dialog, without the `422 —` status in front, and the message goes away when
  the field is edited. A failed save moves focus to the first refused field.
  The Add column dialog states the column name rule before you submit, and
  the schedule form's hint now matches what the cron parser takes: five
  fields, or six with seconds first, UTC unless the expression starts with
  `TZ=Area/City`. Pages for a data table or an execution that does not exist
  offer "Back to data tables" or "Back to executions" instead of "Try again".
- API: a refused cron expression, column name or type, data table name or
  variable key now answers with `errors[].location` naming the body field
  (`body.cron`, `body.name`, `body.columns[1].name`, `body.key`), the same way
  schema validation failures do. `detail` for these is reworded as a sentence
  that names the field by its label, for example `Column name "full name" is
  not valid. Start with a letter, then use only letters, digits and
  underscores, up to 63 characters.` in place of the pattern. Status codes
  and the other fields are unchanged.
- The credential form follows the same rule. A refused credential shows each
  message under the field it is about, named by the field's label, and the
  message goes away when that field is edited. Saving HTTP Header Auth with
  only a name used to say `422 — credential field "name" is required` at the
  foot of the dialog, about the Header name field.
- API: a refused credential now answers with `errors[].location` naming the
  body field (`body.name`, `body.type`, `body.allowedDomains`,
  `body.fields.<key>`), on create, update and the unsaved test. `detail` names
  the field by its label: `Header name is required.` in place of `credential
  field "name" is required`, `Credential type "x" is not supported.`,
  `HTTP Bearer Auth has no field "extra".`. Status codes are unchanged. A
  script that matched the old `detail` text needs the new one.
- The node picker matches a search at the start of a word instead of anywhere
  in the text, so "date" no longer lists MySQL and "if" no longer lists Date &
  Time. Error Trigger is filed under Triggers with the other triggers, and the
  list of triggers starts with Manual Trigger.
- Several node descriptions were rewritten in plain words, without notes on how
  the node is built (for example the Gmail, email, Google Sheets, Google Drive
  and RSS triggers, Wait, Code and Embeddings).
- A node added with nothing selected, a new sticky note and pasted nodes land
  in a free spot instead of on top of a node at the centre of the view.
- The fit-view shortcut (`1`) and Tidy up no longer zoom in past 100%, the same
  as the fit button.
- **Pinned data is replayed by manual runs only.** A run started by a webhook,
  a schedule, a poll, a host event or another workflow, and the retry of one,
  now ignores `pinData` and executes the node, as n8n's production executions
  do. Before, an active workflow with a pinned node replayed the pin on every
  trigger and never called the real service. Activation now validates pinned
  nodes too, so a workflow whose pinned node is misconfigured is refused at
  activation instead of failing on its first production run.
- Pinning a node (the `P` key, the context menu, the toolbar) pins its output
  from the last run on the canvas. A node with no output to pin is no longer
  pinned with an empty output: the pinned-data editor opens for it instead,
  and in a larger selection it is skipped with a notice.
- The embed `run` host command still saves unsaved edits before running. Only
  the toolbar's Execute runs them as a draft.

- CLI: every error ends with what to do next. `error.message`, and the line
  printed on a terminal, is the reason followed by a command to run or a flag
  to pass: a `401` names `kilasflow auth login`, a `404` the listing of what
  was asked for, a usage error the verb's `--help`. The server's own sentence
  stays in `error.detail.problem`. A script that compared `error.message` with
  an exact string needs `error.code` instead.
- CLI: `kilasflow run --wait` names the node that failed and what it said in
  `error.message` (`execution <id> failed at node "call": …`). On a terminal,
  `exec get` prints the run's error, the failed node and a table of node runs
  with durations, `exec trace` and `exec tail` print the error on the
  `execution.failed` line, and `datastore rows` prints the rows' columns.
- CLI: `kilasflow context` adds `credentials` (id, name and type), `skills`
  (the bundle version, where it is installed and whether a copy has drifted)
  and `approximate` on each listing, which marks a `count` that is only the
  first page. With authentication off, `identity` is `{"authDisabled": true}`
  instead of a `401` error.
- A refused run no longer shows "Run failed: 422 — workflow validation failed"
  under the list of issues that already explains it.
- On the execution replay, a node that succeeded only by continuing past an
  error, or that put out no items, is marked as a warning with the reason
  under its name, and connections dash while their source node is running.
- The execution replay no longer repaints a node's ports and icon in its run
  status colour: they keep the node's own colour, and the status is carried by
  the border, the ring and the badge. Edge item counts are set at 11 px.
- Credentials and captured trigger values are sealed in a new, versioned
  format (key id, HKDF-derived key, bound to their tenant, id and type). A
  binary from before this release cannot open it: upgrade every replica
  together, and downgrade only by restoring a backup. Run `kilasflow
  -reseal-credentials` once after upgrading; see [Backups and
  upgrades](/operate/upgrades/#upgrading).
- `DELETE /api/v1/credentials/{id}` refuses a credential a workflow attaches,
  answering `409` with one error per workflow, unless `?force=true` is sent.
  `kilasflow credential delete` exits 5 on that refusal.
- Activating a workflow whose enabled nodes attach a credential the workspace
  does not have is refused with `422` (`config.invalid`), naming the node, the
  credential type and the credential id, instead of activating and failing on
  the first run. A run that reaches such a node fails with `credential "<id>"
  no longer exists in this workspace: attach another credential to this node`.
- `execution.default_timeout` defaults to 2 minutes instead of 1. An AI agent on
  a local or reasoning model routinely needs longer than a minute. Set
  `execution.default_timeout` (`KILASFLOW_EXECUTION_DEFAULT_TIMEOUT`) or a
  workflow's own `executionTimeout` to change it.
- A streamed model request is bounded by silence rather than by total length:
  the node's Timeout option (or the outbound default) now limits the wait for
  the first byte and every pause between chunks, so a reasoning model that
  streams for minutes is no longer cut off mid-answer.
- The Code node's deployment diagnostic now names what an operator has to
  provide — the minimum Go version, the exact binary that was looked for, and the
  two ways to provide it (`KILASFLOW_CODE_GO_BINARY` / `code.go_binary`, or the
  toolchain's `bin` directory on `PATH`) — instead of saying only that no
  compiler was found. The same text is used by the node catalogue, the error a
  Code node run returns and the editor's compilation status.
- A Code node that hits one of its limits now says which one it hit. Running out
  of memory inside the sandbox used to surface as the Go runtime's own
  `fatal error: out of memory` (or as a bare "exited with status 2"); it now
  reads `code ran out of memory inside its 256-page (16 MiB) memory limit`, and
  a code body whose compiled module declares more memory than the deployment's
  limit allows is refused with `this module cannot start inside the
  N-page (N MiB) memory limit` before it runs. Each of the four limits — wall
  clock, linear memory, output bytes and host calls — is a named error a caller
  can test for rather than a message to read.

- `webhook.require_auth` (environment: `KILASFLOW_WEBHOOK_REQUIRE_AUTH`) refuses
  a delivery to any webhook trigger that does not authenticate its callers, with
  a `403` naming the workflow and the fix. It is off by default, a trigger that
  verifies its own senders counts as authenticated, and the boot log states the
  posture either way.

- Per-tenant node visibility: a pack can declare the tenants its node type is
  visible to with a `visibleTo` manifest field, and an operator can override it
  with `packs.visible_to` (environment: `KILASFLOW_PACKS_VISIBLE_TO`). A node
  type outside a tenant's set is invisible in `GET /node-types` and its
  siblings, and compiling or running a document that references it fails with
  the new diagnostic `node.not_available`, distinct from `node.unknown_type`.

- The `@kilaslab/flow-sdk` tarball now ships its `LICENSE` and `CHANGELOG.md`,
  `make sdk-release-check` proves the package the way a consumer installs it,
  and the `sdk-vX.Y.Z` release runbook lives in `sdk/RELEASING.md`.

- `kilasflow <verb>` is a command line as well as a server: bare `kilasflow`
  still serves, every verb in
  [`reference/cli.md`](docs/src/content/docs/reference/cli.md) maps to exactly
  one API operation, and `kilasflow api <operation-id>` reaches every operation
  in the API contract. `--json` prints one stable envelope per invocation and
  the exit code says whether to fix the call, ask the user, wait or report — a
  refused scope is its own code, and a guarded verb refuses without `--yes`.
  `make smoke-cli` proves the tree against a booted server.

- Idempotent execution requests and datastore writes: an `Idempotency-Key`
  header on `POST /api/v1/workflows/{id}/run`, `POST /api/v1/datastores/{id}/rows`
  and `POST /api/v1/datastores/{id}/rows/upsert` makes a retry return the first
  request's outcome instead of repeating its side effect, with durable
  tenant-scoped keys in a new `idempotency_keys` table, retention set by
  `idempotency.retention`, and `Retry-After` on the in-flight 409. The host SDK
  exposes it as `idempotencyKey` on `runWorkflow`, `insertDatastoreRow` and
  `upsertDatastoreRow`.

- `DELETE /api/v1/tenants/{id}` on the operator surface: deletes a customer and
  everything it owns — executions and their payload files, workflows and
  versions, credentials, schedules, webhook deliveries, datastores with their
  physical tables, vector rows, accounts and keys — and answers with the counts
  it removed, per table. It is irreversible, needs the operator credential, and
  is idempotent: repeat it until it reports zeros. See
  [Tenant deletion](docs/src/content/docs/operate/tenant-deletion.md).

- Datastore: an `Increment` row operation on the Data table node, the
  `POST /api/v1/datastores/{id}/rows/increment` operation, and
  `incrementDatastoreRows` in the SDK. One statement adds to a number column on
  every matching row — atomic per row on SQLite and PostgreSQL alike — and
  returns each row as that statement left it, so a counter no longer loses a
  write to a concurrent reader-writer.

- Datastore: an optional `ifUpdatedAt` precondition on the row update and delete
  operations. The write lands only if the row still carries the stamp the caller
  read; a stale stamp answers 409 with the row's current `updatedAt` in
  `errors[0].value`, so the caller retries without a second read.

- Datastore: an upsert whose filter is a single `id eq` condition is one
  `INSERT ... ON CONFLICT (id) DO UPDATE` statement on both drivers. It creates a
  missing row at exactly that id and never inserts the same id twice. Explicit
  ids are bounded to 1..9007199254740991.

### Changed

- Datastore: `updatedAt` is strictly increasing per row. Every write takes the
  greater of the wall clock and one millisecond past the row's current stamp, so
  "untouched since I read it" is a question the column can answer. Under a
  sustained burst above about a thousand writes a second to one row, the stamp
  runs ahead of the wall clock by the length of the burst.

- A webhook binding that had no minted route (only a database that predates
  routes holds one) is given one at boot by the `webhook_route_backfill`
  migration, so its address changes from `/webhook/<label>` to
  `/webhook/<route>`. Read it with `GET /workflows/{id}/webhooks`, and activate a
  Telegram or WAHA workflow again so the sender is given the new address.
  Bindings that already have a route keep it.

- `embed.session_ttl` now sets the default lifetime of an embed session token
  (it was read by nothing); values below one second or above 30 minutes are
  refused at startup.

- `branding.name` and `branding.logo` now default the header of embedded editor
  sessions that carry no branding of their own (they were read by nothing); the
  default of `branding.name` changed from `KilasFlow` to empty, so existing
  embeds keep the headerless look they have today.

- `GET /node-types` and its sibling operations (icon, load-options,
  load-schema) are narrowed to the caller's tenant, embed sessions included, so
  a node type scoped to other tenants answers exactly as an unregistered one
  does. The catalogue responds `Cache-Control: private, no-cache` because its
  body now depends on who is asking.

- The executions list asks for 50 runs a page, says how many it is showing and
  whether more are available, and the workflows page shows the workspace total
  in its heading and "N of M" while a search narrows the list.

- Boot now migrates every datastore to the schema version the build serves,
  after the SQL migrations and before the listener opens, and **refuses to
  start** when it cannot: a datastore ahead of the build, or behind it with no
  step to reach it, is named on stderr and the process exits `1` instead of
  serving requests it would refuse anyway. A datastore an older peer process
  created behind is picked up by a retry every thirty seconds, without a
  restart.

- `GET /api/v1/ready` gained a `datastores` block (schema versions and counts
  only) and answers `503` while a datastore migration is outstanding. The same
  block is carried in that `503`'s problem document, so the spread stays
  machine-readable in the state that reports it.

- `DELETE /api/v1/tenants/{id}` on the operator surface: deletes a customer and
  everything it owns — executions and their payload files, workflows and
  versions, credentials, schedules, webhook deliveries, datastores with their
  physical tables, vector rows, accounts and keys — and answers with the counts
  it removed, per table. It is irreversible, needs the operator credential, and
  is idempotent: repeat it until it reports zeros. See
  [Tenant deletion](docs/src/content/docs/operate/tenant-deletion.md).

- A data table's name is unique within its tenant, compared without regard to
  case or to the spaces around it, the way n8n keeps names unique within a
  project. Creating or renaming onto a taken name answers `409` naming the
  table that holds it, and a By Name reference that more than one table would
  answer is refused rather than resolved to whichever the catalogue listed
  first. Migration 000022 renames the duplicates a database already holds: the
  oldest table of each name keeps it, and every other becomes
  `<name> (<id>)`. A workflow that addressed one of the renamed tables By Name
  now reaches the oldest table of that name instead, so point it at the new
  name or at the id. The "From list" picker tells tables that share a name
  apart by the end of their id.

- A Data table Tool performs the operation it is set to — get, insert,
  update, upsert or delete — where before it only ever read. An Insert with
  nothing to write still reads, which keeps every tool built before writes
  existed reading; an Update or Upsert with nothing to write is refused. On a
  tool that writes, the model supplies values only: a `$fromAI` call or an
  expression may sit in a mapped column's value or a condition's value, and the
  rest of the write (which column a condition reads, its operator, any or all,
  the mapping) is written literally and refused at save if it is not. An n8n
  Data Table Tool imports with its write operation. A match it cannot carry
  imports as "all" and blocking, and the table name, which no tool reads, is
  dropped.

- `kilasflow api <operation>` and the MCP `api` tool ask for the same
  confirmation a guarded verb does when the operation id names one it wraps —
  `--yes` on the command line, `confirm: true` over MCP — and the same
  tenant-wide key. Without it nothing is sent. The MCP `api` tool is annotated
  as destructive.

- A cron that can never fire (`0 0 31 2 *`) is refused with `422`, on a
  schedule and on activating a workflow whose Schedule Trigger carries one. A
  schedule already stored with one is deactivated at the next tick instead of
  firing on every tick, and no longer holds up the others.

- `server.public_url` now also decides the origin the embedded editor's own
  saves and runs carry. Set it whenever KilasFlow sits behind a proxy that
  rewrites `Host`, or those requests answer `403`, and for any deployment that
  browsers reach but the internet does not.


### Removed

- `branding.favicon` and `branding.powered_by` (read by nothing; a configuration
  that still sets them is warned about at start).


### Fixed

- Execution retention no longer stops on a run that once waited. A run that
  paused on an approval or a timer keeps its wait row after it finishes, and
  the sweep deleted the execution without it, so the database refused the
  whole batch and nothing older than that run was ever pruned. The sweep now
  removes the wait with the run.
- Connect with Google works without `server.public_url`. The redirect URI
  sent to Google was always `http://localhost/oauth/callback`, with no port,
  because the request's host was read from a header parameter that is always
  empty, so Google returned to an address that did not match the callback.
  It is now the address the request arrived at, the same one the callback
  uses.
- The Google credential form no longer overflows its dialog: the dialog is
  wider, and Connect with Google sits in the form beside the connection state
  instead of in a footer of four buttons.
- `credentials.Redacted` reports an optional secret that a complete payload
  does not hold as empty instead of as stored. The API already answered that
  way for a saved credential; the two now agree.

- A node added from a "+" or the picker is now the selected node, its settings
  open, and the canvas moves so the node is visible beside the panel. The
  selection could stay on the node it was added from.
- Documentation: two code samples that did not parse (the import call in
  Embedding and multi-tenancy, and the editor mount in the SDK README) are
  closed, the playbook's contract example shows a real version id (`wfv_…`),
  and the SDK README's Install section labels the release and checkout paths.
  The reference host's state file, which holds webhook secrets, is now in
  `.gitignore`, as its README said it was.
- PostgreSQL: an API key whose label, or a user whose email, is longer than 64
  characters can save, publish, unpublish and restore workflows again. Each of
  those writes failed with `500` because the legacy `createdBy` and publish
  `actor` columns were `varchar(64)` while the label can be 255 characters;
  migration 000031 widens both to 255. Rolling it back narrows them again and
  cuts any longer value to its first 64 characters (`actorLabel` keeps the
  whole label). SQLite was not affected.
- Activating, or publishing a revision of, a workflow that calls a sub-workflow
  which is not active, or does not exist, answers `422` (`config.invalid`)
  instead of a `500 workflow operation failed`. The message names the calling
  node and the child by name and id, and says to activate the child first;
  every such node is listed, one `errors[]` entry each, and the CLI and MCP
  carry the same text.
- n8n import: `settings.executionOrder: "v1"` — the order KilasFlow runs in and
  the one every export writes — imports without an issue, so exporting and
  importing a workflow no longer reports a dropped `settings` entry. `"v0"` or
  any other value is reported as lossy, saying KilasFlow always runs the v1
  order; a file with no `executionOrder` stays silent.
- HTTP Request: a 4xx/5xx failure names its status code, method, host and
  response body (cut to 1 KiB), and its error item carries `httpCode`,
  `description`, `method`, `url` and `body` in n8n's shape, with credential
  values scrubbed.
- Node runs record when they started and finished, so durations are real
  instead of 0 ms, retries included.
- `kilasflow exec trace` of a finished run streams every event and ends on the
  run's own outcome; a gap in the history is marked `truncated`.
- Merge in Choose Branch mode waits for both inputs; Always Output Data looks
  only at the first output, as n8n does; batch-shaped nodes (Aggregate,
  Summarize, Limit, Remove Duplicates and others) run as one call under
  continue-on-fail.
- A Wait set to continue using its error output resumes, and every refused
  resume fails on the waiting node instead of leaving the replay all green.
- The execution page shows a timer Wait as "Resumes at <time>" with no
  approval buttons, and a stopped Wait reads Cancelled.
- A run's error names the failing node by its name, and sticky notes are no
  longer listed among a run's nodes.
- The error workflow runs whether or not it is active, its payload carries
  `execution.url` and the last node's name, and the failed run records which
  error workflow it started.
- n8n import: Switch v1/v2 rules keep every rule and branch; a Set row of
  type `null` writes its value unconverted; httpRequestTool imports as the
  HTTP tool; a Workflow Tool calling its own workflow validates; Conversational
  and OpenAI Functions agents import as Tools Agents; a main edge into an
  insert-mode vector store lands on its data loader; provider chat models keep
  their model name and report each option they drop; connections keep n8n's
  order, which `$('X')` follows; and every graph-shape refusal run and
  activate will make is reported as blocking at import.
- n8n export declares `executionOrder: "v1"` and keeps an If node's 2.x
  version.
- AI: an agent's malformed tool arguments go back to the model as an error
  instead of running the tool with `{}`, and an unknown tool name is answered
  with the valid ones; the Structured Output Parser enforces the full JSON
  Schema, nullable types included; a Workflow Tool offers its sub-workflow's
  typed inputs; `$fromAI` in an expression's literal text is not asked of the
  model; the Basic LLM Chain sends an item's images to a vision model;
  reasoning is sent back on the next tool turn and leaked think tokens are
  stripped from the answer.
- Go Code node: a panic reports its message and line, compile errors point at
  the user's own lines, and `workflow validate` reports a compile error before
  anything runs.
- Code (JavaScript): `TextEncoder#encodeInto` reports `read` in UTF-16 code
  units and stops at a whole character.
- Editor: Cmd+A, edge selection, wheel panning and n8n's shortcuts work, and
  Cmd+S saves from inside a field; typing in the inspector rebuilds only the
  edited node (24 ms instead of 106 ms per key at 300 nodes); the minimap, zoom
  controls, Chat button and inspector no longer cover one another at
  1024–1440 px; a placeholder draws only the ports its edges use and every node
  type has its own glyph; revision preview fits the view; save and leave
  messages no longer show revision ids or a native confirm.
- Data tables: one header per column with its type, localized datetimes, and
  an export file named after the table.
- With authentication off, pages no longer call `/auth/me`, and `/login`
  steps aside.
- Credential tests say a type is untestable instead of "Test failed"; OpenAI
  credentials take a base URL; Telegram's base URL is optional and has a probe.
- `/docs` opens dark, offers no Ask AI, MCP, registry, Share or Deploy
  features, and logs no CSP errors.
- An embedded editor reads the credential type catalogue instead of logging a
  403 on every load; embeds publish only with `workflow:publish` and activate
  only with `workflow:activate`.
- Boot warnings use the configured log format, and `KILASFLOW_ENCRYPTION_KEY`
  is not reported as ignored.
- CLI: `skills check` compares only KilasFlow's own skills and
  `skills install --scope project` lands at the project root; `debug eval`
  reads a node's input at a chosen run and item; the document `workflow get`
  prints validates and saves unchanged; a verb run with no server URL exits 2.
- The published workflow JSON Schema accepts every connection kind the engine
  does.

- The Webhook node's panel shows the address that answers, with your host and
  a copy button, instead of `/webhook/<path>`. That path is not a route: the
  live address carries a minted route, so the URL the panel used to show
  answered 404. The address is read from `GET /workflows/{id}/webhooks` once
  the node is saved with a path, and reads "Not live yet" until the workflow
  is activated; before the first save the panel says the address appears on
  save rather than showing one. It stays readable and copyable when the
  editor is read-only.
- Code (JavaScript): `this.helpers.httpRequest` rejects a status outside 2xx
  as n8n's does: an `AxiosError` reading "Request failed with status code
  404", with `status` and axios's `code`, and with no `response`, since n8n's
  has none. It used to read "The request failed with status 404 Not Found",
  so code matching n8n's message took the wrong branch.
- A node with Always Output Data (`alwaysOutputData`) no longer runs when the
  node before it sent it nothing. It used to run on no input and hand on an
  empty item, so the nodes after it ran too, and a Loop Over Items whose body
  carried the setting fed that item back into the loop and never finished
  until the execution timed out. As in n8n, the setting only adds the empty
  item when the node did run and returned nothing. A run resumed after a Wait
  likewise no longer runs a sibling branch that had been sent no items.
- `$('Name').all()`, `.first()` and `.last()` read the output of that node the
  current node is connected to, as n8n does, in expressions and in Code alike,
  and in the expression debugger. They used to read every output joined, so
  after an IF `.all()` held both branches and `.last()` could be the other
  branch's item. A node the current one is not connected to is read at its
  first output. In Code, `.first(branch, run)` and `.last(branch, run)` take
  the arguments `.all()` already took.
- A Code node in "Run Once for All Items" mode that continues on failure
  answers a throw with one error item, as n8n's does, not one per input item,
  so the node after it runs once; the item carries no input item's fields, and
  the failure is not retried (a worker that crashed or could not start is
  still an ordinary failure, retried and tolerated per item). A Code node's
  error items carry `error` as n8n's text, the message and the line, such as
  `boom [line 1]`, without the error's type or the item, so
  `{{ $json.error }}` reads the text and `{{ $json.error.message }}` is empty,
  as in n8n. Other nodes' error items keep the `{ message, node }` object.
- A path under `/api/` that no route serves answers `404` with
  `application/problem+json` for every method. It used to answer the editor's
  page with `200 text/html`, which a script or an agent read as success and then
  failed parsing.
- An agent's HTTP Request Tool hands the model the whole response, as n8n's
  does. A JSON array used to reach the model as its first element alone, so an
  agent asked how many customers an endpoint listed answered one, and the run
  stayed green. Several items now arrive as a JSON array, and a response past
  256 KiB is cut with a note saying how much is missing.
- Boot no longer logs that `KILASFLOW_ENCRYPTION_KEY`, `KILASFLOW_EMBED_SIGNING_KEY`
  and the other secret variables were ignored. A variable that a `*_env`
  setting names is used, so it is not reported, and the warning for a variable
  that really matches nothing names the variable and only suggests a key it is
  close to.
- The links on the root page, the type labels in a data table's header and the
  Failed badge on the executions list read at 4.5:1 or better in both themes.
- A chat model node that never set "Stream output" now streams, as the editor
  already showed. An absent `stream` key used to mean off.
- An agent ended by the workflow's own execution timeout says so, and names
  `executionTimeout` and `execution.default_timeout`, instead of blaming the
  deployment's ten-minute model ceiling.
- Clicking a validation issue in the editor opens the node it names. Svelte
  Flow's stale selection report used to deselect it again at once.
- Datastore: `Insert` on SQLite read its id back with a second connection
  running `SELECT last_insert_rowid()`, which is per-connection state, so a
  concurrent insert could return another writer's row. Both drivers now use
  `INSERT ... RETURNING id`.

- Datastore: `updatedAt` could repeat within one millisecond, so a precondition
  holding a stale stamp was accepted and a compare-and-swap retry loop lost
  updates. The stamp no longer repeats.

- Datastore: `Increment` issued `SELECT`, `UPDATE`, `SELECT` while the node and
  API wording claimed one statement. It is one `UPDATE ... RETURNING` now, and
  the rows it returns are that statement's own images.

- Auto-refresh on the executions list now keeps working, and keeps the runs you
  have already loaded, when the workspace has more runs than fit on one page,
  and again after the tab has been in the background.

- An embedded editor saves and runs from a host page on another origin. Its
  requests carry KilasFlow's own origin, which used to be refused with `403`;
  they now pass when the frame names the host the session was minted for.

- Guarded CLI verbs and MCP `confirm: true` calls work with auth off, the
  default, where every one used to fail with `401`. The CLI confirms that auth
  is off from the server's OpenAPI document, so a wrong credential on a server
  with auth on is still refused.

- A Wait inside Loop Over Items resumes on every batch. The second batch used to
  fail with "suspended node already completed"; a resume that is refused now
  marks the Wait failed instead of leaving every node green.

- A node that continues on failure and waits on one of its items (an approval,
  or a Wait with a per-item duration) now hands on what the items before that
  one produced when it resumes, tolerated error items included, ahead of the
  resumed item and on the same output they were routed to. They used to be
  dropped, and downstream saw only the resumed item. The node's items are one
  run however many of them wait: one trace row, one run of the nodes after it,
  one return to an enclosing loop per batch, and the execution's output holds
  every item rather than only those after the last wait.

- `$('Node').item` resolves through a node that changed the item count and on
  both branches of an error output or a continue-on-fail failure. Behind an IF,
  Set, Merge or a loop that follows such a node, where the pairing is not
  recorded exactly, it is refused rather than guessed from a position, and a
  sub-workflow's items no longer carry the child run's pairing back into the
  caller.

- Deleting an active workflow unregisters its triggers with the remote service,
  the way deactivating one does.

- Boolean arguments to MCP tools (`run.wait`, `api.list`,
  `skills_install.dry_run`) reach their flags, both true and false.

- Searching a data table's rows no longer starts an endless request loop, and
  switching between data tables no longer fetches twice or shows the previous
  one while the next loads.

- A timestamp that was never set shows as "—" rather than as "Jan 1".

- n8n import: a node whose `typeVersion` is a string (`"3.4"`) imports at that
  version, where the whole file used to be refused with a Go decoding error.
  `maxTries`, `waitBetweenTries`, `position` and a connection's `index` accept
  a numeric string too. The node flags are on only when they are literally
  `true`, which is how n8n reads them. A value that is not a number at all is
  named in the import report, and a file that still cannot be read is refused
  in words that name the node and field rather than a Go struct.

- n8n import: a loop that does not close onto Loop Over Items is reported as
  `blocking`, one entry per loop, naming its nodes in order. It used to import
  with nothing blocking, and then run and activate refused it with
  `workflow.invalid_topology`. The report uses the compiler's own cycle rule,
  so the two cannot disagree. It names the loop even beside other blocking
  issues, where the compiler would only reach the loop once those were fixed.

- The skills no longer tell an agent that shipped verbs do not exist: activation,
  deactivation and delete, `workflow validate` and `duplicate`, `run --revision`,
  the guarded credential, datastore and tenant writes, the `skills` verbs and
  `--skills-used` are described as the binary has them. A drift test now reads
  every sentence of a skill's not-shipped claims, and the whole bundle's prose,
  for a shipped verb, flag or operation denied in any wording.

- The message a SQLite install shows for the vector store, and the one a PostgreSQL
  without the pgvector extension shows at start, name the vector store node alone.
  They used to say the embeddings node needs pgvector too, which it never did: it
  calls an OpenAI-compatible HTTP API and runs on either database.

- n8n import: a Postgres PGVector Store saved with no `mode` imports in n8n's
  default mode, retrieve, and one saved with no table name reads n8n's default
  table, `n8n_vectors`, instead of `documents`. Template 16706 now imports with
  no edge held back: its store's `ai_embedding` edge and its `ai_vectorStore`
  edge into the Vector Store Tool used to be dropped. A workflow imported in
  that shape before this change saved the store with no mode, which this server
  reads as an insert, so import it again.


### Security

- Cancelling an execution needs the run scope. It was held to the read scope,
  so a read-only embed session or scoped key could stop runs of its workflow.
  A host that lets read-only sessions cancel must add `workflow:run` to them;
  the refusal is `403` with "cannot cancel executions". The dashboard and an
  unscoped tenant key are unaffected.
- Cancelling an execution checks who it belongs to before it cancels. An embed
  session or a workflow-bound key that named another workflow's execution was
  answered `404`, as intended, but the run had already been cancelled. Any
  such caller holding the read scope could stop any run in its tenant.
- A scoped API key bound to one workflow can no longer read, cancel, evaluate
  or retry another workflow's execution by its id. The listing was already
  narrowed to the key's workflow; a single execution was not, and now answers
  `404` the way it does for an embed session.
- A retry spends the tenant's run rate limit, as a run does.
- A stored credential's sealed payload opens only in the row it was written
  for: copied into another tenant's credential, another credential, or a
  credential of another type, it no longer opens. The credential master key no
  longer seals anything directly or signs the Google Connect state; both use
  keys derived from it with HKDF. A key given as a raw 32-character string is
  accepted with a warning at boot.
- A secret binding may only name a `KILASFLOW_EXTERNAL_SECRET_TOKEN_<NAME>`
  variable for its manager token, checked when it is saved and when it is used,
  and a Google token refresh or Connect no longer seals the resolved value of an
  `ext://` client secret over its reference.
- Database credentials verify the server certificate by default: an empty
  Postgres `sslMode` means `verify-full` and an empty MySQL `tls` means
  verified TLS. A server with a self-signed certificate now needs the opt-out
  named in the error (`require`, `skip-verify`).
- A Data table condition takes its column and operator from the node, never
  from the incoming item; a whole-row condition written as one expression is
  refused at save.
- A node with several credentials resolves them in its declared order, and a
  field value is never expanded again as a template.

- An embedded guest editor or a narrowed agent token can no longer send a
  credential it may use to a host of its own and read the secret. Three rules
  close it:
  - OpenAI and OpenRouter credentials saved with no allowed domains are held to
    `api.openai.com` and `openrouter.ai`. Telegram and WAHA credentials are held
    to the host of their own base URL, so a local Bot API server keeps working.
    Google credentials keep their Google hosts. The default applies to
    credentials stored before this release too. The API reads each credential
    back with the scope it enforces, and the credential form says what leaving
    the field empty means, and a redirect is held to that default scope too.
    **Behaviour change:** an existing OpenAI or OpenRouter
    credential that a chat model node sends to a gateway or proxy through its
    base URL, with no allowed domains saved, is now refused there. Add the
    gateway's host to the credential's allowed domains.
  - A node may carry only a credential type it declares. A workflow that
    attaches another type, such as an OpenAI key on an HTTP Request node, no
    longer runs or activates, and the problem names the node, the type and the
    types the node accepts. The draft still saves.
  - An embed session and a scoped API key may not save, run or retry a workflow
    that attaches an unscoped credential to a node that calls out. An unscoped
    credential is one that has no allowed domains of its own or from its type.
    Scoping the credential lifts the refusal. Database, SQLite and JWT
    credentials, credentials a Webhook or Form trigger only verifies against,
    and credentials on a disabled node, are not affected. The tenant's own keys and the dashboard are
    unaffected.

- An embed session's credential listing no longer discloses other
  credentials through its paging cursor. The listing was filtered after the page
  was cut, and the cursor still named the last row of the unfiltered page, so
  paging with `limit=1` walked every credential name and id in the tenant. The
  session's grant is now applied in the query, and every row and cursor comes
  from it.

- A secret placed in a URL no longer leaks through a failed request's error.
  Go's transport error prints the whole URL, so an `httpQueryAuth` secret (in
  the query) or a Telegram bot token (in the path) reached the execution's
  error, the error item a failure branch sends on, logs, option-loader answers,
  WASM pack errors, Telegram polling logs and a trigger activation's 502
  detail. Every outbound call now reports only the scheme and host, and a
  node's error and error items are scrubbed of the secret values of every
  credential the node resolved before they are stored or passed on.

- A credential's header no longer follows a redirect to another host. Go
  drops only `Authorization` and `Cookie` across hosts, and a credential with
  an empty domain list allowed every host, so an `X-Api-Key` (`httpHeaderAuth`,
  `wahaApi`) or a custom template's headers reached whatever host a redirect
  named. While a credential is attached, a redirect now stays on the first
  request's host when the credential names no domains, stays inside its
  domains when it names some, and never steps down from `https` to `http`.
  Trigger lifecycle requests (pack registration templates and the Telegram
  trigger's registration and polling calls) and Telegram file downloads now
  check the credential's type and domains and bind the same redirect scope a
  node's request does. The AI chat model and embeddings calls bind it too, so
  their `Authorization: Bearer` key no longer follows a same-host redirect
  down to plain `http`; Vault reads and Google OAuth token requests stay on
  their own host and on `https`.

- A webhook trigger using Header auth no longer stores its shared secret. With
  a custom header name such as `X-Hook-Pass`, the secret was kept in the stored
  trigger payload and shown in the execution view, because read-side redaction
  recognises common header names only. The verified header is now stored as
  `[redacted]` under the name its credential gives.

- A page a workflow returns from a webhook — a Respond to Webhook body or a
  trigger's `responseData` acknowledgement — no longer runs as the instance.
  Every webhook answer carries `Content-Security-Policy: sandbox …` without
  `allow-same-origin`, plus `X-Content-Type-Options: nosniff`, forced over any
  such header the workflow set, so the page's script runs in an opaque origin
  and cannot use the dashboard's session or read its API. The page still runs
  its script, submits its forms and opens its links; `localStorage` is no
  longer available to it. Hosted form pages carry a stricter policy with no
  script at all.

- **Breaking:** a SQLite credential opens a file only inside its tenant's own
  directory, `<sql.sqlite_root>/<tenant>/`, and its path is read relative to
  that directory. `sql.sqlite_root` defaults to `./data/sqlite`, beside the
  default database. An absolute path, a `..` escape, a path through a symbolic
  link, and anything that is not a regular file (a directory, device, FIFO or
  socket) are refused. Before, any path the process could open was accepted,
  and a missing file was created there. On a multi-tenant install a tenant
  could therefore read and write other tenants' SQLite files, and create files
  anywhere the server could write. An existing SQLite credential that names an
  absolute path now fails its test and its node runs. To fix one, move the file
  to `<sql.sqlite_root>/<tenant>/` and change the path to its name there. A
  single-tenant install that needs the old behaviour can set
  `sql.sqlite_unconfined: true` (`KILASFLOW_SQL_SQLITE_UNCONFINED`), which logs
  a warning at every boot. An empty `sql.sqlite_root` turns SQLite credentials
  off.

- Opening a SQLite file returns at the caller's deadline even when the driver
  blocks inside its open, which it does with no context. A credential test of
  such a file used to hang past its deadline. Its in-flight claim was then never
  released, so every later test of that credential answered 409 "already
  running", and a node run on it held an engine worker indefinitely. A file whose
  earlier open is still stuck is refused straight away rather than queued behind
  it, and the number of stuck opens is capped. The credential test endpoint also
  answers by its deadline whatever its probe does, and releases its claim.

- Google Connect is bound to the browser that started it, is single-use, and
  uses PKCE. The state used to be a bearer token for ten minutes: someone could
  send their authorize URL to a victim, and the victim's consent stored the
  victim's Google tokens in the sender's credential. Starting Connect now sets
  an HttpOnly, SameSite=Lax nonce cookie whose hash is signed into the state,
  and the callback refuses a browser without it. A used state is recorded in
  the database, so a replayed callback is refused on every replica. The code is
  exchanged with an S256 PKCE verifier derived from the nonce. A Connect popup
  opened before the upgrade has to be started again. The start request must now
  come from the browser that will open the popup, as the dashboard's does: a
  backend that calls it with an API key and hands the URL to a browser is the
  shape of the attack, and its callback is refused. Behind a proxy that
  rewrites `Host`, set `server.public_url` so the callback reaches the host
  that set the cookie.

- Testing an unsaved edit of a credential can no longer send its stored
  secret to a host of the caller's choosing. A redaction placeholder is filled
  from storage only while the edit keeps the stored host, port, base URL and
  URL; otherwise the test is refused with a 422. A test that uses a stored
  secret runs under the stored `allowedDomains`, narrowed by any scope the
  request sends, instead of under the request's scope alone. `credentialId` is
  checked against the caller's tenant before it is used. A tenant can run at
  most four credential tests at once (a fifth is answered `429`), so random
  credential ids no longer buy unlimited parallel probes. The dashboard now
  sends the form's scope with a test.

- Updating a credential keeps every field and the scope the request leaves
  out. An update used to clear any field it did not send, so a rename silently
  dropped a JWT private key or the refresh token Connect stored. It also read a
  missing `allowedDomains` as "unrestricted", so a rename let the secret go to
  any host. Now a field is cleared by sending it empty, and the scope only by
  sending an empty list. Creating a credential refuses the redaction
  placeholder as a value instead of storing the bullets as the secret, and a
  listing masks only the secrets that are set: an optional one that was never
  written reads as empty.

- A JavaScript worker process runs one tenant's Code-node and Sort-comparator
  scripts and never another's, so code that escaped the engine and stayed in a
  worker cannot see a later tenant's jobs. A script whose tenant has no idle
  worker starts a fresh one, which costs one cold start (about 8 ms); at
  `code.javascript_max_concurrent` workers, the worker idle longest, another
  tenant's, is stopped to make room.

- A refused request's problem document no longer echoes the request back. A
  missing or unexpected property, or a body that does not parse, used to answer
  with the whole body, a credential's secrets included; on an operation that
  carries a secret (credentials, login, users and API keys) no value is echoed
  at all. The CLI and the MCP tool results also redact whatever an older server
  or a proxy still echoes, and `--verbose` no longer prints a credential's
  secret from the request body it traces.

- Another page that frames the embedded editor and hands it a host's token is
  refused on every request the frame makes, reads included: the frame names the
  host it completed the handshake with, and a request naming any other is
  refused.

- Pack-trigger lifecycle templates escape each value for where it lands: a
  path segment or a query value in a URL, a string in a JSON body. A value that
  would stand before a URL's path, a header value with a line break, a dot
  segment or a body that is not valid JSON is refused, and nothing is sent. A
  session name could previously move a WAHA registration, with the tenant's API
  key, to another endpoint.

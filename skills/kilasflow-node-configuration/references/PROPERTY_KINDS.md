# Property kinds, visibility and shared settings

Every node parameter is a `property.PropertyDefinition`, and both the node
catalogue and the credential catalogue validate against it — which is why the
package is a leaf.
`kilasflow node describe <type>` prints exactly this for one type, at the version
the server would resolve a document to.

## One definition

| Field | Meaning |
| --- | --- |
| `key`, `label`, `description` | the stored name, the caption, the help text |
| `kind` | which control renders it and what value it stores — the closed set below |
| `required` | required for the configurations that show it, not always |
| `default` | what a fresh node starts with, and what an absent value means to most nodes: write the value when it matters; under `multipleValues` it describes one element |
| `options` | a select's fixed values, and nothing else |
| `fields` / `groups` | the nested properties of a `collection` / `fixedCollection` |
| `modes` / `mapper` / `assignments` | a locator's modes, a mapper's declaration, an assignment collection's default rows |
| `typeOptions` / `loadOptions` | refinements of the control, and where its values are fetched at edit time |
| `visibleWhen` / `displayOptions` | the visibility rule |

Nested content is in typed fields rather than overloaded onto `options`; a field
whose meaning depended on its sibling kind would produce a JSON schema nothing
can express.

## The kinds

The set is closed, and an unknown kind is refused at registration. A test pins
this table to the kinds the product accepts.

| Kind | Stores |
| --- | --- |
| `string` | text; `typeOptions.rows` makes it multi-line |
| `number` | a number |
| `boolean` | true or false |
| `options` | one of the declared `options` values |
| `multiOptions` | several of them, as a list |
| `collection` | an optional group of the properties in `fields`, added as a unit |
| `fixedCollection` | repeatable named groups (`groups[].fields`) |
| `notice` | read-only guidance: it holds no value, is never required, never stored |
| `json` | a raw JSON document |
| `dateTime` | a date and time |
| `keyValue` | rows of name/value pairs |
| `conditions` | the filter conditions the IF, Switch and Filter nodes evaluate. With `typeValidation` `loose`, a `dateTime` condition also reads Unix seconds and milliseconds |
| `assignmentCollection` | ordered `{name, type, value}` rows whose editor is chosen by each row's type |
| `resourceLocator` | one resource named three ways (searched, by name, by id) plus which way was used |
| `resourceMapper` | a column map typed against whatever a locator picked |

`options` is spelled that way because n8n spells it that way: two names for one
control would make every generated pack guess which one this server speaks.

## Type options

`TypeOptions` refines a control rather than multiplying kinds, and an unknown key
is refused at registration:
`password` masks a field, `rows` makes a string multi-line, `minValue` and
`maxValue` bound a number, `numberPrecision` fixes its decimals,
`multipleValues` makes the property a list, `multipleValueButtonText` labels
the add button, `repeatedNames` lets a `keyValue` field hold one name on several
rows (stored as a list under that name), `fieldNames` says that a string holds the
name of a field (`one`) or several with commas between them (`list`) and never
`{{ $json.id }}`, and `operations` narrows a `conditions` field to the
operations its reader runs (a SQL node's WHERE lists only the comparisons it
builds).

`multipleValues` is the one flag to carry across exactly: the property's
`default` then describes **one element**, not the collection. A property with
`multipleValues` and `default: {}` defaults to an empty list whose elements look
like `{}` — it does not default to `{}`.

## Visibility, and why required is computed

- `visibleWhen` is the shorthand: entries on different keys must all match by
  equality, and several entries on one key mean "one of these values".
- `displayOptions` is the full rule — show and hide groups, several accepted
  values per key, operators beyond equality, a type-version gate — and when it is
  set it **replaces** the shorthand, so a property has exactly one rule.
- Visibility is always evaluated against the parameters **with defaults filled
  in**, which is why a rule reading a key nobody ever stored
  still shows the right field.
- A hidden property is not required, so required-ness is computed per node. The compiler
  refuses a missing one (absent, blank text, an empty expression, a locator with
  nothing chosen, an empty list) as `config.required` at
  `/nodes/N/parameters/<key>`, and
  a missing credential as `config.required` at `/nodes/N/credentials/<type>`.

## Conditions

IF, Filter and the trigger filters store rows of comparisons, and each Switch rule holds the same
shape:

```json
{
  "combinator": "and",
  "conditions": [
    {
      "leftValue": { "mode": "expression", "value": "{{ $json.status }}" },
      "operator": { "type": "string", "operation": "equals" },
      "rightValue": "open"
    }
  ]
}
```

`combinator` is `and` or `or`. An `options` object beside them takes `caseSensitive` and
`typeValidation` (`strict` or `loose`). `exists`, `notExists`, `empty`, `notEmpty`, `true` and
`false` need no `rightValue`. The operations of each type:

| Type | Operations |
| --- | --- |
| `string` | `exists` `notExists` `empty` `notEmpty` `equals` `notEquals` `contains` `notContains` `startsWith` `notStartsWith` `endsWith` `notEndsWith` `regex` `notRegex` |
| `number` | `exists` `notExists` `empty` `notEmpty` `equals` `notEquals` `gt` `lt` `gte` `lte` |
| `boolean` | `exists` `notExists` `empty` `notEmpty` `true` `false` `equals` `notEquals` |
| `dateTime` | `exists` `notExists` `empty` `notEmpty` `equals` `notEquals` `after` `before` `afterOrEquals` `beforeOrEquals` |
| `array` | `exists` `notExists` `empty` `notEmpty` `contains` `notContains` `lengthEquals` `lengthNotEquals` `lengthGt` `lengthLt` `lengthGte` `lengthLte` |
| `object` | `exists` `notExists` `empty` `notEmpty` |

A SQL node's `where` is the same rows with a column name as `leftValue`, and only the
operations in its own `typeOptions.operations`.

## Resource locator

A locator is stored as a self-describing object carrying the `__rl` sentinel —
`{__rl: true, mode, value}`, n8n's own shape — rather than a bare string with a
sibling mode parameter, which loses the pairing the moment visibility hides one
half. A bare string, which an older document carries, is still read as a
locator. Each mode declares how it renders
and, for a list mode, its own loader, so "from list" searches and "by id" does
not. One mode name is refused outright: a mode literally called `expression`
would be indistinguishable from the expression marker, which uses the same
`mode` and `value` keys.

## Resource mapper

`resourceMapper` types the columns inside whatever its locator picked. Its
declaration names the schema loader, whether auto-mapping is offered, whether
matching columns are required, and the label of the values column; each column
carries an id, a display name, a type, a required flag, match eligibility,
read-only-ness and any fixed options. The columns themselves come from the
sibling operation — see LOAD_OPTIONS.md. A mapper that sets `modelDefinable` (the
Workflow Tool's `workflowInputs`) lets each column be left to the model, stored as
one whole `$fromAI` call, with a column that has no entry counting as the model's
(`ai.WholeFromAICall`, `nodes.WorkflowToolInputs`).

## Assignment collection

Rows are `{name, type, value}`; the declared type is a closed set — `string`,
`number`, `boolean`, `array`, `object` — and a row without a name is refused at
registration because it would write nothing. One field set twice takes the later
row's value, which is how `kilasflow.set` documents itself.

## Shared settings

Every built-in node declares the same settings block, and they are stored in
`node.settings`, never in `node.parameters`:

| Setting | Default | Bound or accepted values |
| --- | --- | --- |
| `continueOnFail` | false | — (a tolerated failure emits an error item) |
| `retryOnFail` | false | — |
| `timeoutSeconds` | 0 | 0 to 86400 |
| `maxTries` | 3 | 1 to 8, shown when `retryOnFail` is on |
| `waitBetweenTries` | 1000 | 0 to 300000 ms, shown when `retryOnFail` is on |
| `alwaysOutputData` | false | — |

The compiler also accepts `onError` in `settings`, one of `stopWorkflow`,
`continueRegularOutput` or `continueErrorOutput`, and adds the node's own
`error` output port when it is the branch form — which is what makes a
connection from that port compile.

A numeric setting outside its bound, or an `onError` that is not one of the
three, is refused at compile as `config.invalid` at `/nodes/N/settings`.

## Ports, versions and names

- A connection names a port by its `name`. A definition with `portsFromParameters`
  computes them, and its `inputs` and `outputs` are those of an unconfigured node:

  | Node | Ports it has |
  | --- | --- |
  | `kilasflow.switch` | outputs `0`, `1` and so on, one per rule; one more after the last for `fallbackOutput: "extra"` |
  | `kilasflow.textClassifier` | outputs `0`, `1` and so on, one per category; one more for `options.fallback: "other"` |
  | `kilasflow.sentimentAnalysis` 2 | outputs `0`, `1` and so on, one per category in `options.categories` |
  | `kilasflow.merge` | inputs `input1`, `input2` up to `numberInputs` |
  | `kilasflow.modelSelector` | inputs `model1`, `model2` and so on, one per model |
  | `kilasflow.datastore` | outputs `true` and `false` for `ifExists` and `ifNotExists`; the condition holds on `true` |
  | `kilasflow.agent`, `kilasflow.agentTool`, `kilasflow.chainLlm` | also the input `fallbackModel` with `needsFallback` |
  | `kilasflow.openAi` | the input `tools` only to message a model |
  | `kilasflow.chatTrigger`, `kilasflow.respondToChat` | the input `memory` with `options.loadPreviousSession: "memory"`, or `options.memoryConnection` |
  | `kilasflow.chainSummarization` 2 | the input `document` in place of `main` for `operationMode: "documentLoader"`; `splitter` for `chunkingMode: "advanced"` |
  | `kilasflow.embeddings` | no `main` with `mode: "cluster"` |
  | `kilasflow.vectorStore` and the stores of the services | by `mode`: `insert` takes `embedding` and `document`, `getMany` takes `main` and `embedding`, `retrieve` answers on `vectorStore`, `retrieve-as-tool` on `tool`; `reranker` with reranking on |

  A wrong name is refused with the names the node has. A numbered port is a
  position: put a rule in the middle and every later branch moves, so change the
  connections after it too, the fallback's included.
- A document's `typeVersion` resolves **downward**: the highest registered
  version not greater than the one asked for, or the highest when none is asked
  for. An unknown type is `node.unknown_type`, an unknown-or-too-high version
  `node.unknown_version`.
- A type scoped to other tenants is absent from the catalogue, the icon route and
  the loaders, exactly as if it were unregistered; only a document that
  references it reports `node.not_available`.
- An undeclared key is not refused generically: the compiler refuses a missing
  required key (`config.required`), a node's own `Validate` may refuse a value it
  cannot use (`config.invalid`, path `/nodes/N/parameters`), and anything else is
  never read by the executor, which reads the keys its definition declares.

## Further reading

The node catalogue and the CLI that prints it are documented beside the product
(docs: concepts/node-registry, reference/cli); `kilasflow node describe <type>`
is the live definition.

---
title: Node types
description: "The nodes of a server, their icons, the choices of a field and the expression grammar."
sidebar:
  order: 13
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List supported node types

`GET /api/v1/node-types` (`list-node-types`)

Returns the server-defined, versioned node catalogue used by the workflow editor and compiler, narrowed to the caller's tenant.

A node type scoped to other tenants is absent, exactly as if it were not registered; an embed session sees what its own tenant sees, narrowed further to the node types its host declared at mint (`allow.nodeTypes`), if any.

```sh
curl "$KILASFLOW_HOST/api/v1/node-types" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
[
  {
    "category": "string",
    "codex": {
      "aliases": [
        "string"
      ],
      "categories": [
        "string"
      ],
      "subcategories": {}
    },
    "credentialTypeParameter": {
      "parameter": "string",
      "visibleWhen": [
        {
          "equals": null,
          "key": "string"
        }
      ]
    },
    "credentials": [
      {
        "required": false,
        "type": "string",
        "visibleWhen": [
          {
            "equals": null,
            "key": "string"
          }
        ]
      }
    ],
    "description": "string",
    "displayName": "string",
    "documentationUrl": "https://flows.example",
    "eventCatalogue": [
      {
        "sample": null,
        "schema": null,
        "title": "string",
        "type": "string"
      }
    ],
    "group": [
      "string"
    ],
    "hostEvents": {
      "eventPath": "string",
      "events": [
        "string"
      ],
      "parameter": "string"
    },
    "icon": {
      "dark": "string",
      "light": "string"
    },
    "iconColor": "string",
    "inputs": [
      {
        "allowedNodeTypes": [
          "string"
        ],
        "displayName": "string",
        "kind": "string",
        "maxConnections": 0,
        "name": "string",
        "required": false
      }
    ],
    "loopEntry": false,
    "outputs": [
      {
        "allowedNodeTypes": [
          "string"
        ],
        "displayName": "string",
        "kind": "string",
        "maxConnections": 0,
        "name": "string",
        "required": false
      }
    ],
    "parameters": [
      {
        "assignments": [
          {
            "id": "string",
            "name": "string",
            "type": "string",
            "value": null
          }
        ],
        "default": null,
        "description": "string",
        "displayOptions": {
          "hide": [
            {
              "key": "string",
              "operator": "string",
              "values": []
            }
          ],
          "show": [
            {
              "key": "string",
              "operator": "string",
              "values": []
            }
          ],
          "showAny": [
            [
              {
                "key": "string",
                "operator": "string",
                "values": []
              }
            ]
          ]
        },
        "fields": [
          {
            "assignments": [
              {
                "id": "string",
                "name": "string",
                "type": "string",
                "value": null
              }
            ],
            "default": null,
            "description": "string",
            "displayOptions": {
              "hide": [
                {}
              ],
              "show": [
                {}
              ],
              "showAny": [
                [
                  {}
                ]
              ]
            },
            "fields": [
              {
                "assignments": [
                  {}
                ],
                "default": null,
                "description": "string",
                "displayOptions": {},
                "fields": [
                  {}
                ],
                "groups": [
                  {}
                ],
                "initial": null,
                "key": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "mapper": {},
                "modes": [
                  {}
                ],
                "options": [
                  {}
                ],
                "required": false,
                "typeOptions": {},
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "groups": [
              {
                "fields": [
                  {}
                ],
                "key": "string",
                "label": "string"
              }
            ],
            "initial": null,
            "key": "string",
            "kind": "string",
            "label": "string",
            "loadOptions": {
              "baseUrlCredentialField": "https://flows.example",
              "baseUrlParameter": "https://flows.example",
              "credentialOptional": false,
              "credentialType": "string",
              "dependsOn": [
                "string"
              ],
              "endpoint": "string",
              "itemsPath": "string",
              "labelTemplate": "string",
              "method": "string",
              "name": "string",
              "source": "string",
              "valueField": "string"
            },
            "mapper": {
              "matchesLoosely": false,
              "matchingColumnsRequired": false,
              "modelDefinable": false,
              "schema": {},
              "supportsAutoMap": false,
              "valuesLabel": "string"
            },
            "modes": [
              {
                "hint": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "name": "string",
                "pattern": "string",
                "patternHint": "string",
                "placeholder": "string"
              }
            ],
            "options": [
              {
                "label": "string",
                "value": "string",
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "required": false,
            "typeOptions": {
              "editor": "code",
              "editorLanguage": "javaScript",
              "fieldNames": "one",
              "jsonValue": false,
              "maxValue": 0,
              "minValue": 0,
              "multipleValueButtonText": "string",
              "multipleValues": false,
              "numberPrecision": 0,
              "operations": [
                "string"
              ],
              "password": false,
              "repeatedNames": false,
              "rows": 0
            },
            "visibleWhen": [
              {
                "equals": null,
                "key": "string"
              }
            ]
          }
        ],
        "groups": [
          {
            "fields": [
              {
                "assignments": [
                  {}
                ],
                "default": null,
                "description": "string",
                "displayOptions": {},
                "fields": [
                  {}
                ],
                "groups": [
                  {}
                ],
                "initial": null,
                "key": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "mapper": {},
                "modes": [
                  {}
                ],
                "options": [
                  {}
                ],
                "required": false,
                "typeOptions": {},
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "key": "string",
            "label": "string"
          }
        ],
        "initial": null,
        "key": "string",
        "kind": "string",
        "label": "string",
        "loadOptions": {
          "baseUrlCredentialField": "https://flows.example",
          "baseUrlParameter": "https://flows.example",
          "credentialOptional": false,
          "credentialType": "string",
          "dependsOn": [
            "string"
          ],
          "endpoint": "string",
          "itemsPath": "string",
          "labelTemplate": "string",
          "method": "string",
          "name": "string",
          "source": "string",
          "valueField": "string"
        },
        "mapper": {
          "matchesLoosely": false,
          "matchingColumnsRequired": false,
          "modelDefinable": false,
          "schema": {
            "baseUrlCredentialField": "https://flows.example",
            "baseUrlParameter": "https://flows.example",
            "credentialOptional": false,
            "credentialType": "string",
            "dependsOn": [
              "string"
            ],
            "endpoint": "string",
            "itemsPath": "string",
            "labelTemplate": "string",
            "method": "string",
            "name": "string",
            "source": "string",
            "valueField": "string"
          },
          "supportsAutoMap": false,
          "valuesLabel": "string"
        },
        "modes": [
          {
            "hint": "string",
            "kind": "string",
            "label": "string",
            "loadOptions": {
              "baseUrlCredentialField": "https://flows.example",
              "baseUrlParameter": "https://flows.example",
              "credentialOptional": false,
              "credentialType": "string",
              "dependsOn": [
                "string"
              ],
              "endpoint": "string",
              "itemsPath": "string",
              "labelTemplate": "string",
              "method": "string",
              "name": "string",
              "source": "string",
              "valueField": "string"
            },
            "name": "string",
            "pattern": "string",
            "patternHint": "string",
            "placeholder": "string"
          }
        ],
        "options": [
          {
            "label": "string",
            "value": "string",
            "visibleWhen": [
              {
                "equals": null,
                "key": "string"
              }
            ]
          }
        ],
        "required": false,
        "typeOptions": {
          "editor": "code",
          "editorLanguage": "javaScript",
          "fieldNames": "one",
          "jsonValue": false,
          "maxValue": 0,
          "minValue": 0,
          "multipleValueButtonText": "string",
          "multipleValues": false,
          "numberPrecision": 0,
          "operations": [
            "string"
          ],
          "password": false,
          "repeatedNames": false,
          "rows": 0
        },
        "visibleWhen": [
          {
            "equals": null,
            "key": "string"
          }
        ]
      }
    ],
    "portsFromParameters": false,
    "sharedSettings": [
      {
        "assignments": [
          {
            "id": "string",
            "name": "string",
            "type": "string",
            "value": null
          }
        ],
        "default": null,
        "description": "string",
        "displayOptions": {
          "hide": [
            {
              "key": "string",
              "operator": "string",
              "values": []
            }
          ],
          "show": [
            {
              "key": "string",
              "operator": "string",
              "values": []
            }
          ],
          "showAny": [
            [
              {
                "key": "string",
                "operator": "string",
                "values": []
              }
            ]
          ]
        },
        "fields": [
          {
            "assignments": [
              {
                "id": "string",
                "name": "string",
                "type": "string",
                "value": null
              }
            ],
            "default": null,
            "description": "string",
            "displayOptions": {
              "hide": [
                {}
              ],
              "show": [
                {}
              ],
              "showAny": [
                [
                  {}
                ]
              ]
            },
            "fields": [
              {
                "assignments": [
                  {}
                ],
                "default": null,
                "description": "string",
                "displayOptions": {},
                "fields": [
                  {}
                ],
                "groups": [
                  {}
                ],
                "initial": null,
                "key": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "mapper": {},
                "modes": [
                  {}
                ],
                "options": [
                  {}
                ],
                "required": false,
                "typeOptions": {},
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "groups": [
              {
                "fields": [
                  {}
                ],
                "key": "string",
                "label": "string"
              }
            ],
            "initial": null,
            "key": "string",
            "kind": "string",
            "label": "string",
            "loadOptions": {
              "baseUrlCredentialField": "https://flows.example",
              "baseUrlParameter": "https://flows.example",
              "credentialOptional": false,
              "credentialType": "string",
              "dependsOn": [
                "string"
              ],
              "endpoint": "string",
              "itemsPath": "string",
              "labelTemplate": "string",
              "method": "string",
              "name": "string",
              "source": "string",
              "valueField": "string"
            },
            "mapper": {
              "matchesLoosely": false,
              "matchingColumnsRequired": false,
              "modelDefinable": false,
              "schema": {},
              "supportsAutoMap": false,
              "valuesLabel": "string"
            },
            "modes": [
              {
                "hint": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "name": "string",
                "pattern": "string",
                "patternHint": "string",
                "placeholder": "string"
              }
            ],
            "options": [
              {
                "label": "string",
                "value": "string",
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "required": false,
            "typeOptions": {
              "editor": "code",
              "editorLanguage": "javaScript",
              "fieldNames": "one",
              "jsonValue": false,
              "maxValue": 0,
              "minValue": 0,
              "multipleValueButtonText": "string",
              "multipleValues": false,
              "numberPrecision": 0,
              "operations": [
                "string"
              ],
              "password": false,
              "repeatedNames": false,
              "rows": 0
            },
            "visibleWhen": [
              {
                "equals": null,
                "key": "string"
              }
            ]
          }
        ],
        "groups": [
          {
            "fields": [
              {
                "assignments": [
                  {}
                ],
                "default": null,
                "description": "string",
                "displayOptions": {},
                "fields": [
                  {}
                ],
                "groups": [
                  {}
                ],
                "initial": null,
                "key": "string",
                "kind": "string",
                "label": "string",
                "loadOptions": {},
                "mapper": {},
                "modes": [
                  {}
                ],
                "options": [
                  {}
                ],
                "required": false,
                "typeOptions": {},
                "visibleWhen": [
                  {}
                ]
              }
            ],
            "key": "string",
            "label": "string"
          }
        ],
        "initial": null,
        "key": "string",
        "kind": "string",
        "label": "string",
        "loadOptions": {
          "baseUrlCredentialField": "https://flows.example",
          "baseUrlParameter": "https://flows.example",
          "credentialOptional": false,
          "credentialType": "string",
          "dependsOn": [
            "string"
          ],
          "endpoint": "string",
          "itemsPath": "string",
          "labelTemplate": "string",
          "method": "string",
          "name": "string",
          "source": "string",
          "valueField": "string"
        },
        "mapper": {
          "matchesLoosely": false,
          "matchingColumnsRequired": false,
          "modelDefinable": false,
          "schema": {
            "baseUrlCredentialField": "https://flows.example",
            "baseUrlParameter": "https://flows.example",
            "credentialOptional": false,
            "credentialType": "string",
            "dependsOn": [
              "string"
            ],
            "endpoint": "string",
            "itemsPath": "string",
            "labelTemplate": "string",
            "method": "string",
            "name": "string",
            "source": "string",
            "valueField": "string"
          },
          "supportsAutoMap": false,
          "valuesLabel": "string"
        },
        "modes": [
          {
            "hint": "string",
            "kind": "string",
            "label": "string",
            "loadOptions": {
              "baseUrlCredentialField": "https://flows.example",
              "baseUrlParameter": "https://flows.example",
              "credentialOptional": false,
              "credentialType": "string",
              "dependsOn": [
                "string"
              ],
              "endpoint": "string",
              "itemsPath": "string",
              "labelTemplate": "string",
              "method": "string",
              "name": "string",
              "source": "string",
              "valueField": "string"
            },
            "name": "string",
            "pattern": "string",
            "patternHint": "string",
            "placeholder": "string"
          }
        ],
        "options": [
          {
            "label": "string",
            "value": "string",
            "visibleWhen": [
              {
                "equals": null,
                "key": "string"
              }
            ]
          }
        ],
        "required": false,
        "typeOptions": {
          "editor": "code",
          "editorLanguage": "javaScript",
          "fieldNames": "one",
          "jsonValue": false,
          "maxValue": 0,
          "minValue": 0,
          "multipleValueButtonText": "string",
          "multipleValues": false,
          "numberPrecision": 0,
          "operations": [
            "string"
          ],
          "password": false,
          "repeatedNames": false,
          "rows": 0
        },
        "visibleWhen": [
          {
            "equals": null,
            "key": "string"
          }
        ]
      }
    ],
    "source": "string",
    "subtitle": "string",
    "trial": false,
    "type": "string",
    "unavailable": "string",
    "version": 1,
    "webhook": {
      "method": "string",
      "methodParameter": "string",
      "name": "string",
      "pathParameter": "string",
      "staticPath": "string"
    }
  }
]
```

Can be missing: `codex`, `credentialTypeParameter`, `credentials`, `description`, `documentationUrl`, `eventCatalogue`, `hostEvents`, `icon`, `iconColor`, `loopEntry`, `portsFromParameters`, `subtitle`, `trial`, `unavailable`, `webhook`.

| Field | Description |
| --- | --- |
| `trial` | The node is an experiment: what it does may still change, and it runs only where the server's operator switched it on. |
| `version` | Node type version. A decimal such as 1, 4.2, or a YYYYMM value such as 202502. Omit it to use the registered default. |

**Embed sessions** need `workflow:read`. It answers with the nodes of the session’s own tenant.

## Serve a node's icon

`GET /api/v1/node-types/{type}/icon` (`get-node-icon`)

Returns the artwork a node ships. Only a registered node type that declares a served icon answers; everything else is 404. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.

```sh
curl "$KILASFLOW_HOST/api/v1/node-types/{type}/icon" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `type` | path | string, required |  |
| `version` | query | string | Node type version. Omit for the registered default. |
| `theme` | query | string | Which variant to serve. A node shipping one variant serves it for both. One of `light` or `dark`. |

**Answers** `200` with `application/json`.

**Embed sessions** need `workflow:read`. It answers with the nodes of the session’s own tenant.

## Load a property's selectable values

`POST /api/v1/node-types/{type}/load-options` (`load-node-property-options`)

Resolves the options for a property whose valid values live on the customer's own service. The loader is taken from the registered definition, never from the request. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/node-types/{type}/load-options" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"property":"string"}'
```

| Parameter | In | Type |
| --- | --- | --- |
| `type` | path | string, required |

| Body field | Type | Description |
| --- | --- | --- |
| `credentialId` | string |  |
| `mode` | string | For a resource locator, the mode whose list to load. |
| `parameters` | object |  |
| `property` | string, required | The property whose options to load, by its key. A property inside a collection or a fixed collection's group is accepted by its own key; a top-level property of the same key wins, and among nested ones the first declared does. |
| `version` | string | Node type version. Omit for the registered default. |
| `workflowId` | string |  |

**Answers** `200`:

```json
{
  "options": [
    {
      "label": "string",
      "value": "string"
    }
  ],
  "reason": "string"
}
```

Can be missing: `reason`.

| Field | Description |
| --- | --- |
| `reason` | Why the list is empty, when it is empty for a reason the user can act on. |

**Embed sessions** need `workflow:read`. It works only for the session’s own workflow.

## Load a resource mapper's columns

`POST /api/v1/node-types/{type}/load-schema` (`load-node-property-schema`)

Resolves the column list a resource mapper maps onto, with each column's type, required flag and match eligibility.

A sibling of load-options rather than a widening of it: an option is {label, value} and a column is not. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/node-types/{type}/load-schema" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"property":"string"}'
```

| Parameter | In | Type |
| --- | --- | --- |
| `type` | path | string, required |

| Body field | Type | Description |
| --- | --- | --- |
| `credentialId` | string |  |
| `mode` | string | For a resource locator, the mode whose list to load. |
| `parameters` | object |  |
| `property` | string, required | The property whose options to load, by its key. A property inside a collection or a fixed collection's group is accepted by its own key; a top-level property of the same key wins, and among nested ones the first declared does. |
| `version` | string | Node type version. Omit for the registered default. |
| `workflowId` | string |  |

**Answers** `200`:

```json
{
  "fields": [
    {
      "canBeUsedToMatch": false,
      "defaultMatch": false,
      "displayName": "string",
      "id": "string",
      "options": [
        {
          "label": "string",
          "value": "string",
          "visibleWhen": [
            {
              "equals": null,
              "key": "string"
            }
          ]
        }
      ],
      "readOnly": false,
      "required": false,
      "type": "string"
    }
  ],
  "reason": "string"
}
```

Can be missing: `reason`.

| Field | Description |
| --- | --- |
| `reason` | Why the list is empty, when it is empty for a reason the user can act on. |

**Embed sessions** need `workflow:read`. It answers with the nodes of the session’s own tenant.

## Describe the expression grammar

`GET /api/v1/expression-grammar` (`get-expression-grammar`)

Returns the roots and functions an expression may use, so the editor validates against the server rather than a copy that drifts from it.

```sh
curl "$KILASFLOW_HOST/api/v1/expression-grammar" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "functions": [
    "string"
  ],
  "roots": [
    "string"
  ]
}
```

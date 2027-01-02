---
id: BUG-9296bf
title: the HTTP Request Tool and Workflow Tool evaluate model-supplied $fromAI text as expressions
status: done
priority: high
labels:
    - security
    - ai
    - ai-tools
parent: EPIC-8rbys7
created: "2026-09-23T07:35:21Z"
updated: "2026-09-25T12:58:11Z"
---

# Description

Found by the 2026-09-23 stabilisation sprint review.

`ai.SubstituteFromAI` splices the model's `$fromAI` argument value into the parameter text at the marker it occupies, and the result is then evaluated as an expression. This is safe when the model's value only ever lands as data, but the HTTP Request Tool and the Workflow Tool hand the spliced result to the expression evaluator, so a model-supplied value can itself become expression syntax:

- a verbatim marker for a string-typed call
- template text around a call
- a call spliced into code, e.g. `.toUpperCase()`
- literals whose `}}` confuse segmenting

The model's value is reachable content: `$env` (through the operator's allowlist), an upstream node's output, or `$execution.resumeUrl`/`approvalUrl`. An agent that echoes attacker-controlled text into a `$fromAI` argument can therefore inject expression syntax that the HTTP Request Tool or Workflow Tool then evaluates.

The Data table Tool already avoids this class of bug: `expression.Context.FromAIArguments` evaluates `$fromAI` arguments as data rather than splicing them into expression text (nodes/datastore.go, internal/expression/roots.go `fromAIArgument`).

# Steps to Reproduce

1. Give an agent an HTTP Request Tool or Workflow Tool parameter built from `$fromAI(...)`.
2. Have the model (or a probe standing in for one) supply a value shaped as one of the four cases above.
3. Observe the value evaluated as an expression rather than treated as literal text.

# Expected

`$fromAI` arguments passed to the HTTP Request Tool and the Workflow Tool are evaluated as data, the same way the Data table Tool already does it via `FromAIArguments` — never spliced into text that is then evaluated as an expression.

# Actual

Both tools splice the model's value via `ai.SubstituteFromAI` and evaluate the result, so a model-supplied value can inject expression syntax.

# Acceptance Criteria
- [x] The HTTP Request Tool evaluates `$fromAI` arguments via `FromAIArguments` (as data) rather than by splicing and evaluating
- [x] The Workflow Tool does the same
- [x] Probes from the sprint covering the four shapes above (verbatim marker, template text around a call, a call spliced into code, literals whose `}}` confuse segmenting) are refused or stored as literal text, not evaluated

## Fix (2026-09-25)

The HTTP Request Tool, the Workflow Tool and — found on the way, same hole — the Calculator Tool now resolve their parameters with `expression.Context.FromAIArguments`, the Data table Tool's data path, through a shared `nodes/tool_fromai.go` (`fillToolFromAI`: one value per declared key, typed defaults, a required key refused by name, any model value that is or contains an expression marker refused, plain strings filled and re-checked). `ai.SubstituteFromAI` no longer rewrites expression markers at all; the template-splicing code is deleted so no caller can bring the hole back. The evaluator accepts n8n's `$fromai`/`$fromAi` spellings, which the old splicing had hidden. Tests: `nodes/ai_fromai_data_test.go` drives each tool through the agent loop with the ticket's four injection shapes (all failed first with the value evaluated) and the legitimate typed/default/template cases; `internal/ai` and `internal/expression` tests updated. Docs: concepts/expressions.md, reference/expression-grammar.md. Reviewed: clean (MCP and vector-store tools never reach the evaluator; no double evaluation downstream).

# Related Files

internal/ai/fromai.go `SubstituteFromAI` (~line 359) and `substituteFromAITemplate`/`renderFromAISegments` (~line 422 onward) — the splice-then-evaluate path
internal/expression/roots.go `fromAIArgument` (~line 299) and `Context.FromAIArguments` — the data-only path the Data table Tool already uses
nodes/datastore.go — the Data table Tool's use of `FromAIArguments`, as the model to follow

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `1c605e06` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `5d72a5b2` — merge: tool parameters read $fromAI arguments as data, never as expression source (BUG-9296bf)
  - `0cfddd40` — BUG-9296bf: the HTTP Request, Workflow and Calculator tools read the model's $fromAI arguments as data, never as expression source
  - `b5ced6d4` — chore(pine): BUG-9296bf, BUG-x2sxzt and BUG-jx2g0k move to doing
  - `988e2488` — chore(pine): the follow-ups the stabilise sprint found

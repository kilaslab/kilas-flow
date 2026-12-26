---
id: BUG-k4w8dz
title: What a new user and an AI agent meet first
status: done
priority: medium
labels:
    - cli
    - mcp
    - docs
created: "2026-12-26T14:00:00Z"
updated: "2026-12-26T15:00:00Z"
---

# Description

Found by going through the start, the CLI and the MCP tools as a new user and as an agent would. Answers left out what the caller needed, advice named tools that are not there, and settings were wrong without a word.

# Acceptance Criteria
- [x] An agent sees the rows that a Data table step put out: `TestTheRowsOfADataTableStepAreShown`
- [x] The answer of a tool made from a workflow arrives whole: `TestAToolsAnswerIsWhole`, `TestAnAnswerCutTwiceCountsFromTheWhole`, `TestAnAnswerNestedTooDeepToCutIsLeftOut`
- [x] The advice after a failed call names only tools of the agent's own set: `TestTheAdviceToAgentsNamesTheirTools`
- [x] A resource locator's list loads when the request names no mode, and a wrong mode is answered with the right ones: `TestALocatorLoadsTheListOfTheModeThatAsked`
- [x] An MCP client that knows only revision 2024-11-05 can connect: `TestNegotiateEchoesASupportedVersionAndFallsBackToTheNewest`
- [x] The bootstrap settings make no owner that the setup page would refuse: `TestBootstrapSettingsAreHeldToTheSetupPagesRules`
- [x] `execution.max_concurrent` below 1 is refused by its name where the process runs workflows: `TestAProcessThatRunsWorkflowsNeedsAPlaceForThem`
- [x] An unknown `log.level` is said in the log: `TestALogLevelThatIsNoneIsSaid`
- [x] A server started with another encryption key says so at boot: `TestAnotherEncryptionKeyIsSaidAtBoot`
- [x] `kilasflow --help` names `kilasflow help`: `TestTheServersHelpNamesTheCommandsHelp`
- [x] `api --query` with a parameter the operation does not have is said: `TestAPINamesAQueryParameterTheOperationDoesNotHave`
- [x] A refused address, duration, document or port says what to write: `TestARefusedValueSaysWhatToWrite`, `TestMCPServeOnAPortInUseSaysToPassAnother`

# Notes

- The server still starts with another encryption key and with a bootstrap account it does not create, as it did with an empty password: refusing to start would lock out a person who lost the key.
- Left as it is: a request to `/api` over 1 MiB is refused, an import with much pinned data included. Raising it needs a look at the memory of small servers.

# Related Files
internal/cli/mcp_agent.go, internal/cli/mcp_agent_words.go, internal/cli/mcp_wording.go, internal/cli/next.go, internal/cli/flags.go, internal/cli/verbs_api.go, internal/api/handlers/nodes.go, internal/mcp/server.go, internal/config/config.go, internal/repository/reseal.go, cmd/kilasflow/owner.go, cmd/kilasflow/main.go

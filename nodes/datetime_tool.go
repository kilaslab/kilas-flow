package nodes

// The Date & Time tool is the Date & Time node offered to an AI Agent
// (tool_form.go has the table row; there is no tool-specific executor). What
// it computes, its operation, is the author's. The model fills the rest: the
// date to work on, an amount and its unit, a format, a zone. None of those
// reaches anything outside the server, so the form has no rule of its own
// beyond the generic one.
//
// As a step the node writes its answer onto the item it was given. As a tool
// that item is the agent's input, which the model already has, so the call
// answers with the result alone, under its output field, which is also what
// n8n's tool gives the model.

// DateTimeToolNodeType is the Date & Time node as an AI Agent's tool.
const DateTimeToolNodeType = "kilasflow.dateTimeTool"

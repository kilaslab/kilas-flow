package cli

import (
	"regexp"
	"strings"
)

// What a verb says is written for a terminal: "pass --file <path>", "run
// `kilasflow workflow list`". A model calling a tool has neither flags nor a
// shell, and one told to pass --yes looks for a property that does not exist.
// So the same sentences are reworded here for a tool caller, in the listing
// and in the failures, rather than written a second time beside each other.

// mcpConfirmNext is what a tool call refused for want of consent is told.
const mcpConfirmNext = "pass confirm: true only on an explicit instruction from the user"

// mcpNextActions stand in for nextActions where the advice itself, not only
// its spelling, is a shell's.
var mcpNextActions = map[string]string{
	confirmationCode: mcpConfirmNext,
	"usage":          "the tool's input schema lists its arguments",
	"bad_request":    "fix what the message names and call the tool again; its input schema lists the arguments",
	"unauthenticated": "every call uses the credential this MCP server was started with, so ask the person who runs it to set a valid " +
		envTokenVar + " and start it again",
	"timeout": "call it again, or ask the person who runs this MCP server to start it with a longer --timeout",
}

// mcpPhrases are the asides that say how a shell hands content over. Standard
// input is the protocol's own here, and a document goes inline.
var mcpPhrases = strings.NewReplacer(
	"--file <path>, or --file - to read it from stdin", mcpDocumentProperty+" with the document itself",
	"--file <path>, or --file - to read them from stdin", mcpDocumentProperty+" with the rows themselves",
	"--file <path> (or - for stdin), or --dir <directory>", mcpDocumentProperty+" with the document itself",
	", @<file>, or - to read stdin", " or @<file>",
	", @<file>, or - for stdin", " or @<file>",
	"@<file> reads it from a file, - from stdin", "@<file> reads it from a file",
	", or - for stdin", "",
	" (or - for stdin)", "",
	", and json for stdin", ", and json for an inline "+mcpDocumentProperty,
)

var (
	// mcpCommand is a command line a sentence quotes.
	mcpCommand = regexp.MustCompile("`kilasflow ([^`]*)`")
	// mcpFlagName is a flag, with the placeholder that says what it takes.
	mcpFlagName = regexp.MustCompile(`--([a-z][a-z-]*)( <[^>]+>)?`)
)

// mcpWording rewords one of the CLI's own sentences for a caller of verb's
// tool: a flag is the property it became, and a quoted command is the tool that
// runs it. A flag the tool does not have, such as the server's own --timeout,
// and a command that is no tool, which a person runs in a terminal, stay as
// they are.
func mcpWording(text string, flags []mcpFlag) string {
	text = mcpPhrases.Replace(text)
	text = mcpCommand.ReplaceAllStringFunc(text, func(quoted string) string {
		if tool := mcpToolFromCommand(mcpCommand.FindStringSubmatch(quoted)[1]); tool != "" {
			return tool
		}

		return quoted
	})

	// What is left between backticks is a command for a terminal.
	parts := strings.Split(text, "`")
	for index := 0; index < len(parts); index += 2 {
		parts[index] = mcpFlagName.ReplaceAllStringFunc(parts[index], func(written string) string {
			name := mcpFlagName.FindStringSubmatch(written)[1]
			if name == "yes" {
				return mcpConfirmProperty + ": true"
			}
			for _, flag := range flags {
				if flag.name != name {
					continue
				}
				if flag.kind == mcpFlagBool {
					return flag.property + ": true"
				}

				return flag.property
			}

			return written
		})
	}

	return strings.Join(parts, "`")
}

// mcpToolFromCommand names the tool a quoted command line runs, and the
// properties its flags became. It is "" for a verb that is no tool.
func mcpToolFromCommand(command string) string {
	words := strings.Fields(command)
	verbs := registry()
	for size := len(words); size > 0; size-- {
		verb, known := lookupVerb(verbs, strings.Join(words[:size], " "))
		if !known {
			continue
		}
		if _, withheld := mcpWithheldVerbs[verb.Path]; withheld || mcpServerModes[verb.Path] {
			return ""
		}
		tool := "the " + mcpToolName(verb.Path) + " tool"
		var given []string
		for _, word := range words[size:] {
			name, isFlag := strings.CutPrefix(word, "--")
			if name == "help" {
				return "the input schema of " + tool
			}
			if isFlag && !globalFlagNames()[name] {
				given = append(given, mcpProperty(name))
			}
		}
		if len(given) > 0 {
			tool += " with " + strings.Join(given, " and ")
		}

		return tool
	}

	return ""
}

// mcpVerbFlags are the flags of the verb a call ran, for mcpWording. A verb
// whose flags cannot be read has none to reword: the catalogue refused it when
// the server started.
func mcpVerbFlags(verb Verb) []mcpFlag {
	flags, err := mcpFlagsFor(verb, globalFlagNames())
	if err != nil {
		return nil
	}

	return flags
}

// mcpFailureMessage is messageWithNext for a tool caller. What the server or a
// run said is passed on as it was written; only the CLI's own words change.
func mcpFailureMessage(failure *ExitError, verb Verb) string {
	flags := mcpVerbFlags(verb)
	reworded := *failure
	if failure.Status == 0 && len(failure.Execution) == 0 {
		reworded.Message = mcpWording(failure.Message, flags)
	}

	next := nextAction(failure, verb)
	if instead, found := mcpNextActions[failure.ErrCode]; found &&
		next == strings.ReplaceAll(nextActions[failure.ErrCode], "{verb}", verb.Path) {
		next = instead
	}
	reworded.Next = mcpWording(next, flags)

	return messageWithNext(&reworded, verb)
}

package cli

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/skills"
)

// skillsUsedNames splits --skills-used into names, forgiving the spaces and
// empty entries a caller composing the flag by hand will leave.
func skillsUsedNames(flags *GlobalFlags) []string {
	if flags == nil {
		return nil
	}

	var names []string
	for _, name := range strings.Split(flags.SkillsUsed, ",") {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}

	return names
}

// warnUnknownSkills warns about a --skills-used name this binary's bundle does
// not ship.
//
// It warns rather than refuses. The names are a report, and the write they
// describe is the caller's real intent: refusing it over a misspelt skill
// would lose the work to keep the record tidy. They are also recorded as given,
// because a skill from a newer bundle, or one a team ships beside this one, is
// a true report this binary simply cannot confirm. What the warning prevents is
// the silent case — a made-up name kept on the revision as if it were evidence
// that a real skill was read — by telling the caller while it can still fix it.
func warnUnknownSkills(ctx *Context) {
	names := skillsUsedNames(ctx.Flags)
	if len(names) == 0 {
		return
	}

	bundle, err := skills.LoadBundle()
	if err != nil {
		// The bundle is embedded and gated by tests, so this is a broken
		// build; the write still goes ahead, and the caller hears why nothing
		// was checked.
		ctx.warn("%s was not checked: the skills bundle could not be read: %v", ownWords("--"+skillsUsedFlag), err)

		return
	}

	known := make(map[string]bool, len(bundle))
	for _, skill := range bundle {
		known[skill.Name] = true
	}

	var unknown []string
	for _, name := range names {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return
	}

	noun := "a skill"
	if len(unknown) > 1 {
		noun = "skills"
	}
	ctx.warn("%s names %s this binary's bundle does not ship (%s); recorded as given — `kilasflow skills list` prints the names it does",
		ownWords("--"+skillsUsedFlag), noun, strings.Join(unknown, ", "))
}

// warn records a warning and writes it to stderr at once, so a person sees it
// before a slow command finishes and an envelope reader finds it in
// meta.warnings.
func (ctx *Context) warn(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if ctx.Env.overMCP {
		message = phrase{format, args}.reworded(mcpVerbFlags(ctx.Verb))
	}
	ctx.Warnings = append(ctx.Warnings, message)
	fmt.Fprintf(stderr(ctx.Env), "kilasflow: warning: %s\n", message)
}

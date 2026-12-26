package cli

import (
	"errors"
	"flag"
	"io"
	"strings"
	"time"
)

// defaultTimeout bounds one command end to end. A CLI that an agent drives must
// never hang: a live execution's stream, a stuck server and a half-open socket
// all have to end in an exit code the caller can act on.
const defaultTimeout = 30 * time.Second

// GlobalFlags are the flags every verb accepts.
//
// Ownership of URL, token and configuration precedence belongs to a later
// stage of the ticket; this stage parses and stores them, resolving only the
// flag and the two environment variables.
type GlobalFlags struct {
	JSON      bool
	Quiet     bool
	Verbose   bool
	Yes       bool
	URL       string
	Token     string
	TokenFile string
	Config    string
	Timeout   time.Duration
	// SkillsUsed names the skills an agent consulted to make this call. It is
	// registered only on a verb that writes to the server and sent on mutating
	// requests only; see registerSkillsUsedFlag and Client.SkillsUsed.
	SkillsUsed string

	// provided records which flags the caller actually set, so an explicitly
	// empty --url can mean "talk to nothing" rather than "use the default".
	provided map[string]bool
}

// duration is a time.Duration flag that says what it takes when it is refused.
// The standard one answers `--timeout 5` with "parse error".
type duration time.Duration

// durationFlag registers a flag that holds a duration.
func durationFlag(fs *flag.FlagSet, into *time.Duration, name string, preset time.Duration, usage string) {
	*into = preset
	fs.Var((*duration)(into), name, usage+" (a `duration`, such as 30s or 5m)")
}

func (d *duration) String() string { return time.Duration(*d).String() }

func (d *duration) Get() any { return time.Duration(*d) }

func (d *duration) Set(text string) error {
	value, err := time.ParseDuration(text)
	if err != nil {
		return errors.New("write a duration with its unit, such as 30s or 2m")
	}
	*d = duration(value)
	return nil
}

// wasProvided reports whether the caller set the named flag.
func (f *GlobalFlags) wasProvided(name string) bool { return f.provided[name] }

// registerGlobalFlags attaches every global flag to a verb's FlagSet.
func registerGlobalFlags(fs *flag.FlagSet) *GlobalFlags {
	flags := &GlobalFlags{}

	fs.BoolVar(&flags.JSON, "json", false, "print one JSON envelope on stdout, whatever stdout is")
	fs.BoolVar(&flags.Quiet, "quiet", false, "print only the primary identifier, for shell pipelines")
	fs.BoolVar(&flags.Verbose, "verbose", false, "log requests to stderr with credentials redacted")
	fs.BoolVar(&flags.Yes, "yes", false, "confirm a guarded verb; only ever passed on an explicit human instruction")
	fs.StringVar(&flags.URL, "url", "", "base URL of the server, e.g. http://127.0.0.1:8080")
	fs.StringVar(&flags.Token, "token", "", "API token to send; prefer the environment to keep it out of a process listing")
	fs.StringVar(&flags.TokenFile, "token-file", "", "file holding the API token")
	fs.StringVar(&flags.Config, "config", "", "path to the CLI configuration file")
	durationFlag(fs, &flags.Timeout, "timeout", defaultTimeout, "deadline for one command")

	return flags
}

// skillsUsedFlag is the flag's name, spelled once: the registration, the
// unknown-name warning and the MCP adapter all refer to it.
const skillsUsedFlag = "skills-used"

// registerSkillsUsedFlag attaches --skills-used.
//
// It is not a global flag. It says which skills informed a write, and the
// server records it where the write leaves a trace — the revision it saves, the
// publish event it appends, the credential's audit trail — so on a read there
// is nowhere for it to go. Accepting it there anyway told an agent its report
// was kept when it was dropped; a read now refuses it as the unknown flag it
// is, and `--help` lists it only where it does something.
func registerSkillsUsedFlag(fs *flag.FlagSet, flags *GlobalFlags) {
	fs.StringVar(&flags.SkillsUsed, skillsUsedFlag, "",
		"comma-separated skills an agent consulted to make this write, recorded on the revision, publish event or audit entry it leaves")
}

// registerVerbFlags attaches everything one verb's invocation parses: the
// global flags, --skills-used when the verb writes to the server, and the
// verb's own flags. It is the single place the shape of a verb's command line
// is assembled, so the CLI, its --help and the MCP adapter's schema read the
// same set.
func registerVerbFlags(fs *flag.FlagSet, verb Verb) (*GlobalFlags, any) {
	flags := registerGlobalFlags(fs)
	if effectOf(verb).serverWrite {
		registerSkillsUsedFlag(fs, flags)
	}

	var verbFlags any
	if verb.Flags != nil {
		verbFlags = verb.Flags(fs)
	}

	return flags, verbFlags
}

// verbFlagNames is the set of flags a verb registers itself, without the
// global ones.
func verbFlagNames(verb Verb) map[string]bool {
	names := map[string]bool{}
	if verb.Flags == nil {
		return names
	}

	set := flag.NewFlagSet(verb.Path, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	verb.Flags(set)
	set.VisitAll(func(registered *flag.Flag) { names[registered.Name] = true })

	return names
}

// refuseBlankFlags refuses a flag of verb.NotBlank that was given an empty value.
func refuseBlankFlags(fs *flag.FlagSet, verb Verb, flags *GlobalFlags) error {
	for _, name := range verb.NotBlank {
		if registered := fs.Lookup(name); registered != nil && flags.wasProvided(name) &&
			strings.TrimSpace(registered.Value.String()) == "" {
			return usageError("%s was given but is empty: give it a value, or leave it out", ownWords("--"+name))
		}
	}

	return nil
}

// parseFlags parses the arguments after the verb words and returns the
// positional ones.
//
// Go's flag package stops at the first non-flag token, which would leave
// `workflow get wf_1 --json` unparsed. Parsing repeatedly and keeping each
// non-flag token as a positional keeps the rule simple for a caller: the verb
// words come first, flags may appear anywhere after them, and `--` ends flag
// parsing. It also records which flags were set, which the URL precedence
// rules need in order to tell "not passed" from "passed empty".
func parseFlags(fs *flag.FlagSet, flags *GlobalFlags, args []string) ([]string, error) {
	provided := make(map[string]bool, 4)
	positional := make([]string, 0, len(args))

	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return nil, err
		}
		fs.Visit(func(visited *flag.Flag) { provided[visited.Name] = true })

		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		rest = rest[1:]
	}

	flags.provided = provided

	return positional, nil
}

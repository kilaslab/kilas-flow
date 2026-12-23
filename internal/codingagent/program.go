package codingagent

import (
	"errors"
	"io"
	"strings"
	"time"
)

// Program is one program to run to its end, for the Execute Command node, which
// shares this package's supervisor and confinement with the agents and nothing
// else.
type Program struct {
	Path  string
	Args  []string
	Env   []string
	Dir   string
	Stdin string
	// Folders confines the program: it may write below these and reach nothing
	// but them and the system's own programs and libraries, with no network at
	// all. Nil runs it with this process's own reach.
	Folders []string
	// ReadPaths may also be read by a confined program.
	ReadPaths []string

	// MaxOutput is how much of each stream is kept. Printing more to standard
	// output ends the program.
	MaxOutput int64
	// MaxMemory and MaxProcesses hold for the program and all it started
	// together. Zero is no limit.
	MaxMemory    int64
	MaxProcesses int
	// Beside is how many confined programs may run at once, this one included, and
	// as many again that are not.
	Beside int
}

// ProgramLimit is a limit that ended a program.
type ProgramLimit string

const (
	LimitOutput    ProgramLimit = "output"
	LimitMemory    ProgramLimit = "memory"
	LimitProcesses ProgramLimit = "processes"
	LimitThreads   ProgramLimit = "threads"
)

// ProgramEnd is how a program ended.
type ProgramEnd struct {
	Code   int
	Signal string
	// Stdout is the start of the standard output, Stderr the end of the other.
	Stdout, Stderr string
	StderrCut      bool
	// Limit is set where one ended it.
	Limit ProgramLimit
}

// maxProgramInput bounds what is handed over: arguments, environment and stdin
// travel in one message, whose text encoding can double it.
const maxProgramInput = 2 << 20

// threadsEach is how many threads a program may have for each process it may have,
// and fewestThreads how many at least: FFmpeg takes a few for every processor.
const threadsEach, fewestThreads = 4, 256

// watchEvery is how often a program's memory and processes are looked at.
const watchEvery = 200 * time.Millisecond

// ProgramConfinement says why a program cannot be confined here, or nil. A
// program somebody else's customer wrote needs every layer: its files, the whole
// network, and other processes, which share this process's user.
func ProgramConfinement() error { return programConfinement() }

// aboutProgram words the supervisor's reasons, which speak of an agent, for a
// program that is none.
var aboutProgram = strings.NewReplacer("an agent", "a command", "the agent", "the command").Replace

// readEnd reads a stream to its end and keeps the last limit bytes.
func readEnd(stream io.Reader, limit int64) (string, bool) {
	var kept []byte
	cut := false
	buffer := make([]byte, 32<<10)
	for {
		read, err := stream.Read(buffer)
		kept = append(kept, buffer[:read]...)
		if int64(len(kept)) > 2*limit {
			kept, cut = append(kept[:0], kept[int64(len(kept))-limit:]...), true
		}
		if err != nil {
			break
		}
	}
	if int64(len(kept)) > limit {
		kept, cut = kept[int64(len(kept))-limit:], true
	}
	return string(kept), cut
}

// RemoveTree deletes a folder a confined program may have closed to the user it
// ran as, after the program ended.
func RemoveTree(root string) error { return removeTree(root) }

// errNoPlaces is why a program did not start that may start a moment later.
var errNoPlaces = errors.New("too many processes run beside KilasFlow for one more command; try again when some have ended, or raise the limit of its container or service (pids_limit, TasksMax) or the memory of the machine")

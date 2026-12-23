//go:build unix

package codingagent

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// placesWait is how long a program waits for others to end where they took all
// places. One that starts too many is ended much faster than that.
const placesWait = 2 * time.Second

// RunProgram runs a program under a supervisor and returns once it and everything
// it started have ended. The end of ctx ends them. It fails when the program did
// not start.
func RunProgram(ctx context.Context, program Program) (ProgramEnd, error) {
	for began := time.Now(); ; {
		result, err := runProgram(ctx, program)
		if err == nil || !strings.Contains(err.Error(), errNoPlaces.Error()) || time.Since(began) > placesWait {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, err
		case <-time.After(watchEvery / 2):
		}
	}
}

func runProgram(ctx context.Context, program Program) (ProgramEnd, error) {
	size := len(program.Stdin)
	for _, text := range append(append([]string{program.Path, program.Dir}, program.Args...), program.Env...) {
		if strings.ContainsRune(text, 0) {
			return ProgramEnd{}, errors.New("an argument or a variable holds a NUL character")
		}
		size += len(text)
	}
	if size > maxProgramInput {
		return ProgramEnd{}, errors.New("the arguments, variables and standard input are larger than 2 MiB together; put the data in a file")
	}
	run := command{Path: program.Path, Args: program.Args, Env: program.Env, Dir: program.Dir, Stdin: program.Stdin,
		Program: true}
	most := max(threadsEach*program.MaxProcesses, fewestThreads)
	each := most
	if program.Folders != nil {
		if err := ProgramConfinement(); err != nil {
			return ProgramEnd{}, err
		}
		var err error
		if each, most, err = programShare(program.MaxProcesses, program.Beside); err != nil {
			return ProgramEnd{}, err
		}
		run.Domain = &domain{Read: program.ReadPaths, Write: program.Folders, CountedMemory: true}
		run.Isolate = isolates()
	}
	if program.MaxProcesses > 0 {
		run.Threads, run.Beside = each, program.Beside
		run.Apart = ProgramConfinement() == nil && isolates()
	}
	if err := ctx.Err(); err != nil {
		return ProgramEnd{}, err
	}
	child, err := start(run)
	if err != nil {
		return ProgramEnd{}, errors.New(aboutProgram(err.Error()))
	}
	defer context.AfterFunc(ctx, child.Stop)()

	var limit atomic.Value
	exceed := func(which ProgramLimit) {
		if limit.CompareAndSwap(nil, which) {
			child.Stop()
		}
	}
	var result ProgramEnd
	var streams sync.WaitGroup
	streams.Add(2)
	go func() {
		defer streams.Done()
		kept, _ := io.ReadAll(io.LimitReader(child.Stdout, program.MaxOutput+1))
		if int64(len(kept)) > program.MaxOutput {
			exceed(LimitOutput)
			kept = kept[:program.MaxOutput]
		}
		_, _ = io.Copy(io.Discard, child.Stdout)
		result.Stdout = string(kept)
	}()
	go func() {
		defer streams.Done()
		result.Stderr, result.StderrCut = readEnd(child.Stderr, program.MaxOutput)
	}()
	watched := make(chan struct{})
	go func() {
		ticker := time.NewTicker(watchEvery)
		defer ticker.Stop()
		for {
			select {
			case <-watched:
				return
			case <-ticker.C:
			}
			memory, processes, threads, known := treeUse(child.cmd.Process.Pid)
			switch {
			case !known:
				return
			case program.MaxMemory > 0 && memory > program.MaxMemory:
				exceed(LimitMemory)
			case program.MaxProcesses > 0 && processes > program.MaxProcesses:
				exceed(LimitProcesses)
			case program.Folders != nil && (threads > most || threads > each && placesShort(program.Beside)):
				exceed(LimitThreads)
			}
		}
	}()
	streams.Wait()
	ended, err := child.Wait()
	close(watched)
	if which, stopped := limit.Load().(ProgramLimit); stopped {
		result.Limit = which
	}
	if err != nil {
		return result, errors.New(aboutProgram(err.Error()))
	}
	if ended.Failure != "" {
		return result, errors.New(aboutProgram(ended.Failure))
	}
	result.Code, result.Signal = ended.Code, ended.Signal
	return result, nil
}

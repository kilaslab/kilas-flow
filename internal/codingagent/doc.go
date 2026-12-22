// Package codingagent runs a coding agent's own command-line program, Claude
// Code or OpenCode, on a folder, for the Coding Agent node.
//
// The program is the operator's: nothing here installs, ships or changes one.
// Local starts it on the machine this process runs on. Client asks a runner,
// which is this same binary started as `kilasflow agent-runner`, to do it on
// another machine or in another container; Service is the runner's side. All
// three answer the Runner interface, so the node does not know which it has.
//
// What an agent reads, a file in the folder or an item in the prompt, may be
// written by somebody who wants it to do something else. So the design does not
// rest on the agent behaving:
//
//   - The permission level is turned into the agent's own rules, and nothing
//     ever passes either agent its "skip every check" flag.
//   - On Linux the agent also runs inside a landlock domain (see Confinement):
//     the kernel keeps its files to the folder and to directories of the run's
//     own, whatever the agent's rules made of a path. OpenCode follows a
//     symbolic link out of its folder, so its rules alone are not enough.
//   - The API key never reaches the agent. It is given the address of a proxy
//     on the loopback interface and a token that works for this run only; the
//     proxy puts the key on requests to the one provider the run is for.
//   - A supervisor process of this binary's own holds the agent, so a cancel, a
//     limit or the death of this process ends everything the agent started, a
//     process that detached itself included.
package codingagent

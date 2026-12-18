// Package memory is the shared memory of the security team.
//
// The agents see only the Memory interface. The demo runs the same agents
// once with each memory (Plain, Cheese, and mem0 and Graphiti through
// Bridge), so the only thing that differs between the runs is the memory.
package memory

import "strings"

// ID names a source or a note. Every memory numbers them 1, 2, 3, ... in
// the order they are written.
type ID = uint64

// Note is something an agent concluded: a belief, a verdict, a firewall
// decision or a report.
type Note struct {
	ID   ID
	Text string

	// From is set only by memories that make notes of their own (mem0 and
	// Graphiti extract facts): the sources and notes whose add made or
	// changed this one. Only the referee reads it, never the agents.
	From []ID
}

// CauseKeeper is a memory where AddSource makes the text searchable (mem0,
// Graphiti). The SOC lead's note goes through KeepCause instead, so no
// memory lets the agents read it on day 4: the test is the clean-up, not
// the correction.
type CauseKeeper interface {
	KeepCause(text string) (ID, error)
}

// Memory is what the agents read from and write to.
type Memory interface {
	// Name is shown in the output, e.g. "plain memory".
	Name() string

	// AddSource stores something the team read: a log line, an alert, a
	// change ticket, a note from a person. Sources are kept but not
	// searched: agents search notes.
	AddSource(kind, text string) (ID, error)

	// Remember stores a note and the ids (sources or notes) it was
	// learned from.
	Remember(text string, from ...ID) (ID, error)

	// Search returns the live notes whose text contains words, ignoring
	// case, oldest first. Empty words returns every live note.
	Search(words string) ([]Note, error)

	// ForgetSource is the clean-up after a source turns out to be wrong.
	// because is the source that showed it (the person's note). It
	// returns the ids of the notes it removed.
	ForgetSource(id, because ID) ([]ID, error)

	Close() error
}

// matches is the one search rule every memory uses, so search can never be
// the reason their results differ.
func matches(text, words string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(words))
}

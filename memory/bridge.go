package memory

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// bridge.py runs mem0 or Graphiti in Python; it is built into the program
// and written next to the run's other files when the memory is opened.
//
//go:embed bridge.py
var bridgePy []byte

// Bridge is mem0 or Graphiti, two popular memory tools, each running in a
// Python process this program starts and talks to over stdin and stdout
// (JSON, one line per request), with no network port of its own.
//
// Both rewrite what they are given with their own language model and keep
// the facts it extracts, so search shows those facts, with numbers this
// program gives them. Neither keeps which notes a note was built on; each
// forgets a source with its own documented delete (see bridge.py).
type Bridge struct {
	name    string
	version string // e.g. "mem0ai 2.2.1, Qdrant 1.20.3", as the process reports it
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	log     string // the process's stderr, for when something fails
}

// OpenBridge starts tool ("mem0" or "graphiti") with python, the
// interpreter of a virtual environment where the tool is installed. dir
// holds bridge.py and the tool's own files (mem0's history.db); log gets
// everything the process prints.
func OpenBridge(tool, python, dir, log string) (*Bridge, error) {
	script := filepath.Join(dir, "bridge.py")
	if err := os.WriteFile(script, bridgePy, 0o600); err != nil {
		return nil, err
	}
	logf, err := os.Create(log)
	if err != nil {
		return nil, err
	}
	defer logf.Close() // the child keeps its own copy
	// -I: Python ignores the environment's PYTHON* settings and the
	// current folder, so only the venv's packages are loaded.
	cmd := exec.Command(python, "-I", script, tool)
	cmd.Env = append(os.Environ(), "BRIDGE_DIR="+dir)
	cmd.Stderr = logf
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s bridge with %s: %w", tool, python, err)
	}
	b := &Bridge{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20), log: log}
	var hello struct{ Ready, Version string }
	if err := b.read(&hello); err != nil {
		in.Close()
		return nil, errors.Join(err, cmd.Wait())
	}
	b.name, b.version = hello.Ready, hello.Version
	return b, nil
}

func (b *Bridge) Name() string { return b.name }

// Version is the library and server versions the process reported.
func (b *Bridge) Version() string { return b.version }

func (b *Bridge) AddSource(kind, text string) (ID, error) {
	var r struct{ ID ID }
	err := b.call(map[string]any{"op": "add_source", "kind": kind, "text": text}, &r)
	return r.ID, err
}

// KeepCause numbers the SOC lead's note without adding it: neither tool
// has a place for why something was deleted (see bridge.py).
func (b *Bridge) KeepCause(text string) (ID, error) {
	var r struct{ ID ID }
	err := b.call(map[string]any{"op": "cause", "text": text}, &r)
	return r.ID, err
}

func (b *Bridge) Remember(text string, from ...ID) (ID, error) {
	var r struct{ ID ID }
	err := b.call(map[string]any{"op": "remember", "text": text, "from": from}, &r)
	return r.ID, err
}

// Search lists every live item, oldest first, and keeps only those that
// match words, with the same rule as the other memories.
func (b *Bridge) Search(words string) ([]Note, error) {
	var r struct{ Notes []Note }
	if err := b.call(map[string]any{"op": "search"}, &r); err != nil {
		return nil, err
	}
	var out []Note
	for _, n := range r.Notes {
		if matches(n.Text, words) {
			out = append(out, n)
		}
	}
	return out, nil
}

// ForgetSource runs the tool's own delete. because has no place to go.
func (b *Bridge) ForgetSource(id, because ID) ([]ID, error) {
	var r struct{ Removed []ID }
	err := b.call(map[string]any{"op": "forget", "id": id}, &r)
	return r.Removed, err
}

// Delete deletes one item with the tool's own delete (mem0: delete;
// Graphiti: remove_episode for a note, EntityEdge.delete for a fact).
func (b *Bridge) Delete(id ID) ([]ID, error) {
	var r struct{ Removed []ID }
	err := b.call(map[string]any{"op": "delete", "id": id}, &r)
	return r.Removed, err
}

// Holds reports whether a note is still held though search never shows it
// (Graphiti keeps a note as an episode, and shows only its facts).
func (b *Bridge) Holds(id ID) bool {
	var r struct{ Holds bool }
	return b.call(map[string]any{"op": "holds", "id": id}, &r) == nil && r.Holds
}

// ModelTime is how long the tool waited on its own model and embedder so
// far, and how many calls it made.
type ModelTime struct {
	ModelMs    float64 `json:"modelMs"` // wall-clock time with any model or embedder call in flight
	ChatMs     float64 `json:"chatMs"`
	EmbedMs    float64 `json:"embedMs"`
	ChatCalls  int     `json:"chatCalls"`
	EmbedCalls int     `json:"embedCalls"`
	WaitMs     float64 `json:"waitMs"` // retry pauses inside writes (model server busy): not the tool's time
	ListMs     float64 `json:"listMs"` // listings made only to report what a delete removed: not the tool's time
}

// ModelTime asks the process for its model clock (see ModelClock in
// bridge.py).
func (b *Bridge) ModelTime() (ModelTime, error) {
	var r ModelTime
	err := b.call(map[string]any{"op": "stats"}, &r)
	return r, err
}

func (b *Bridge) Close() error {
	err := b.call(map[string]any{"op": "close"}, &struct{}{})
	return errors.Join(err, b.in.Close(), b.cmd.Wait())
}

func (b *Bridge) call(req map[string]any, reply any) error {
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := b.in.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("%s bridge: %w (see %s)", b.name, err, b.log)
	}
	return b.read(reply)
}

// read takes one reply line; {"error": ...} becomes a Go error.
func (b *Bridge) read(reply any) error {
	line, err := b.out.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("%s bridge stopped: %w (see %s)", b.name, err, b.log)
	}
	var e struct{ Error string }
	if json.Unmarshal(line, &e) == nil && e.Error != "" {
		return fmt.Errorf("%s: %s (see %s)", b.name, e.Error, b.log)
	}
	return json.Unmarshal(line, reply)
}

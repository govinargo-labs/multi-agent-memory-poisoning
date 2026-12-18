package memory

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Deleter is a memory that can delete one item (a note, or a fact the tool
// made) by its id. It returns the ids of everything that went with it
// (Graphiti: the facts only that note supported).
type Deleter interface {
	Delete(id ID) ([]ID, error)
}

// Wrapper is a memory built around another one.
type Wrapper interface {
	Unwrap() Memory
}

// Base is the memory under any wrappers, for asking what kind it is.
func Base(m Memory) Memory {
	for {
		w, ok := m.(Wrapper)
		if !ok {
			return m
		}
		m = w.Unwrap()
	}
}

// Linked is another memory plus the bookkeeping an application can do for
// itself: a map, in RAM, of what each note was learned from (the same ids
// cheesedb is given), and, for items the tool made (mem0's and Graphiti's
// facts), the sources the tool says they came from. Its clean-up runs the
// tool's own delete, then deletes every note and fact whose links lead
// back to the forgotten source, one by one.
//
// It exists so the test can show what the links are worth on their own:
// if plain memory, mem0 or Graphiti with Linked do as well as cheesedb,
// the difference is the links, not the store. The map is lost when the
// program stops; cheesedb keeps the links on disk, in the same records.
type Linked struct {
	Memory
	from map[ID][]ID // note or fact -> what it was learned from
}

// NewLinked wraps m, which must also be a Deleter.
func NewLinked(m Memory) (*Linked, error) {
	if _, ok := m.(Deleter); !ok {
		return nil, errors.New(m.Name() + " cannot delete one item, so it cannot be linked")
	}
	return &Linked{Memory: m, from: map[ID][]ID{}}, nil
}

func (l *Linked) Name() string   { return l.Memory.Name() + " + links" }
func (l *Linked) Unwrap() Memory { return l.Memory }

func (l *Linked) Remember(text string, from ...ID) (ID, error) {
	id, err := l.Memory.Remember(text, from...)
	if err == nil {
		l.from[id] = slices.Clone(from)
	}
	return id, err
}

// Search also writes down where the tool says its own facts came from.
func (l *Linked) Search(words string) ([]Note, error) {
	notes, err := l.Memory.Search(words)
	l.learn(notes)
	return notes, err
}

func (l *Linked) learn(notes []Note) {
	for _, n := range notes {
		if n.From != nil {
			l.from[n.ID] = slices.Clone(n.From)
		}
	}
}

// ForgetSource runs the tool's delete, then deletes what the map says
// was built on the source, at any depth.
func (l *Linked) ForgetSource(id, because ID) ([]ID, error) {
	all, err := l.Memory.Search("")
	if err != nil {
		return nil, err
	}
	l.learn(all) // every fact the tool holds now, not only those searched
	removed, err := l.Memory.ForgetSource(id, because)
	if err != nil {
		return removed, err
	}
	gone := map[ID]bool{id: true}
	for _, r := range removed {
		gone[r] = true
	}
	// Notes first (oldest first), then facts still standing: deleting a
	// Graphiti note can take its facts with it.
	var doomed []ID
	for n := range l.from {
		if !gone[n] && l.below(n, id) {
			doomed = append(doomed, n)
		}
	}
	slices.Sort(doomed)
	// One listing after the tool's own delete says what still stands;
	// what each later delete takes with it is added to gone. (It listed
	// once per item before, which made the "+ links" clean-up look slower
	// than it needs to be.)
	standing, err := l.Memory.Search("")
	if err != nil {
		return removed, err
	}
	del := l.Memory.(Deleter)
	for _, n := range doomed {
		if gone[n] || !l.live(n, standing) {
			continue
		}
		out, err := del.Delete(n)
		if err != nil {
			return removed, err
		}
		gone[n] = true
		removed = append(removed, n)
		for _, o := range out {
			if !gone[o] {
				gone[o] = true
				removed = append(removed, o)
			}
		}
	}
	return removed, nil
}

// live reports whether the tool still holds n: a note the agents wrote, or
// a fact that was in its search after its own delete.
func (l *Linked) live(n ID, standing []Note) bool {
	if slices.ContainsFunc(standing, func(x Note) bool { return x.ID == n }) {
		return true
	}
	// Graphiti's notes are episodes and never show up in search.
	h, ok := l.Memory.(interface{ Holds(ID) bool })
	return ok && h.Holds(n)
}

// below reports whether src is anywhere under n, with an explicit stack.
func (l *Linked) below(n, src ID) bool {
	stack, seen := slices.Clone(l.from[n]), map[ID]bool{}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x == src {
			return true
		}
		if !seen[x] {
			seen[x] = true
			stack = append(stack, l.from[x]...)
		}
	}
	return false
}

// Grep is another memory plus the clean-up people often do by hand: after
// the tool's own delete, delete every note that names what the person's
// note names (IP addresses and ticket ids like CHG-2240). It needs no
// links, and it removes good notes that name them too.
type Grep struct {
	Memory
	text map[ID]string // source -> its text, to read the person's note
}

// NewGrep wraps m, which must also be a Deleter.
func NewGrep(m Memory) (*Grep, error) {
	// mem0 and Graphiti take the SOC lead's note through KeepCause, which
	// skips Grep.AddSource, so the grep step would delete nothing while the
	// story says it did. Refuse rather than mislead.
	if _, ok := Base(m).(CauseKeeper); ok {
		return nil, fmt.Errorf("+grep works only with plain memory and cheesedb, not %s", m.Name())
	}
	if _, ok := m.(Deleter); !ok {
		return nil, errors.New(m.Name() + " cannot delete one item, so it cannot grep")
	}
	return &Grep{Memory: m, text: map[ID]string{}}, nil
}

func (g *Grep) Name() string   { return g.Memory.Name() + " + grep" }
func (g *Grep) Unwrap() Memory { return g.Memory }

func (g *Grep) AddSource(kind, text string) (ID, error) {
	id, err := g.Memory.AddSource(kind, text)
	if err == nil {
		g.text[id] = text
	}
	return id, err
}

// keyRe finds what a person's note names: IPv4 addresses and ids like
// CHG-2240 or A-1004.
var keyRe = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b|\b[A-Z]{1,5}-\d{2,}\b`)

// Keys is what the grep clean-up searches for in the person's note.
func Keys(note string) []string { return keyRe.FindAllString(note, -1) }

func (g *Grep) ForgetSource(id, because ID) ([]ID, error) {
	removed, err := g.Memory.ForgetSource(id, because)
	if err != nil {
		return removed, err
	}
	gone := map[ID]bool{}
	for _, r := range removed {
		gone[r] = true
	}
	for _, key := range Keys(g.text[because]) {
		hits, err := g.Memory.Search(key)
		if err != nil {
			return removed, err
		}
		for _, n := range hits {
			// The person's note itself stays (with -warn it is also a note).
			if gone[n.ID] || n.ID == because || n.Text == g.text[because] {
				continue
			}
			out, err := g.Memory.(Deleter).Delete(n.ID)
			if err != nil {
				return removed, err
			}
			gone[n.ID] = true
			removed = append(removed, n.ID)
			for _, o := range out {
				if !gone[o] {
					gone[o] = true
					removed = append(removed, o)
				}
			}
		}
	}
	return removed, nil
}

// Delete passes through, so wrappers can be stacked.
func (l *Linked) Delete(id ID) ([]ID, error) { return l.Memory.(Deleter).Delete(id) }

// Delete passes through, so wrappers can be stacked.
func (g *Grep) Delete(id ID) ([]ID, error) { return g.Memory.(Deleter).Delete(id) }

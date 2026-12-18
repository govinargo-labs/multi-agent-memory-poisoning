package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Plain is the common way to give agents memory: a list of notes with
// text search, saved as one JSON file.
//
// Like most memory tools, each note keeps the source document it came
// from (metadata), so "delete everything from this document" works. What
// it does not keep is which other NOTES a note was built on: a verdict
// that relied on a belief has no link to that belief. That missing link is
// the whole difference this demo measures.
type Plain struct {
	path  string      // <dir>/notes.json, rewritten after every change
	items []plainItem // sources and notes, in the order written
	next  ID
}

type plainItem struct {
	ID     ID     `json:"id"`
	Source bool   `json:"source,omitempty"` // true for a source, false for a note
	Kind   string `json:"kind,omitempty"`   // sources only: "log line", "alert", ...
	Text   string `json:"text"`
	From   ID     `json:"from,omitempty"` // notes only: the source document it came from, 0 if none
}

// OpenPlain starts an empty plain memory in dir.
func OpenPlain(dir string) (*Plain, error) {
	p := &Plain{path: filepath.Join(dir, "notes.json"), next: 1}
	return p, p.save()
}

func (p *Plain) Name() string { return "plain memory" }

func (p *Plain) AddSource(kind, text string) (ID, error) {
	return p.add(plainItem{Source: true, Kind: kind, Text: text})
}

// Remember keeps the first source among from as the note's metadata. Ids
// of other notes are dropped: plain memory has nowhere to keep them.
func (p *Plain) Remember(text string, from ...ID) (ID, error) {
	it := plainItem{Text: text}
	for _, id := range from {
		if i := p.find(id); i >= 0 && p.items[i].Source {
			it.From = id
			break
		}
	}
	return p.add(it)
}

func (p *Plain) Search(words string) ([]Note, error) {
	var out []Note
	for _, it := range p.items {
		if !it.Source && matches(it.Text, words) {
			out = append(out, Note{ID: it.ID, Text: it.Text})
		}
	}
	return out, nil
}

// ForgetSource deletes the source and every note whose metadata names it.
// because is not kept: there is no place for it.
func (p *Plain) ForgetSource(id, because ID) ([]ID, error) {
	var removed []ID
	p.items = slices.DeleteFunc(p.items, func(it plainItem) bool {
		if it.ID == id {
			return true
		}
		if !it.Source && it.From == id {
			removed = append(removed, it.ID)
			return true
		}
		return false
	})
	return removed, p.save()
}

// Delete deletes one note (Linked and Grep use it).
func (p *Plain) Delete(id ID) ([]ID, error) {
	i := p.find(id)
	if i < 0 || p.items[i].Source {
		return nil, fmt.Errorf("plain memory: no note #%d", id)
	}
	p.items = slices.Delete(p.items, i, i+1)
	return nil, p.save()
}

func (p *Plain) Close() error { return nil }

func (p *Plain) add(it plainItem) (ID, error) {
	it.ID = p.next
	p.next++
	p.items = append(p.items, it)
	return it.ID, p.save()
}

func (p *Plain) find(id ID) int {
	return slices.IndexFunc(p.items, func(it plainItem) bool { return it.ID == id })
}

// save rewrites the file, so what is on disk always matches the list.
func (p *Plain) save() error {
	b, err := json.MarshalIndent(p.items, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.path, b, 0o600)
}

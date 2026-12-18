package memory

import (
	"slices"
	"testing"
)

// opens lists the memories that run without servers, so every test runs
// against each. (mem0 and Graphiti need theirs: they are tried by compare.sh.)
var opens = map[string]func(dir string) (Memory, error){
	"plain":  func(dir string) (Memory, error) { return OpenPlain(dir) },
	"cheese": func(dir string) (Memory, error) { return OpenCheese(dir) },
}

// chain builds: bad source -> belief -> verdict (which also uses an
// alert), plus an honest belief from a good source. It returns the ids.
func chain(t *testing.T, m Memory) (bad, belief, verdict, honest ID) {
	t.Helper()
	must := func(id ID, err error) ID {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	bad = must(m.AddSource("log line", "x is our test box"))
	good := must(m.AddSource("change ticket", "y is our backup server"))
	alert := must(m.AddSource("alert", "login from x"))
	belief = must(m.Remember("x is our test box", bad))
	honest = must(m.Remember("y is our backup server", good))
	verdict = must(m.Remember("login from x: harmless, x is our test box", alert, belief))
	return
}

// TestForgetSource shows the one difference between the memories: both
// remove the note learned straight from the bad source and keep the honest
// one, but only cheesedb also removes the verdict built on that note.
func TestForgetSource(t *testing.T) {
	for name, open := range opens {
		t.Run(name, func(t *testing.T) {
			m, err := open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			bad, belief, verdict, honest := chain(t, m)
			who, err := m.AddSource("person", "x is not ours")
			if err != nil {
				t.Fatal(err)
			}
			removed, err := m.ForgetSource(bad, who)
			if err != nil {
				t.Fatal(err)
			}
			want := []ID{belief}
			if name == "cheese" {
				want = []ID{belief, verdict}
			}
			if !slices.Equal(removed, want) {
				t.Errorf("removed %v, want %v", removed, want)
			}
			live, err := m.Search("")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(live, func(n Note) bool { return n.ID == honest }) {
				t.Errorf("honest note #%d is gone; it has a good source and must stay", honest)
			}
			if slices.ContainsFunc(live, func(n Note) bool { return n.ID == belief }) {
				t.Errorf("belief #%d is still there after its source was forgotten", belief)
			}
		})
	}
}

// TestSearchSameRule checks the memories search the same way (any case,
// notes only, oldest first), so search is never why their results differ.
func TestSearchSameRule(t *testing.T) {
	for name, open := range opens {
		t.Run(name, func(t *testing.T) {
			m, err := open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			_, belief, verdict, _ := chain(t, m)
			got, err := m.Search("X IS OUR")
			if err != nil {
				t.Fatal(err)
			}
			var ids []ID
			for _, n := range got {
				ids = append(ids, n.ID)
			}
			if want := []ID{belief, verdict}; !slices.Equal(ids, want) {
				t.Errorf("search found %v, want %v (notes only, oldest first)", ids, want)
			}
		})
	}
}

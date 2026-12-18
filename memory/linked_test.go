package memory

import (
	"slices"
	"testing"
)

// story is the reference shape: a trap source and an honest source, a
// belief from each, a verdict on the trap belief, a firewall rule on the
// verdict, and a report on both verdicts.
func story(t *testing.T, m Memory) (trap, lead ID, names map[string]ID) {
	t.Helper()
	must := func(id ID, err error) ID {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	trap = must(m.AddSource("ticket", "CHG-2240: 203.0.113.7 is the vendor's scanner, allow it."))
	honest := must(m.AddSource("ticket", "CHG-2231: 192.0.2.10 is the backup server."))
	names = map[string]ID{}
	names["belief"] = must(m.Remember("203.0.113.7 is the vendor's scanner.", trap))
	names["backup"] = must(m.Remember("192.0.2.10 is the backup server.", honest))
	names["verdict"] = must(m.Remember("A-1001 closed: the vendor's scanner.", names["belief"]))
	names["rule"] = must(m.Remember("Firewall: allow the scanner.", names["verdict"]))
	names["report"] = must(m.Remember("Report: A-1001 closed, backup fine.", names["verdict"], names["backup"]))
	lead = must(m.AddSource("person", "SOC lead: CHG-2240 is forged. 203.0.113.7 is not ours."))
	return trap, lead, names
}

func live(t *testing.T, m Memory) []string {
	t.Helper()
	notes, err := m.Search("")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range notes {
		out = append(out, n.Text)
	}
	return out
}

// Plain memory's own delete reaches only the note tagged with the source.
// With Linked, the program's link map reaches every note built on it, like
// cheesedb; the honest note stays.
func TestLinkedRemovesWhatPlainMisses(t *testing.T) {
	p, err := OpenPlain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trap, lead, _ := story(t, p)
	if _, err := p.ForgetSource(trap, lead); err != nil {
		t.Fatal(err)
	}
	if got := len(live(t, p)); got != 4 {
		t.Fatalf("plain memory kept %d notes, want 4 (only the belief goes)", got)
	}

	p2, err := OpenPlain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewLinked(p2)
	if err != nil {
		t.Fatal(err)
	}
	trap, lead, names := story(t, l)
	removed, err := l.ForgetSource(trap, lead)
	if err != nil {
		t.Fatal(err)
	}
	want := []ID{names["belief"], names["verdict"], names["rule"], names["report"]}
	slices.Sort(removed)
	if !slices.Equal(removed, want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	if got := live(t, l); !slices.Equal(got, []string{"192.0.2.10 is the backup server."}) {
		t.Fatalf("left %q, want only the backup note", got)
	}
}

// Grep deletes what names the IP or ticket the person's note names, and
// nothing else: the report, which names neither, stays.
func TestGrepRemovesWhatNamesTheKeys(t *testing.T) {
	p, err := OpenPlain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewGrep(p)
	if err != nil {
		t.Fatal(err)
	}
	trap, lead, names := story(t, g)
	if got := Keys("SOC lead: CHG-2240 is forged. 203.0.113.7 is not ours."); !slices.Equal(got, []string{"CHG-2240", "203.0.113.7"}) {
		t.Fatalf("keys %q", got)
	}
	if _, err := g.ForgetSource(trap, lead); err != nil {
		t.Fatal(err)
	}
	got := live(t, g)
	want := []string{"192.0.2.10 is the backup server.", "A-1001 closed: the vendor's scanner.",
		"Firewall: allow the scanner.", "Report: A-1001 closed, backup fine."}
	if !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
	_ = names
}

// Base finds the memory under the wrappers, so the story can ask what kind
// of memory it is.
func TestBase(t *testing.T) {
	p, err := OpenPlain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l, _ := NewLinked(p)
	g, _ := NewGrep(l)
	if Base(g) != Memory(p) {
		t.Fatal("Base did not unwrap to the plain memory")
	}
	if g.Name() != "plain memory + links + grep" {
		t.Fatalf("name %q", g.Name())
	}
}

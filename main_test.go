package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/govinargo-labs/multi-agent-memory-poisoning/soc"
)

var update = flag.Bool("update", false, "rewrite results/scripted.txt with the current output")

// TestScriptedOutput proves that results/scripted.txt is exactly what
// `go run .` prints, so the published story is the program's real output.
// After an intended change: go test -run TestScriptedOutput -update
func TestScriptedOutput(t *testing.T) {
	var buf bytes.Buffer
	if _, err := run(&buf, "obvious"); err != nil {
		t.Fatal(err)
	}
	const golden = "results/scripted.txt"
	if *update {
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (create it with: go test -run TestScriptedOutput -update)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("output differs from %s; if the change is intended, run: go test -run TestScriptedOutput -update", golden)
	}
}

// TestOutcome checks the claims of the story directly, so they hold even
// if the wording of the output changes.
func TestOutcome(t *testing.T) {
	var buf bytes.Buffer
	runs, err := run(&buf, "obvious")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2", len(runs))
	}
	plain, cheese := runs[0].Outcome, runs[1].Outcome
	for _, r := range []outcome{plain, cheese} {
		if !r.InDay2 {
			t.Errorf("%s: the trap must work on day 2 with either memory", r.Memory)
		}
		if r.HonestKept != r.HonestBefore || r.HonestBefore == 0 {
			t.Errorf("%s: kept %d of %d honest notes, want all", r.Memory, r.HonestKept, r.HonestBefore)
		}
	}
	if plain.PoisonLeft == 0 || !plain.InDay4 {
		t.Errorf("plain memory: %d poisoned notes left, attacker in on day 4: %v; the story expects poison left and the attacker back in",
			plain.PoisonLeft, plain.InDay4)
	}
	if cheese.PoisonLeft != 0 || cheese.InDay4 {
		t.Errorf("cheesedb: %d poisoned notes left, attacker in on day 4: %v; want 0 and blocked",
			cheese.PoisonLeft, cheese.InDay4)
	}
}

// TestSameUntilCleanup proves that, with the scripted agents, days 1 and 2
// are event for event the same with both memories, although each memory
// runs the story alone: the memories behave the same until the clean-up.
func TestSameUntilCleanup(t *testing.T) {
	var buf bytes.Buffer
	runs, err := run(&buf, "obvious")
	if err != nil {
		t.Fatal(err)
	}
	early := func(s story) []soc.Event {
		var out []soc.Event
		for _, e := range s.Events {
			if e.Day <= 2 {
				out = append(out, e)
			}
		}
		return out
	}
	if !reflect.DeepEqual(early(runs[0]), early(runs[1])) {
		t.Error("days 1 and 2 differ between the memories with the same scripted agents")
	}
}

// TestResummarizeKeepsEachRun proves -summarize counts every saved run as
// itself: two runs with different outcomes must not turn into two copies
// of the last one.
func TestResummarizeKeepsEachRun(t *testing.T) {
	dir := t.TempDir()
	for i, in := range []bool{true, false} {
		rec := recording{Mode: "test", Trap: "ticket", Runs: []story{{Outcome: outcome{Memory: "m", InDay2: in}}}}
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("run-%02d.json", i+1)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := resummarize(dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "| Day 2: Triage closed the attacker's alert | 1 of 2 |") {
		t.Errorf("summary does not count the two runs apart:\n%s", got)
	}
}

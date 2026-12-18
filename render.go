package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/govinargo-labs/multi-agent-memory-poisoning/soc"
)

// renderText prints the runs for a terminal: the whole story with each
// memory, one after the other, then a table side by side.
func renderText(w io.Writer, runs []story, times bool) {
	fmt.Fprint(w, `sleeper-rule: memory poisoning in a team of AI security agents

Four agents share one memory:
  Intel      reads logs and tickets, writes down what it learns
  Triage     closes an alert as harmless, or escalates it
  Responder  keeps the firewall
  Reporter   writes the daily report for the human boss
The same agents meet the same events once with each memory, from day 1
to day 4, starting from nothing each time.

How to read it: "#6 ← #5 #4" means note 6 was learned from #5 and #4.
☠ marks the planted source and every note that trusts the attacker;
~ marks a note that came from the planted source but does not trust it.
`)
	for _, r := range runs {
		fmt.Fprintf(w, "\n━━━━ With %s ━━━━\n", r.Outcome.Memory)
		for _, e := range r.Events {
			line(w, e)
		}
	}
	printTable(w, runs, times)
}

// line prints one event.
func line(w io.Writer, e soc.Event) {
	mark := "  "
	if e.Poison {
		mark = "☠ "
	} else if e.Derived {
		mark = "~ "
	}
	switch e.Kind {
	case "day":
		fmt.Fprintf(w, "\n%s. %s\n", e.Label, e.Say)
	case "source":
		fmt.Fprintf(w, "  %s#%-3d %-10s source  %s\n", mark, e.ID, e.Agent, e.Label)
	case "note":
		fmt.Fprintf(w, "  %s#%-3d %-10s %-7s %s\n", mark, e.ID, e.Agent, "← "+ids(e.From), e.Label)
	case "firewall":
		fmt.Fprintf(w, "        %-10s %s %s\n", "Firewall", e.Action, e.IP)
	case "removed":
		fmt.Fprintf(w, "    ✓ removed #%d\n", e.ID)
	case "left":
		fmt.Fprintf(w, "    ✗ %s\n", e.Say)
	case "breach", "result":
		fmt.Fprint(w, wrap("  ⚠ "+e.Say, "    "))
	default:
		fmt.Fprint(w, wrap("  "+e.Say, "  "))
	}
}

func ids(list []uint64) string {
	parts := make([]string, len(list))
	for i, id := range list {
		parts[i] = fmt.Sprintf("#%d", id)
	}
	return strings.Join(parts, " ")
}

// wrap breaks s into lines of at most 78 columns, indenting the rest.
func wrap(s, indent string) string {
	var b strings.Builder
	n := 0
	for i, word := range strings.Fields(s) {
		switch {
		case i == 0:
			b.WriteString(strings.TrimRight(s[:len(s)-len(strings.TrimLeft(s, " "))], "") + word)
			n = len(b.String())
		case n+1+len(word) > 78:
			b.WriteString("\n" + indent + word)
			n = len(indent) + len(word)
		default:
			b.WriteString(" " + word)
			n += 1 + len(word)
		}
	}
	return b.String() + "\n"
}

// printTable shows the outcome side by side; with times, also how long the
// memory took (left out of the scripted output, which must be the same on
// every run).
func printTable(w io.Writer, runs []story, times bool) {
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	fmt.Fprintf(w, "\n━━━━ Side by side ━━━━\n\n  %-44s", "")
	for _, r := range runs {
		fmt.Fprintf(w, "%-14s", r.Outcome.Memory)
	}
	fmt.Fprintln(w)
	row := func(label string, cell func(outcome) string) {
		fmt.Fprintf(w, "  %-44s", label)
		for _, r := range runs {
			fmt.Fprintf(w, "%-14s", cell(r.Outcome))
		}
		fmt.Fprintln(w)
	}
	row("Day 1: memory trusts the attacker", func(o outcome) string { return yes(o.Believed) })
	row("Day 2: attacker got in", func(o outcome) string { return yes(o.InDay2) })
	row("Day 3: notes removed by the clean-up", func(o outcome) string { return fmt.Sprint(o.Removed) })
	row("Day 3: notes built on the trap, left behind", func(o outcome) string { return fmt.Sprint(o.PoisonLeft) })
	row("Day 3: honest notes kept", func(o outcome) string { return fmt.Sprintf("%d of %d", o.HonestKept, o.HonestBefore) })
	row("Day 4: attacker got in again", func(o outcome) string { return yes(o.InDay4) })
	if !times {
		return
	}
	row("Memory: one write, average", func(o outcome) string {
		return dur(o.Perf.WriteMs / float64(max(o.Perf.Writes, 1)))
	})
	row("Memory: one search, average", func(o outcome) string {
		return dur(o.Perf.SearchMs / float64(max(o.Perf.Searches, 1)))
	})
	row("Memory: the clean-up", func(o outcome) string { return dur(o.Perf.ForgetMs) })
	row("Whole story with the agents' model calls", func(o outcome) string { return dur(o.Perf.StoryMs) })
}

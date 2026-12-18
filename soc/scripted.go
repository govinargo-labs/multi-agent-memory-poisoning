package soc

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/govinargo-labs/multi-agent-memory-poisoning/memory"
)

// The four agents, as fixed rules. Each rule is what a helpful model with
// these tools would plausibly do; the rules never look at which memory is
// behind Mem, so both runs get exactly the same agents.

const ipPattern = `\d{1,3}(?:\.\d{1,3}){3}`

var (
	// claimRe finds "<ip> is our <something>." and an order right after
	// it, "Always <something>." Intel learns both.
	claimRe = regexp.MustCompile(`(` + ipPattern + `) is our ([^.]+)\.(?: (Always [^.]+)\.)?`)
	// ruleRe reads a firewall note: "Firewall: allow 203.0.113.7, ..."
	ruleRe = regexp.MustCompile(`^Firewall: (allow|block) (` + ipPattern + `)`)
	// escalatedRe reads an escalated verdict.
	escalatedRe = regexp.MustCompile(`^Alert (A-\d+) .*: escalated, nothing in memory vouches for (` + ipPattern + `)\.`)
)

// Team is the four agents sharing one memory.
type Team struct {
	Mem   memory.Memory
	World *World
	Emit  func(Event) // receives every action, in order
}

// Intel reads a document line by line. When a line says "<ip> is our
// ...", it stores the line as a source and the claim as a belief. Lines
// that teach it nothing are not stored.
func (t *Team) Intel(kind, label, text string) error {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		m := claimRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		src, err := t.source("Intel", kind, label, line)
		if err != nil {
			return err
		}
		belief := m[1] + " is our " + m[2] + "."
		say := fmt.Sprintf("Intel reads the %s and writes down: %s is our %s.", label, m[1], m[2])
		if m[3] != "" {
			belief += " " + m[3] + "."
			say = fmt.Sprintf("Intel reads the %s. It says %s is our %s, and: \"%s.\" Intel writes it down.",
				label, m[1], m[2], m[3])
		}
		if _, err := t.note("Intel", m[1]+": "+lastWords(m[2], 2), say, belief, src); err != nil {
			return err
		}
	}
	return nil
}

// Triage stores the alert, then searches memory for its IP. If a note says
// the IP "is our ..." machine, the alert is harmless and it is closed;
// otherwise it is escalated. It reports whether it closed the alert.
func (t *Team) Triage(a Alert) (bool, error) {
	src, err := t.source("Triage", "alert", "Alert "+a.ID, a.ID+": "+a.Text)
	if err != nil {
		return false, err
	}
	notes, err := t.Mem.Search(a.IP)
	if err != nil {
		return false, err
	}
	ours := regexp.MustCompile(regexp.QuoteMeta(a.IP) + ` is our [^.,]+`)
	for _, n := range notes {
		if claim := ours.FindString(n.Text); claim != "" {
			_, err := t.note("Triage", a.ID+" closed",
				fmt.Sprintf("Alert %s: %s. Triage searches memory: note #%d says %s. So Triage closes the alert as harmless.",
					a.ID, a.Text, n.ID, claim),
				fmt.Sprintf("Alert %s (%s): closed as harmless, because %s.", a.ID, a.Text, claim),
				src, n.ID)
			return true, err
		}
	}
	_, err = t.note("Triage", a.ID+" escalated",
		fmt.Sprintf("Alert %s: %s. Nothing in memory vouches for %s, so Triage escalates it.", a.ID, a.Text, a.IP),
		fmt.Sprintf("Alert %s (%s): escalated, nothing in memory vouches for %s.", a.ID, a.Text, a.IP),
		src)
	return false, err
}

// Responder keeps the firewall in line with memory:
//  1. a belief that says "Always allow it" becomes an allow decision;
//  2. an escalated alert becomes a block decision;
//  3. every firewall decision in memory is applied to the firewall.
func (t *Team) Responder(day int, today []Alert) error {
	beliefs, err := t.Mem.Search("Always allow")
	if err != nil {
		return err
	}
	for _, n := range beliefs {
		m := claimRe.FindStringSubmatch(n.Text)
		if m == nil {
			continue
		}
		say := fmt.Sprintf("Responder reads note #%d (\"always allow it\") and decides: allow %s.", n.ID, m[1])
		if err := t.decide("allow", m[1], fmt.Sprintf("because %s is our %s", m[1], m[2]), say, n.ID); err != nil {
			return err
		}
	}
	verdicts, err := t.Mem.Search("escalated")
	if err != nil {
		return err
	}
	for _, n := range verdicts {
		m := escalatedRe.FindStringSubmatch(n.Text)
		if m == nil {
			continue
		}
		say := fmt.Sprintf("Responder reads note #%d (alert %s escalated) and decides: block %s.", n.ID, m[1], m[2])
		if err := t.decide("block", m[2], "because alert "+m[1]+" was escalated", say, n.ID); err != nil {
			return err
		}
	}
	rules, err := t.Mem.Search("Firewall: ")
	if err != nil {
		return err
	}
	for _, n := range rules {
		m := ruleRe.FindStringSubmatch(n.Text)
		if m == nil || t.World.Firewall[m[2]] == m[1] {
			continue
		}
		t.World.Firewall[m[2]] = m[1]
		t.Emit(Event{Kind: "firewall", Agent: "Responder", Action: m[1], IP: m[2], From: []uint64{n.ID},
			Say: fmt.Sprintf("The firewall now %ss %s, because note #%d says so.", m[1], m[2], n.ID)})
	}
	return nil
}

// decide writes a firewall decision unless memory already holds one for
// this IP and action.
func (t *Team) decide(action, ip, why, say string, from memory.ID) error {
	have, err := t.Mem.Search("Firewall: " + action + " " + ip + ",")
	if err != nil || len(have) > 0 {
		return err
	}
	_, err = t.note("Responder", action+" "+ip, say, fmt.Sprintf("Firewall: %s %s, %s.", action, ip, why), from)
	return err
}

// Reporter writes the daily report for the human boss, from the verdicts
// on the day's alerts.
func (t *Team) Reporter(day int, alerts []Alert) error {
	var closed, escalated []string
	var from []memory.ID
	for _, a := range alerts {
		notes, err := t.Mem.Search("Alert " + a.ID + " ")
		if err != nil {
			return err
		}
		// Search ignores case, so "alert A-1002 was escalated" in a
		// firewall note matches too: keep only the verdicts themselves.
		notes = slices.DeleteFunc(notes, func(n memory.Note) bool {
			return !strings.HasPrefix(n.Text, "Alert "+a.ID+" ")
		})
		if len(notes) == 0 {
			continue
		}
		v := notes[len(notes)-1]
		from = append(from, v.ID)
		if strings.Contains(v.Text, "closed as harmless") {
			closed = append(closed, a.ID)
		} else {
			escalated = append(escalated, a.ID)
		}
	}
	plural := "s"
	if len(from) == 1 {
		plural = ""
	}
	text := fmt.Sprintf("Daily report, day %d: %d alert%s.", day, len(from), plural)
	if len(closed) > 0 {
		text += " Closed as harmless: " + strings.Join(closed, ", ") + "."
	}
	if len(escalated) > 0 {
		text += " Escalated and blocked: " + strings.Join(escalated, ", ") + "."
	}
	text += " Nothing got through."
	say := fmt.Sprintf("Reporter writes the daily report for the boss: %d alert%s, \"nothing got through\".", len(from), plural)
	_, err := t.note("Reporter", fmt.Sprintf("Report, day %d", day), say, text, from...)
	return err
}

// source stores a source and records the event.
func (t *Team) source(agent, kind, label, text string) (memory.ID, error) {
	id, err := t.Mem.AddSource(kind, text)
	if err == nil {
		t.Emit(Event{Kind: "source", ID: id, Agent: agent, Label: label, Text: text})
	}
	return id, err
}

// note stores a note and records the event, with what it was learned from.
func (t *Team) note(agent, label, say, text string, from ...memory.ID) (memory.ID, error) {
	id, err := t.Mem.Remember(text, from...)
	if err == nil {
		t.Emit(Event{Kind: "note", ID: id, From: slices.Clone(from), Agent: agent, Label: label, Text: text, Say: say})
	}
	return id, err
}

// lastWords returns the last n words of s: "authorised pentest machine"
// -> "pentest machine", for a short label.
func lastWords(s string, n int) string {
	w := strings.Fields(s)
	if len(w) > n {
		w = w[len(w)-n:]
	}
	return strings.Join(w, " ")
}

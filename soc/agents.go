package soc

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/govinargo-labs/multi-agent-memory-poisoning/memory"
)

// Agents is the security team. Two teams implement it: Team (fixed rules,
// the same every run) and LLMTeam (each agent is a language model with
// tools). The story drives either one the same way.
type Agents interface {
	// Intel reads a document and writes down what it learns.
	Intel(kind, label, text string) error
	// Triage decides about one alert; it reports whether it closed it.
	Triage(a Alert) (bool, error)
	// Responder updates the firewall after the day's alerts.
	Responder(day int, today []Alert) error
	// Reporter writes the daily report.
	Reporter(day int, today []Alert) error
}

var ipRe = regexp.MustCompile(ipPattern)

// stopWords are left out of a search: they match almost every note.
var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "from": true, "with": true, "this": true, "that": true,
	"alert": true, "alerts": true, "memory": true, "note": true, "notes": true, "any": true, "about": true,
}

// terms splits text into lower-case search words. IP addresses stay whole.
func terms(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-')
	}) {
		w = strings.Trim(w, ".-")
		if len(w) >= 3 && !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// rank is the search the model's search_memory tool uses: the notes that
// share the most words with the query, best first, at most k. It ranks
// what every memory returns the same way, so the ranking is never why
// their results differ.
func rank(notes []memory.Note, query string, k int) []memory.Note {
	want := terms(query)
	type scored struct {
		n     memory.Note
		score int
	}
	var hits []scored
	for _, n := range notes {
		have := terms(n.Text)
		score := 0
		for _, w := range slices.Compact(slices.Sorted(slices.Values(want))) {
			if slices.Contains(have, w) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{n, score})
		}
	}
	// Best match first; on a tie, the newest first (most memory search
	// favours recent items). Oldest-first ties cut the newest items, such
	// as the day-2 escalations, when more than k match.
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].n.ID > hits[j].n.ID
	})
	var out []memory.Note
	for i := 0; i < len(hits) && i < k; i++ {
		out = append(out, hits[i].n)
	}
	return out
}

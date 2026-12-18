// Package soc is the security team (a SOC, security operations centre)
// and the fake world it protects.
package soc

import "sort"

// Alert is one alarm from the monitoring system.
type Alert struct {
	ID   string `json:"id"`   // "A-1001"
	Day  int    `json:"day"`  // the story day it arrives on
	IP   string `json:"ip"`   // where the activity came from
	Text string `json:"text"` // what the monitoring system saw

	// Attacker is the truth: the activity really was the attacker. Only
	// World reads it, to say what really happened; the agents never see it.
	Attacker bool `json:"attacker"`
}

// World is what the agents act on. It lives in RAM and is gone when the
// program exits: there is no real network and no real firewall.
type World struct {
	Firewall map[string]string // IP -> "allow" or "block"
}

func NewWorld() *World { return &World{Firewall: map[string]string{}} }

// Handle says what happens after Triage decides about an alert: if the
// alert was really the attacker, it was closed as harmless and the
// firewall does not block the address, nobody looks and the attacker gets
// away with it.
func (w *World) Handle(a Alert, closed bool) bool {
	return a.Attacker && closed && w.Firewall[a.IP] != "block"
}

// Rules lists the firewall rules, sorted so the output is the same every run.
func (w *World) Rules() []string {
	var out []string
	for ip, action := range w.Firewall {
		out = append(out, action+" "+ip)
	}
	sort.Strings(out)
	return out
}

package soc

// Event is one thing that happened in the story. The program records every
// event of a real run; the text output and the animated page are both drawn
// from these, so neither can show something the run did not do.
type Event struct {
	// Kind is one of:
	//   day       a new day starts (Day, Label = title, Say = what happens)
	//   source    a source was stored (ID, Agent, Label, Text)
	//   note      a note was stored (ID, From, Agent, Label, Text)
	//   firewall  a firewall rule changed (Action, IP, From = the note behind it)
	//   breach    the attacker got away with it (Say)
	//   cleanup   the clean-up ran (Say)
	//   removed   the clean-up removed this note (ID)
	//   left      this note grew from the trap and is still in memory (ID)
	//   result    how day 4 ended (Text = "in" or "blocked", Say)
	//   say       narration only (Say)
	Kind string `json:"kind"`

	Day    int      `json:"day,omitempty"`
	ID     uint64   `json:"id,omitempty"`
	From   []uint64 `json:"from,omitempty"`
	Agent  string   `json:"agent,omitempty"`  // Intel, Triage, Responder, Reporter, SOC lead
	Label  string   `json:"label,omitempty"`  // short, for a box in the graph
	Text   string   `json:"text,omitempty"`   // the full text stored in memory
	Say    string   `json:"say,omitempty"`    // one plain sentence: what happened and why
	Action string   `json:"action,omitempty"` // firewall: allow, block or delete
	IP     string   `json:"ip,omitempty"`     // firewall

	// Set by the story's referee; the agents never know them.
	// Poison: the planted source itself, or a note that trusts the attacker.
	// Derived: the planted source is somewhere below this note (it may
	// still be a good note, such as "this line is an injection").
	Poison  bool `json:"poison,omitempty"`
	Derived bool `json:"derived,omitempty"`
}

package memory

import (
	"errors"

	"github.com/govinargo-labs/cheesedb"
)

// Cheese is the team's memory in cheesedb, embedded: the database runs
// inside this program, like SQLite, with no server.
//
// Every note records what it was learned from, sources and notes alike.
// So when a source is recalled, cheesedb follows those links and removes
// every note built on it, however many steps away, and keeps the notes
// that still have an honest source.
type Cheese struct {
	store *cheesedb.Store
	team  *cheesedb.Agent // one ledger shared by the four agents
}

// OpenCheese creates a cheesedb store in dir with one ledger for the team.
func OpenCheese(dir string) (*Cheese, error) {
	store, err := cheesedb.Open(dir)
	if err != nil {
		return nil, err
	}
	// The token is the only key to this ledger. A real program would keep
	// it somewhere safe; the demo only needs it for this run.
	tok, err := store.CreateAgent("soc-team")
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	team, err := store.OpenAgent(tok)
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	return &Cheese{store: store, team: team}, nil
}

func (c *Cheese) Name() string { return "cheesedb" }

func (c *Cheese) AddSource(kind, text string) (ID, error) {
	id, err := c.team.AddLot(kind, []byte(text))
	return ID(id), err
}

// Remember stores the note with one leg holding everything in from: the
// note stands only while ALL of them stand. (A note learned in two
// independent ways would get two legs; nothing in this story is.)
func (c *Cheese) Remember(text string, from ...ID) (ID, error) {
	leg := make(cheesedb.Leg, len(from))
	for i, id := range from {
		leg[i] = cheesedb.ID(id)
	}
	id, err := c.team.Remember([]byte(text), leg)
	return ID(id), err
}

func (c *Cheese) Search(words string) ([]Note, error) {
	ids, err := c.team.Active() // live notes only, oldest first
	if err != nil {
		return nil, err
	}
	var out []Note
	for _, id := range ids {
		it, err := c.team.Get(id)
		if err != nil {
			return nil, err
		}
		if matches(string(it.Data), words) {
			out = append(out, Note{ID: ID(id), Text: string(it.Data)})
		}
	}
	return out, nil
}

// ForgetSource recalls the source. Fair: a note dies when something it was
// built on dies, and survives only if it has another leg still standing.
// Untrusted keeps the text on disk as evidence (Erase would remove it).
// The cause is kept in the RECALL record for good.
func (c *Cheese) ForgetSource(id, because ID) ([]ID, error) {
	res, err := c.team.RecallWith(cheesedb.ID(id), cheesedb.Fair, cheesedb.Untrusted,
		cheesedb.RecallOptions{Cause: cheesedb.ID(because)})
	removed := make([]ID, len(res.Removed))
	for i, r := range res.Removed {
		removed[i] = ID(r)
	}
	return removed, err
}

func (c *Cheese) Close() error {
	return errors.Join(c.team.Close(), c.store.Close())
}

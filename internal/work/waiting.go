package work

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"gui2/internal/project"
)

// What is under way, what waits, and who has to decide something now.

// What an order waits for. An empty kind means that it can start.
const (
	NeedsTicket      = "ticket" // Name is the title of a ticket that is not merged
	NeedsStage       = "stage"  // Name is a stage that is not accepted
	NeedsDesign      = "design" // Name is a stage whose design is not released
	NeedsImplementer = "implementer"
	NeedsNumber      = "number"  // how many implementers may work was not set, or is 0
	NeedsNewOrder    = "order"   // the order no longer fits the plan or design it was made from
	NeedsResume      = "resume"  // the project is paused
	Unclear          = "problem" // Detail has the error; it can contain a revision
	// Confirm, in roles.go: Name is a stage whose design was released again.
)

type OrderProgress struct {
	Ticket, Title, Ordered string
	Correction             bool // of a finding, ordered by the coordinator
	Needs, Name, Detail    string
}

type Orders struct {
	Paused    bool
	Slots     *int // how many implementers may work at once, nil until it is set
	Taken     int
	Orders    []OrderProgress // oldest first, as they are claimed
	Unordered []string        // the titles of planned tickets that have no order yet
}

// Orders says why each order that nobody has started waits. The reasons are
// those of the real claims, which are taken back.
func (s *Store) Orders() (Orders, error) {
	var o Orders
	claims, err := s.waitingClaims()
	if err != nil {
		return o, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return o, err
	}
	defer tx.Rollback()
	if err = tx.QueryRow(`SELECT paused,(SELECT slots FROM production_allowance) FROM project_control`).Scan(&o.Paused, &o.Slots); err != nil {
		return o, err
	}
	if o.Taken, err = taken(tx); err != nil {
		return o, err
	}
	for _, c := range claims {
		p := OrderProgress{Ticket: c.Ticket, Ordered: c.Recorded, Correction: c.correction}
		if p.Title, err = s.title(tx, c.Ticket); err != nil {
			return o, err
		}
		p.Needs, p.Name, p.Detail = obstacle(c.refusal)
		if p.Needs == NeedsImplementer && o.Slots != nil && *o.Slots == 0 {
			p.Needs = NeedsNumber
		}
		if o.Paused && p.Needs != Unclear {
			p.Needs, p.Name = NeedsResume, ""
		}
		if p.Needs == NeedsTicket {
			if p.Name, err = s.title(tx, p.Name); err != nil {
				return o, err
			}
		}
		o.Orders = append(o.Orders, p)
	}
	planned, err := strs(tx, `SELECT DISTINCT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 WHERE w.ticket NOT IN (SELECT ticket FROM ticket_details) ORDER BY w.ticket`)
	if err != nil {
		return o, err
	}
	for _, ticket := range planned {
		title, err := s.title(tx, ticket)
		if err != nil {
			return o, err
		}
		o.Unordered = append(o.Unordered, title)
	}
	return o, nil
}

// orderedStillPlanned has the latest order of each ticket that nobody has
// started and that a current plan still has. A plan can drop an ordered ticket.
const orderedStillPlanned = `(SELECT rowid AS position,ticket,recorded FROM ticket_details d
 WHERE rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets)
 AND ticket IN (SELECT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan))`

// waitingClaims leaves out the orders that nobody waits for.
func (s *Store) waitingClaims() ([]triedClaim, error) {
	never, err := strs(s.db, `SELECT ticket FROM `+superseded)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, ticket := range never {
		skip[ticket] = true
	}
	planned, err := strs(s.db, `SELECT ticket FROM `+orderedStillPlanned)
	if err != nil {
		return nil, err
	}
	claims, err := s.tryClaims(skip)
	return slices.DeleteFunc(claims, func(c triedClaim) bool { return !c.correction && !slices.Contains(planned, c.Ticket) }), err
}

func obstacle(refusal error) (needs, name, detail string) {
	var u unmet
	switch {
	case refusal == nil:
		return "", "", ""
	case errors.As(refusal, &u):
		return u.kind, u.name, ""
	case errors.Is(refusal, ErrCapacity):
		return NeedsImplementer, "", ""
	case errors.Is(refusal, ErrAuthority):
		return NeedsNumber, "", ""
	case errors.Is(refusal, ErrPaused):
		return NeedsResume, "", ""
	case errors.Is(refusal, ErrStale):
		return NeedsNewOrder, "", ""
	}
	return Unclear, "", refusal.Error()
}

// Where a ticket is that has started and is neither merged nor withdrawn.
const (
	Assigned  = "with its implementer"
	Asking    = "waiting for an answer" // WaitsFor is who was asked
	Submitted = "submitted"             // Stream is set once it was offered to the merge queue
	Refusal   = "not merged"            // Detail is the failure
	Again     = "returned"              // with its implementer once more, after the failure in Detail
	Halted    = "halted"                // Detail says what happened to its design
)

type TicketProgress struct {
	Attempt
	Title, State, Since, Detail string
	WaitsFor                    *Party  `json:",omitempty"`
	Stream                      string  `json:",omitempty"`
	Target                      *Target `json:",omitempty"` // nil if its start was never confirmed
}

func (s *Store) Tickets() ([]TicketProgress, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return s.tickets(tx)
}

func (s *Store) tickets(tx *sql.Tx) ([]TicketProgress, error) {
	open, err := unfinished(tx, map[string]bool{"landings": true, "waits": true}, `AND ticket IN `+ordinary+` AND ticket NOT IN (SELECT ticket FROM withdrawn)`)
	if err != nil {
		return nil, err
	}
	halted, err := affected(tx)
	if err != nil {
		return nil, err
	}
	var result []TicketProgress
	for _, u := range open {
		t := TicketProgress{Attempt: u.Attempt, State: Assigned, Since: u.Started, Stream: u.Stream, Target: u.Target}
		if t.Title, err = s.title(tx, t.Ticket); err != nil {
			return nil, err
		}
		if u.WaitingFor != 0 {
			m := Message{ID: u.WaitingFor}
			if err = tx.QueryRow(`SELECT recipient_home,recipient,sent FROM messages WHERE id=?`, m.ID).Scan(&m.recipient.Home, &m.recipient.ID, &m.Sent); err != nil {
				return nil, err
			}
			asked, err := s.party(tx, m.recipient)
			if err != nil {
				return nil, err
			}
			t.WaitsFor = &asked
			t.State, t.Since = Asking, m.Sent
		} else if u.Observation != nil {
			t.State, t.Detail = Refusal, u.Observation.Failure
			err = tx.QueryRow(`SELECT observed FROM landings WHERE ticket=? AND attempt=?`, t.Ticket, t.Number).Scan(&t.Since)
		} else if u.Receipt != nil {
			t.State, t.Since = Submitted, u.Receipt.Submitted
		} else if t.Number > 1 {
			t.State = Again
			err = tx.QueryRow(`SELECT json_extract(observation,'$.Failure') FROM landings WHERE ticket=? AND attempt=?`, t.Ticket, t.Number-1).Scan(&t.Detail)
		}
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(halted, func(a Affected) bool { return a.Ticket == t.Ticket }); i >= 0 {
			t.State = Halted
			if t.Detail, t.Since, err = changedDesigns(tx, halted[i]); err != nil {
				return nil, err
			}
		}
		result = append(result, t)
	}
	return result, nil
}

// changedDesigns is Affected.Change with names, and when it was decided.
func changedDesigns(tx *sql.Tx, a Affected) (what, since string, err error) {
	var parts []string
	for _, d := range a.designs {
		name, err := designName(tx, d.output)
		if err != nil {
			return "", "", err
		}
		parts = append(parts, `the design "`+name+`" `+d.what)
		if err = tx.QueryRow(`SELECT reviewed FROM planning_reviews WHERE output=? ORDER BY rowid DESC LIMIT 1`, d.output).Scan(&since); err != nil {
			return "", "", err
		}
	}
	return strings.Join(parts, ", "), since, nil
}

// Decision is something that To has to decide now. Kind is one of
//   - for the manager: Undecided or Held (an assignment of the architecture),
//     Designed or DesignHeld (a design), Halted (a ticket whose design changed;
//     Detail says how), Confirm (a ticket or stage that rests on an earlier
//     release; Detail says which of the two) and Unstaffed;
//   - for the coordinator: Assessable (a stage) and Refusal (a ticket);
//   - for whoever decides about a finding, named by its stage: the states of a
//     finding that have a decider. Detail is its condition.
type Decision struct{ To, Kind, Name, Detail, Since string }

// Decisions lists what is open, not what somebody was once told. What has been
// decided is no longer there.
func (s *Store) Decisions() ([]Decision, error) {
	claims, err := s.waitingClaims()
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var open []Decision
	assignments, err := s.assignments(tx)
	if err != nil {
		return nil, err
	}
	for _, a := range assignments {
		if slices.Contains([]string{Undecided, Held, Designed, DesignHeld}, a.State) {
			open = append(open, Decision{To: Manager, Kind: a.State, Name: a.Name, Since: a.Since})
		}
	}
	tickets, err := s.tickets(tx)
	if err != nil {
		return nil, err
	}
	for _, t := range tickets {
		if t.State == Halted {
			open = append(open, Decision{Manager, Halted, t.Title, t.Detail, t.Since})
		} else if t.State == Refusal {
			open = append(open, Decision{Coordinator, Refusal, t.Title, t.Detail, t.Since})
		}
	}
	earlier, err := list(tx, func(r *sql.Rows, d *Decision) error { return r.Scan(&d.Detail, &d.Name, &d.Since) },
		`SELECT kind,name,reviewed FROM `+unconfirmed+` ORDER BY kind,name`)
	if err != nil {
		return nil, err
	}
	for _, d := range earlier {
		d.To, d.Kind = Manager, Confirm
		if d.Detail == "ticket" {
			if d.Name, err = s.title(tx, d.Name); err != nil {
				return nil, err
			}
		}
		open = append(open, d)
	}
	var slots int
	if err = tx.QueryRow(`SELECT coalesce((SELECT slots FROM production_allowance),0)`).Scan(&slots); err != nil {
		return nil, err
	}
	// Any other refusal is a reason of its own. A pause hides which it is.
	if i := slices.IndexFunc(claims, func(c triedClaim) bool {
		return errors.Is(c.refusal, ErrAuthority) || errors.Is(c.refusal, ErrCapacity) || errors.Is(c.refusal, ErrPaused)
	}); slots == 0 && i >= 0 {
		open = append(open, Decision{To: Manager, Kind: Unstaffed, Since: claims[i].Recorded})
	}
	ripe, err := assessable(tx)
	if err != nil {
		return nil, err
	}
	for _, j := range ripe {
		d := Decision{To: Coordinator, Kind: Assessable, Name: j.Subject}
		if err = tx.QueryRow(`SELECT c.recorded FROM completions c JOIN tickets t USING(ticket) WHERE `+stageTickets(true, true)+` ORDER BY julianday(c.recorded) DESC LIMIT 1`, j.Subject, j.Design).Scan(&d.Since); err != nil {
			return nil, err
		}
		open = append(open, d)
	}
	_, findings, err := s.reviewed(tx)
	if err != nil {
		return nil, err
	}
	for _, f := range findings {
		if f.Decider != "" {
			open = append(open, Decision{f.Decider, f.State, f.Stage.Stage, f.Condition, f.Since})
		}
	}
	slices.SortStableFunc(open, func(a, b Decision) int { return -cmp.Compare(a.To, b.To) }) // the manager first
	return open, nil
}

// Duty is an assignment that a role has not finished, with names. A review
// with a Decision is the recheck of a correction.
type Duty struct {
	Owed
	Party
	Since    string
	WaitsFor *Party `json:",omitempty"` // whom it asked, if it stopped for an answer
}

// Duties names what Owed lists. Whether anybody works on it is Execution's.
func (s *Store) Duties() ([]Duty, error) {
	owed, err := s.Owed()
	if err != nil {
		return nil, err
	}
	var result []Duty
	for _, o := range owed {
		d := Duty{Owed: o}
		if d.Party, err = partyOf(s.db, o.Job); err != nil {
			return nil, err
		}
		switch o.Kind {
		case Architecture:
			d.About = o.Subject
		case Planning:
			if d.About, err = designName(s.db, o.Subject); err != nil {
				return nil, err
			}
		}
		if err = s.db.QueryRow(`SELECT coalesce((SELECT started FROM design_returns WHERE decision=?1),(SELECT started FROM planner_turns WHERE release=?1),
 (SELECT reviewed FROM design_reviews WHERE ref=?1),(SELECT c.recorded FROM finding_fixes f JOIN completions c USING(ticket) WHERE f.decision=?1),
 (SELECT reserved FROM initial_launches WHERE job=?2 AND not_started IS NULL),'')`, o.Decision, o.Job).Scan(&d.Since); err != nil {
			return nil, err
		}
		if o.Session != nil {
			if d.WaitsFor, err = s.asked(*o.Session); err != nil {
				return nil, err
			}
		}
		result = append(result, d)
	}
	return result, nil
}

// asked is whom a session wrote to last, if OwedAnswer says that it waits.
func (s *Store) asked(session project.Session) (*Party, error) {
	if open, err := s.OwedAnswer(session); err != nil || !open {
		return nil, err
	}
	var to project.Session
	if err := s.db.QueryRow(`SELECT recipient_home,recipient FROM messages WHERE sender_home=? AND sender=? AND reply_to IS NULL ORDER BY id DESC LIMIT 1`, session.Home, session.ID).Scan(&to.Home, &to.ID); err != nil {
		return nil, err
	}
	p, err := s.party(s.db, to)
	return &p, err
}

// Agent is a role that was started, whether it owes something or not.
type Agent struct {
	Job string
	Party
}

func (s *Store) Agents() ([]Agent, error) {
	jobs, err := strs(s.db, `SELECT job FROM initial_launches WHERE not_started IS NULL ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	var result []Agent
	for _, job := range jobs {
		p, err := partyOf(s.db, job)
		if err != nil {
			return nil, err
		}
		result = append(result, Agent{job, p})
	}
	return result, nil
}

// Due names the roles that FirstStarts lists.
func (s *Store) Due() ([]Party, error) {
	starts, err := s.FirstStarts()
	if err != nil {
		return nil, err
	}
	var result []Party
	for _, f := range starts {
		p, err := partyOf(s.db, f.Job)
		if err == nil && f.Kind == Planning {
			p.About, err = designName(s.db, f.Planning.Output)
		}
		if err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, nil
}

// Untaken are messages that a conversation has not taken, and the known reason.
type Untaken struct {
	To      Party
	Problem string
	Count   int
}

// Untaken leaves out what is only on its way. During a pause nothing is
// delivered, and that is no reason of its own.
func (s *Store) Untaken() ([]Untaken, error) {
	held, err := s.messages(`WHERE ` + pending + ` AND problem IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	var result []Untaken
	at := map[project.Session]int{}
	for _, m := range held {
		i, ok := at[m.recipient]
		if !ok {
			to, err := s.party(s.db, m.recipient)
			if err != nil {
				return nil, err
			}
			i = len(result)
			at[m.recipient], result = i, append(result, Untaken{To: to})
		}
		result[i].Problem = m.Problem
		result[i].Count++
	}
	return result, nil
}

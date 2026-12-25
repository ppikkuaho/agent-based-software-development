package work

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"time"

	"gui2/internal/project"
)

// What is under way, what waits, and who has to decide something now.

// What an order waits for. An empty kind means that it can start.
const (
	NeedsTicket      = "ticket" // Name is the title of a ticket that is not merged
	NeedsDesign      = "design" // Name is a stage whose design is not released
	NeedsImplementer = "implementer"
	NeedsNumber      = "number"  // how many implementers may work was not set, or is 0
	NeedsNewOrder    = "order"   // the order no longer fits the plan or design it was made from
	NeedsResume      = "resume"  // the project is paused
	Unclear          = "problem" // Detail has the error; it can contain a revision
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
	Orders    []OrderProgress // in the line in which they start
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
// started and that a current plan still has, or that needs none. A plan can drop
// an ordered ticket.
const orderedStillPlanned = `(SELECT rowid AS position,ticket,recorded FROM ticket_details d
 WHERE rowid=(SELECT max(rowid) FROM ticket_details WHERE ticket=d.ticket) AND ticket NOT IN (SELECT ticket FROM tickets UNION SELECT ticket FROM taken_back)
 AND (revision IN ` + orderedUndesigned + ` OR ticket IN (SELECT w.ticket FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan)))`

// waitingClaims leaves out the orders that no plan has any more.
func (s *Store) waitingClaims() ([]triedClaim, error) {
	planned, err := strs(s.db, `SELECT ticket FROM `+orderedStillPlanned)
	if err != nil {
		return nil, err
	}
	claims, err := s.tryClaims(nil)
	return slices.DeleteFunc(claims, func(c triedClaim) bool {
		return c.Revision != "" && !c.correction && !slices.Contains(planned, c.Ticket)
	}), err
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
	Submitted = "submitted"             // its change is in line for main
	Halted    = "halted"                // Detail says what happened to its design
)

type TicketProgress struct {
	Attempt
	Title, State, Since, Detail string
	WaitsFor                    *Party  `json:",omitempty"`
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

// WithImplementer says that nothing but its implementer keeps this attempt from
// going on. It is false for one that is not under way any more.
func (s *Store) WithImplementer(a Attempt) (bool, error) {
	all, err := s.Tickets()
	return slices.ContainsFunc(all, func(t TicketProgress) bool { return t.Attempt == a && t.State == Assigned }), err
}

func (s *Store) tickets(tx *sql.Tx) ([]TicketProgress, error) {
	open, err := underWay(tx)
	if err != nil {
		return nil, err
	}
	var result []TicketProgress
	for _, u := range open {
		t := TicketProgress{Attempt: u.Attempt, State: Assigned, Since: u.Started, Target: u.Target}
		if t.Title, err = s.title(tx, t.Ticket); err != nil {
			return nil, err
		}
		var submitted string
		var merging bool
		err = tx.QueryRow(`SELECT submitted,joined IS NOT NULL FROM merges WHERE ticket=? AND attempt=? AND outcome IS NULL`, t.Ticket, t.Number).Scan(&submitted, &merging)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if submitted != "" {
			t.State, t.Since = Submitted, submitted
		} else if u.WaitingFor != 0 {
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
		}
		h, err := halted(tx, t.Ticket)
		if err != nil {
			return nil, err
		}
		if h != nil && !merging { // A merge under way finishes.
			t.State, t.Since = Halted, h.since
			t.Detail = `the design "` + h.design + `" ` + map[string]string{"hold": "is held", "return": "was returned"}[h.decision]
		}
		result = append(result, t)
	}
	return result, nil
}

// Unstaffed is a Decision's kind: orders are ready and no implementer may start.
const Unstaffed = "slots"

// Decision is something that To has to decide now. Kind is one of
//   - for the manager: Undecided or Held (an assignment of the architecture),
//     Designed or DesignHeld (a design) and Unstaffed;
//   - for the coordinator: Assessable (a stage);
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
	tx, err := s.asking()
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
	var slots int
	if err = tx.QueryRow(`SELECT coalesce((SELECT slots FROM production_allowance),0)`).Scan(&slots); err != nil {
		return nil, err
	}
	// Any other refusal is a reason of its own. A pause hides which it is.
	claims = slices.DeleteFunc(claims, func(c triedClaim) bool {
		return !errors.Is(c.refusal, ErrAuthority) && !errors.Is(c.refusal, ErrCapacity) && !errors.Is(c.refusal, ErrPaused)
	})
	if slots == 0 && len(claims) > 0 {
		oldest := slices.MinFunc(claims, func(a, b triedClaim) int { return recordedAt(a.Recorded).Compare(recordedAt(b.Recorded)) })
		open = append(open, Decision{To: Manager, Kind: Unstaffed, Since: oldest.Recorded})
	}
	ripe, err := assessable(tx)
	if err != nil {
		return nil, err
	}
	for _, j := range ripe {
		d := Decision{To: Coordinator, Kind: Assessable, Name: j.Subject}
		if err = tx.QueryRow(`SELECT c.recorded FROM completions c JOIN tickets t USING(ticket) WHERE `+stageTickets+` ORDER BY julianday(c.recorded) DESC LIMIT 1`, j.Subject, j.Design).Scan(&d.Since); err != nil {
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

// moment reads a recorded time. Their text cannot be compared.
type moment struct{ *time.Time }

func (m moment) Scan(v any) error {
	text, _ := v.(string)
	if text == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, text)
	*m.Time = t
	return err
}

func recordedAt(text string) (t time.Time) {
	moment{&t}.Scan(text)
	return t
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
		if err = s.db.QueryRow(`SELECT coalesce((SELECT started FROM design_returns WHERE decision=?1),(SELECT started FROM planner_assignments WHERE release=?1),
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
	Session *project.Session // nil if its start was never confirmed
}

func (s *Store) Agents() ([]Agent, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	started, err := launches(tx)
	if err != nil {
		return nil, err
	}
	var result []Agent
	for _, l := range started {
		if l.NotStarted != "" {
			continue
		}
		p, err := partyOf(tx, l.Job)
		if err != nil {
			return nil, err
		}
		result = append(result, Agent{l.Job, p, l.Session})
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

// Untaken leaves out what is only on its way. During a pause a message
// begins no turn, and that is no reason of its own.
func (s *Store) Untaken() ([]Untaken, error) {
	held, err := s.messages(`WHERE ` + wakes + ` AND problem IS NOT NULL`)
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

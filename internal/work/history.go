package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"gui2/internal/project"
)

// History is what the records say about work done and under way: who did it and
// when. A zero time has not happened or is not stored, and JSON leaves it out.
// Sums are for whoever asks.
type History struct {
	Began                         time.Time `json:",omitzero"` // zero before production
	Assignments                   []AssignmentProgress
	Architectures, Designs, Plans []Step
	Decisions                     []DesignDecision
	Stages                        []StageHistory
	Tickets                       []TicketHistory
	Unordered                     int // planned tickets without any order
	Reviews                       []ReviewHistory
	Findings                      []FindingHistory
	Rechecks                      []RecheckHistory
	Merges                        []MergeHistory
	Conversations                 []Conversation
}

// Step is one version of an architecture, design or plan. Decided is the
// manager's first decision about it, for an architecture the last of the first
// decisions about its assignments.
type Step struct {
	Name                    string
	Started, Ended, Decided time.Time `json:",omitzero"`
	Unasked                 bool      // a new version that no record called for, so its start is not stored
	Replaced                bool      // by a later one, so a missing decision will not come
}

// DesignDecision is the manager's. Kind is Architecture or Design.
type DesignDecision struct {
	Kind, Name, Decision, Reason string
	When                         time.Time `json:",omitzero"`
}

type StageHistory struct {
	StageProgress
	First, Merged, Judged, Ended time.Time `json:",omitzero"` // Judged is its acceptance, Ended when it was closed
}

type TicketHistory struct {
	Ticket, Title      string
	Kind               string `json:",omitempty"` // empty if nobody said it
	Sensitive          *bool  `json:",omitempty"` // nil if not known
	Stages             []StageRef
	Correction         bool
	Ordered, Completed time.Time `json:",omitzero"`
	Merged             bool      // also if Completed is not stored
	Withdrawn          time.Time `json:",omitzero"`
	Why                string    // it was withdrawn
	Attempts           []AttemptHistory
	Questions          []Question
	ExpectedLines      *uint          `json:"-"` // of its order, once it was started; for the key figures
	FromTicket         string         `json:"-"` // the ticket that its order says it corrects; likewise
	Orders             []OrderVersion `json:"-"` // Ordered is the last; for the key figures
}

// OrderVersion is what an order said that a ticket has to wait for, from when
// until when: another version took its place, or it was taken back.
type OrderVersion struct {
	Recorded, Ended time.Time `json:"-"` // Ended is zero for one that still holds or was started
	Requires        []string
	RequiresStages  []StageRef
}

type AttemptHistory struct {
	Number                                int
	Started, Submitted, Offered, Observed time.Time `json:",omitzero"`
	Taken                                 time.Time `json:",omitzero"` // from its implementer, for another one
	Run                                   string    // the check it was submitted with
	Evidence                              string
	Refused                               bool `json:"-"` // judged and refused by the merge queue of an earlier build; now see Merges
	session                               *project.Session
}

// Question is a wait for an answer, until something was taken or the wait was over.
type Question struct {
	Asked, Answered time.Time `json:",omitzero"`
}

type ReviewHistory struct {
	Stage             StageRef
	Kind              string
	Started, Reported time.Time `json:",omitzero"`
	Findings          *int      `json:",omitempty"` // nil without a report

	status ReviewStatus
}

type FindingHistory struct {
	FindingProgress               // State is empty once a decision has ended it
	Disposition, Reason string    // the latest decision
	Reported, Decided   time.Time `json:",omitzero"` // Decided is the first decision
	FromTicket          string    `json:"-"`         // that the reviewer named; for the key figures
	Corrected           bool      `json:"-"`         // a correction was ordered and not withdrawn; likewise
	last                time.Time // of its decisions and rechecks
}

type RecheckHistory struct {
	Correction, Result string
	Merged, Recorded   time.Time `json:",omitzero"`
}

// Outside is who submitted a commit if it was no agent of the project. Earlier
// builds wrote it for every commit without a ticket.
const Outside = "outside"

// MergeHistory is one try to get a commit to main, also a refused one.
type MergeHistory struct {
	Ticket           string    `json:",omitempty"` // none for one of gui2 submit, by an agent or from outside
	Who              string    `json:"-"`          // the session that submitted it, or Outside; for the key figures
	Attempt          int       `json:",omitempty"`
	Submitted, Ended time.Time `json:",omitzero"`
	MergeAnswer                // Outcome is empty while nobody has looked at it
}

// Conversation is one session and what it was for. A recheck is in its
// reviewer's, every attempt in its implementer's.
type Conversation struct {
	Party
	Ticket  string           `json:",omitempty"` // of an implementer
	Began   time.Time        `json:",omitzero"`
	Session *project.Session // nil if its start was never confirmed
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

// History is asked of a snapshot, as it takes several looks.
func (s *Store) History() (h History, err error) {
	if h.Assignments, err = s.Progress(); err != nil {
		return h, err
	}
	for _, a := range h.Assignments {
		for _, p := range a.Stages {
			h.Stages = append(h.Stages, StageHistory{StageProgress: p})
		}
	}
	// Those of replaced designs that are closed. Progress leaves them out.
	earlier, err := s.stageRefs(`SELECT stage,revision FROM normal_coverage WHERE revision NOT IN ` + undesigned + ` GROUP BY stage,revision ORDER BY min(rowid)`)
	if err != nil {
		return h, err
	}
	for _, ref := range earlier {
		if slices.ContainsFunc(h.Stages, func(p StageHistory) bool { return p.StageRef == ref }) {
			continue
		}
		p, err := s.StageProgress(ref)
		if errors.Is(err, ErrStale) {
			continue // Its only tickets were withdrawn.
		}
		if err != nil {
			return h, err
		}
		p.Replaced = true
		h.Stages = append(h.Stages, StageHistory{StageProgress: p})
	}
	tx, err := s.db.Begin()
	if err != nil {
		return h, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT recorded FROM production_entry`).Scan(moment{&h.Began})
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	for _, read := range []func(*sql.Tx, *History) error{s.pastDirection, s.pastTickets, s.pastReviews, pastMerges, s.conversations} {
		if err = read(tx, &h); err != nil {
			return h, err
		}
	}
	return h, h.stageTimes()
}

func (s *Store) stageRefs(query string, args ...any) ([]StageRef, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return stageRefs(tx, query, args...)
}

func stageRefs(tx *sql.Tx, query string, args ...any) ([]StageRef, error) {
	return list(tx, func(r *sql.Rows, ref *StageRef) error { return r.Scan(&ref.Stage, &ref.Revision) }, query, args...)
}

func later(a *time.Time, b time.Time) {
	if b.After(*a) {
		*a = b
	}
}

func (h *History) stageTimes() error {
	for i := range h.Stages {
		p := &h.Stages[i]
		if err := (moment{&p.Judged}).Scan(p.Accepted); err != nil {
			return err
		}
		last := p.Judged
		unknown := false
		for _, t := range h.Tickets {
			if !slices.Contains(t.Stages, p.StageRef) {
				continue
			}
			later(&last, t.Completed)
			later(&last, t.Withdrawn)
			if !t.Correction && len(t.Attempts) > 0 && (p.First.IsZero() || t.Attempts[0].Started.Before(p.First)) {
				p.First = t.Attempts[0].Started
			}
			unknown = unknown || t.Merged && t.Completed.IsZero()
			// What was merged after the acceptance did not hold it up.
			if p.Judged.IsZero() || !t.Completed.After(p.Judged) {
				later(&p.Merged, t.Completed)
			}
		}
		open := p.StageProgress.Merged < p.Tickets || slices.ContainsFunc(p.Open, func(o OpenMatter) bool { return o.Kind == OpenTicket })
		if p.Judged.IsZero() && open || unknown {
			p.Merged = time.Time{}
		}
		for _, r := range h.Reviews {
			if r.status.covers(p.StageRef) {
				later(&last, r.Reported)
			}
		}
		for _, f := range h.Findings {
			if f.Stage == p.StageRef {
				later(&last, f.last)
			}
		}
		if p.State == Closed {
			p.Ended = last
		}
	}
	return nil
}

// pastDirection reads the architectures, designs and plans, and what the
// manager decided about them.
func (s *Store) pastDirection(tx *sql.Tx, h *History) (err error) {
	type offer struct {
		Step
		revision, previous string
		undecided          int
	}
	// An architecture is decided once each assignment new in it has a decision.
	const own = ` FROM design_assignments a LEFT JOIN design_reviews r ON r.rowid=(SELECT min(rowid) FROM design_reviews WHERE revision=a.revision AND assignment=a.assignment) WHERE a.revision=o.revision AND a.inherited IS NULL`
	offers, err := list(tx, func(r *sql.Rows, o *offer) error {
		return r.Scan(&o.revision, &o.previous, moment{&o.Ended}, moment{&o.Started}, &o.undecided, moment{&o.Decided}, &o.Replaced)
	}, `SELECT revision,previous,offered,coalesce(CASE WHEN previous='' THEN (SELECT reserved FROM initial_launches WHERE job=o.job AND not_started IS NULL)
  ELSE (SELECT reviewed FROM design_reviews WHERE revision=o.previous AND decision='return' AND julianday(reviewed)<=julianday(o.offered) ORDER BY rowid DESC LIMIT 1) END,''),
 (SELECT count(*)-count(r.ref)`+own+`),coalesce((SELECT r.reviewed`+own+` ORDER BY julianday(r.reviewed) DESC LIMIT 1),''),
 EXISTS(SELECT 1 FROM architecture_offers n WHERE n.previous=o.revision) FROM architecture_offers o ORDER BY rowid`)
	if err != nil {
		return err
	}
	for _, o := range offers {
		o.Unasked = o.Started.IsZero()
		if o.undecided > 0 {
			o.Decided = time.Time{}
		}
		h.Architectures = append(h.Architectures, o.Step)
	}
	// The architect's work until its first offer, or since the latest return.
	var since time.Time
	if err = tx.QueryRow(`SELECT coalesce(CASE WHEN NOT EXISTS(SELECT 1 FROM architecture_offers) THEN (SELECT l.reserved FROM initial_launches l JOIN production_entry e ON l.job=e.architecture WHERE not_started IS NULL)
 ELSE (SELECT r.reviewed FROM ` + currentOffer + ` o JOIN design_state a USING(revision) JOIN design_reviews r ON r.ref=a.review WHERE r.decision='return' ORDER BY r.rowid DESC LIMIT 1) END,'')`).Scan(moment{&since}); err != nil {
		return err
	}
	if !since.IsZero() {
		h.Architectures = append(h.Architectures, Step{Started: since})
	}

	type design struct{ review, output string }
	designs, err := list(tx, func(r *sql.Rows, d *struct {
		design
		Step
	}) error {
		return r.Scan(&d.review, &d.Name, moment{&d.Started}, moment{&d.Ended}, &d.output, moment{&d.Decided})
	}, `SELECT review,assignment,began,coalesce(json_extract(receipt,'$.Offered'),''),coalesce(json_extract(receipt,'$.Output'),''),
 coalesce((SELECT reviewed FROM planning_reviews WHERE output=json_extract(receipt,'$.Output') ORDER BY rowid LIMIT 1),'') FROM (
 SELECT s.review,s.assignment,s.started AS began,coalesce((SELECT prior FROM design_returns WHERE review=s.review ORDER BY rowid LIMIT 1),s.finished) AS receipt FROM design_starts s
 UNION ALL SELECT b.review,s.assignment,b.started,coalesce((SELECT prior FROM design_returns n WHERE n.review=b.review AND n.rowid>b.rowid ORDER BY n.rowid LIMIT 1),s.finished) FROM design_returns b JOIN design_starts s USING(review))
 ORDER BY julianday(began)`)
	if err != nil {
		return err
	}
	for _, d := range designs {
		h.Designs = append(h.Designs, d.Step)
	}

	type plan struct {
		Step
		output string
	}
	plans, err := list(tx, func(r *sql.Rows, p *plan) error {
		return r.Scan(&p.output, moment{&p.Started}, moment{&p.Ended}, &p.Unasked)
	}, `SELECT r.output,iif(coalesce(p.previous,'')='',a.started,''),coalesce(p.recorded,''),coalesce(p.previous,'')<>''
 FROM planner_assignments a JOIN planning_reviews r ON r.ref=a.release LEFT JOIN plans p USING(job) ORDER BY 4,a.rowid,p.rowid`)
	if err != nil {
		return err
	}
	for _, p := range plans {
		if p.Name, err = designName(tx, p.output); err != nil {
			return err
		}
		h.Plans = append(h.Plans, p.Step)
	}

	h.Decisions, err = list(tx, func(r *sql.Rows, d *DesignDecision) error {
		return r.Scan(&d.Kind, &d.Name, &d.Decision, &d.Reason, moment{&d.When})
	}, `SELECT '`+Architecture+`',assignment,decision,reason,reviewed FROM design_reviews
 UNION ALL SELECT '`+Design+`',d.assignment,p.decision,p.reason,p.reviewed FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source`)
	return err
}

func (s *Store) pastTickets(tx *sql.Tx, h *History) (err error) {
	h.Tickets, err = list(tx, func(r *sql.Rows, t *TicketHistory) error {
		return r.Scan(&t.Ticket, moment{&t.Ordered}, &t.Correction, &t.Merged, moment{&t.Completed}, moment{&t.Withdrawn}, &t.Why, &t.ExpectedLines, &t.FromTicket)
	}, `SELECT t.ticket,coalesce(f.ordered,(SELECT d.recorded FROM normal_claims c JOIN ticket_details d ON d.revision=c.detail WHERE c.ticket=t.ticket),''),f.ticket IS NOT NULL,
 t.completed IS NOT NULL,coalesce(c.recorded,''),coalesce(w.recorded,''),coalesce(w.reason,''),json_extract(t.details,'$.ExpectedLines'),coalesce(json_extract(t.details,'$.FromTicket'),'')
 FROM tickets t LEFT JOIN finding_fixes f USING(ticket) LEFT JOIN completions c USING(ticket) LEFT JOIN started_decisions w ON w.ticket=t.ticket AND w.decision='withdraw'
 WHERE t.ticket NOT IN `+superseded+` ORDER BY coalesce((SELECT min(rowid) FROM attempts WHERE ticket=t.ticket),1e18),t.rowid`)
	if err != nil {
		return err
	}
	waiting, err := list(tx, func(r *sql.Rows, t *TicketHistory) error { return r.Scan(&t.Ticket, moment{&t.Ordered}) },
		`SELECT ticket,recorded FROM `+orderedStillPlanned+` ORDER BY position`)
	if err != nil {
		return err
	}
	h.Tickets = append(h.Tickets, waiting...)
	if err = tx.QueryRow(`SELECT count(DISTINCT w.ticket) FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan
 WHERE w.ticket NOT IN (SELECT ticket FROM tickets) AND w.ticket NOT IN (SELECT ticket FROM ticket_details)`).Scan(&h.Unordered); err != nil {
		return err
	}
	for i := range h.Tickets {
		t := &h.Tickets[i]
		said, err := s.described(tx, t.Ticket)
		if err != nil {
			return err
		}
		t.Title, t.Kind, t.Sensitive = said.Title, said.Kind, said.Sensitive
		if t.Correction {
			t.Kind = repair
		}
		if t.Orders, err = s.orderVersions(tx, *t); err != nil {
			return err
		}
		t.Stages, err = stageRefs(tx, `SELECT stage,revision FROM normal_coverage WHERE ticket=?1
 UNION SELECT c.stage,c.revision FROM finding_fixes f JOIN tickets t USING(ticket) JOIN normal_coverage c ON c.release_key=t.stage AND c.revision=t.revision WHERE t.ticket=?1
 UNION SELECT w.stage,w.output FROM plan_waits w JOIN effective_plans p ON p.revision=w.plan WHERE w.ticket=?1 AND w.ticket NOT IN (SELECT ticket FROM tickets)`, t.Ticket)
		if err != nil {
			return err
		}
		if t.Attempts, err = pastAttempts(tx, t.Ticket); err != nil {
			return err
		}
		if t.Questions, err = questions(tx, *t); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) orderVersions(tx *sql.Tx, t TicketHistory) ([]OrderVersion, error) {
	if t.Correction {
		return []OrderVersion{{Recorded: t.Ordered}}, nil // It has one, which waits for nothing.
	}
	return list(tx, func(r *sql.Rows, v *OrderVersion) error {
		var revision string
		if err := r.Scan(&revision, moment{&v.Recorded}, moment{&v.Ended}); err != nil {
			return err
		}
		text, err := s.project.Revision(revision)
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(text), v)
	}, `SELECT revision,d.recorded,coalesce(b.recorded,lead(d.recorded) OVER (ORDER BY d.rowid),'') FROM ticket_details d LEFT JOIN orders_taken_back b USING(revision)
 WHERE ticket=? ORDER BY d.rowid`, t.Ticket)
}

func pastAttempts(tx *sql.Tx, ticket string) ([]AttemptHistory, error) {
	return list(tx, func(r *sql.Rows, a *AttemptHistory) error {
		var observation, home, id sql.NullString
		err := r.Scan(&a.Number, moment{&a.Started}, moment{&a.Submitted}, &a.Run, moment{&a.Offered}, moment{&a.Observed}, moment{&a.Taken}, &observation, &home, &id)
		if err == nil && observation.Valid {
			var o struct {
				Observation
				Failure string // of the earlier build
			}
			err = json.Unmarshal([]byte(observation.String), &o)
			a.Evidence = o.Evidence
			a.Refused = o.Failure != "" && !strings.HasPrefix(o.Evidence, "infrastructure:")
		}
		if id.Valid {
			a.session = &project.Session{Home: home.String, ID: id.String}
		}
		return err
	}, `SELECT attempt,a.started,coalesce(a.submitted,''),coalesce(json_extract(a.submission,'$.Run'),''),coalesce(l.started,''),coalesce(l.observed,''),coalesce(k.recorded,''),l.observation,x.home,x.session
 FROM attempts a LEFT JOIN landings l USING(ticket,attempt) LEFT JOIN targets x USING(ticket,attempt) LEFT JOIN taken k USING(ticket,attempt) WHERE a.ticket=? ORDER BY attempt`, ticket)
}

func pastMerges(tx *sql.Tx, h *History) (err error) {
	h.Merges, err = list(tx, func(r *sql.Rows, m *MergeHistory) error {
		var result string
		err := r.Scan(&m.Who, &m.Ticket, &m.Attempt, moment{&m.Submitted}, moment{&m.Ended}, &result)
		if err == nil {
			err = json.Unmarshal([]byte(result), &m.MergeAnswer)
		}
		return err
	}, `SELECT who,coalesce(ticket,''),coalesce(attempt,0),submitted,coalesce(ended,''),coalesce(result,json_object('Commit',revision)) FROM merges ORDER BY id`)
	return err
}

// questions joins waits that overlap, so that no moment counts twice. A wait
// ends with the attempt, also if no answer came.
func questions(tx *sql.Tx, t TicketHistory) ([]Question, error) {
	type wait struct {
		Question
		attempt int
	}
	waits, err := list(tx, func(r *sql.Rows, w *wait) error {
		return r.Scan(&w.attempt, moment{&w.Asked}, moment{&w.Answered})
	}, `SELECT attempt,registered,coalesce(`+news+`,'')
 FROM waits w WHERE ticket=? ORDER BY julianday(registered)`, t.Ticket)
	if err != nil {
		return nil, err
	}
	var result []Question
	for _, w := range waits {
		i := slices.IndexFunc(t.Attempts, func(a AttemptHistory) bool { return a.Number == w.attempt })
		for _, end := range []time.Time{t.Attempts[i].Submitted, t.Attempts[i].Taken, t.Withdrawn} {
			if !end.IsZero() && (w.Answered.IsZero() || end.Before(w.Answered)) {
				w.Answered = end
			}
		}
		if !w.Answered.IsZero() && w.Answered.Before(w.Asked) {
			w.Answered = w.Asked // The answer was there before the wait.
		}
		if n := len(result); n > 0 {
			before := result[n-1].Answered
			switch {
			case before.IsZero() || !w.Answered.IsZero() && !w.Answered.After(before):
				w.Answered = w.Asked // within the one before
			case w.Asked.Before(before):
				w.Asked = before
			}
		}
		result = append(result, w.Question)
	}
	return result, nil
}

func (s *Store) pastReviews(tx *sql.Tx, h *History) error {
	reviews, err := reviewJobs(tx)
	if err != nil {
		return err
	}
	for _, r := range reviews {
		p := ReviewHistory{Stage: r.StageRef, Kind: r.Kind, status: r}
		if err = (moment{&p.Started}).Scan(r.Reserved); err != nil {
			return err
		}
		if r.Report != nil {
			if err = tx.QueryRow(`SELECT recorded,findings FROM review_reports WHERE job=?`, r.Job).Scan(moment{&p.Reported}, &p.Findings); err != nil {
				return err
			}
		}
		h.Reviews = append(h.Reviews, p)
		if p.Findings == nil {
			continue
		}
		for n := range *p.Findings {
			f, err := s.pastFinding(tx, FindingProgress{FindingRef: FindingRef{r.Report.Revision, n + 1}, Stage: r.StageRef, Review: r.Kind, Since: r.Report.Recorded})
			if err != nil {
				return err
			}
			f.Reported = p.Reported
			h.Findings = append(h.Findings, f)
		}
	}
	// A correction whose decision was replaced is not rechecked any more.
	h.Rechecks, err = list(tx, func(r *sql.Rows, k *RecheckHistory) error {
		return r.Scan(&k.Correction, moment{&k.Merged}, &k.Result, moment{&k.Recorded})
	}, `SELECT json_extract(t.details,'$.Title'),c.recorded,coalesce(k.result,''),coalesce(k.recorded,'') FROM finding_fixes f JOIN tickets t USING(ticket) JOIN completions c USING(ticket)
 LEFT JOIN finding_rechecks k USING(decision) WHERE k.decision IS NOT NULL OR NOT EXISTS(SELECT 1 FROM finding_decisions n WHERE n.previous=f.decision) ORDER BY f.rowid`)
	return err
}

func (s *Store) pastFinding(tx *sql.Tx, p FindingProgress) (f FindingHistory, err error) {
	if err = s.findingState(tx, &p); err != nil {
		return f, err
	}
	_, text, err := s.finding(p.FindingRef)
	if err != nil {
		return f, err
	}
	f.FindingProgress, f.Condition, f.FromTicket = p, text.Condition, text.FromTicket
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_fixes x JOIN finding_decisions d ON d.revision=x.decision
 WHERE d.report=? AND d.number=? AND x.ticket NOT IN (SELECT ticket FROM withdrawn) AND x.ticket NOT IN `+superseded+`)`, p.Report, p.Number).Scan(&f.Corrected); err != nil {
		return f, err
	}
	if f.CorrectionTicket != "" {
		if f.Correction, err = s.title(tx, f.CorrectionTicket); err != nil {
			return f, err
		}
	}
	decisions, err := list(tx, func(r *sql.Rows, d *struct {
		revision, disposition string
		when, checked         time.Time
	}) error {
		return r.Scan(&d.revision, &d.disposition, moment{&d.when}, moment{&d.checked})
	}, `SELECT d.revision,d.disposition,d.recorded,coalesce(k.recorded,'') FROM finding_decisions d LEFT JOIN finding_rechecks k ON k.decision=d.revision WHERE report=? AND number=? ORDER BY d.rowid`, p.Report, p.Number)
	if err != nil || len(decisions) == 0 {
		return f, err
	}
	f.Decided = decisions[0].when
	for _, d := range decisions {
		later(&f.last, d.when)
		later(&f.last, d.checked)
		f.Disposition = d.disposition
	}
	raw, err := s.project.Revision(decisions[len(decisions)-1].revision)
	if err != nil {
		return f, err
	}
	var d FindingDecision
	err = json.Unmarshal([]byte(raw), &d)
	f.Reason = d.Reason
	return f, err
}

// conversations leaves out a launch that certainly did not start.
func (s *Store) conversations(tx *sql.Tx, h *History) error {
	launched, err := launches(tx)
	if err != nil {
		return err
	}
	for _, l := range launched {
		if l.NotStarted != "" {
			continue
		}
		c := Conversation{Session: l.Session}
		if err = (moment{&c.Began}).Scan(l.Reserved); err != nil {
			return err
		}
		if c.Party, err = partyOf(tx, l.Job); err != nil {
			return err
		}
		if c.Role == Proposer {
			if err = tx.QueryRow(`SELECT name FROM interface_comparisons WHERE ? IN (first_call,second_call)`, l.Job).Scan(&c.About); err != nil {
				return err
			}
		}
		h.Conversations = append(h.Conversations, c)
	}
	for _, t := range h.Tickets {
		var seen []project.Session
		for _, a := range t.Attempts {
			if a.session != nil {
				if slices.Contains(seen, *a.session) {
					continue
				}
				seen = append(seen, *a.session)
			}
			h.Conversations = append(h.Conversations, Conversation{Party{Implementer, t.Title}, t.Ticket, a.Started, a.session})
		}
	}
	return nil
}

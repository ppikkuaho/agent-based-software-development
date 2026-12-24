package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gui2/internal/project"
)

const (
	FunctionalQA = "functional-qa"
	CodeReview   = "code-review"
)

// The acceptance itself makes both jobs due. There is no separate enqueue
// that a crash can lose and no review status that can block admission.
type ReviewJob struct {
	StageVersion
	Job, Kind, Accepted string
}

type ReviewStatus struct {
	ReviewJob
	Reserved string         `json:",omitempty"`
	Reviewer string         `json:",omitempty"`
	Report   *ReviewReceipt `json:",omitempty"`
	// Only for the QA that small stages of a design share. The job is that of
	// the one accepted last.
	Also   []string `json:",omitempty"` // the others it covers
	ToCome []string `json:",omitempty"` // it does not begin before these are accepted
}

func (r ReviewStatus) covers(ref StageRef) bool {
	return r.StageRef == ref || r.Revision == ref.Revision && slices.Contains(r.Also, ref.Stage)
}

type ReviewReceipt struct{ Job, Revision, Recorded string }

type Finding struct {
	Condition, Evidence, Consequence, ProposedChange string
	FromTicket                                       string `json:",omitempty"` // empty if the reviewer cannot say
}

type ReviewReport struct {
	ReviewJob
	Examined, Checks, Evidence, Gaps, Conclusion Lines
	Findings                                     []Finding `json:",omitempty"`
}

const reviewSchema = `
CREATE TABLE IF NOT EXISTS code_requests (
 job TEXT PRIMARY KEY NOT NULL, stage TEXT NOT NULL, revision TEXT NOT NULL,
 integrated TEXT NOT NULL, publication TEXT NOT NULL, assignment TEXT NOT NULL, requested TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS review_reports (
 job TEXT PRIMARY KEY NOT NULL, launch TEXT NOT NULL UNIQUE REFERENCES initial_launches(evidence),
 revision TEXT NOT NULL UNIQUE, recorded TEXT NOT NULL, findings INTEGER NOT NULL
);`

func requiredReviews() []string { return []string{FunctionalQA, CodeReview} }

func reviewJob(ref StageVersion, kind, accepted string) ReviewJob {
	return ReviewJob{StageVersion: ref, Job: kind + ":" + stageKey(ref.StageRef), Kind: kind, Accepted: accepted}
}

// A manager can request an independent look at a published version before
// or after acceptance. It never substitutes for the acceptance-derived pair.
type CodeRequest struct {
	StageVersion
	Key, Assignment string
}

func (s *Store) RequestCode(manager project.Session, request CodeRequest, mainline []string) (ReviewJob, error) {
	if manager != s.project.Manager {
		return ReviewJob{}, ErrAuthority
	}
	if !completeRefs(request.Key, request.Stage, request.Revision, request.IntegratedVersion, request.Assignment) {
		return ReviewJob{}, ErrChanged
	}
	job := ReviewJob{StageVersion: request.StageVersion, Job: CodeReview + ":request:" + request.Key, Kind: CodeReview}
	ref, err := s.project.Retain(request.Assignment)
	if err != nil {
		return ReviewJob{}, err
	}
	err = s.change(func(tx *sql.Tx) error {
		if _, err := normalReview(tx, job.StageRef); err != nil {
			return err
		}
		if len(mainline) == 0 || mainline[0] != job.IntegratedVersion {
			return ErrStale
		}
		_, err := tx.Exec(`INSERT INTO code_requests(job,stage,revision,integrated,publication,assignment,requested) VALUES(?,?,?,?,?,?,?) ON CONFLICT(job) DO NOTHING`, job.Job, job.Stage, job.Revision, job.IntegratedVersion, job.IntegratedVersion, ref, now())
		if err != nil {
			return err
		}
		stored, err := reviewRequest(tx, job)
		if errors.Is(err, ErrStale) || err == nil && stored != ref {
			return ErrChanged
		}
		return err
	})
	if err != nil {
		return ReviewJob{}, err
	}
	return job, nil
}

func reviewRequest(q queryer, job ReviewJob) (string, error) {
	var ref string
	err := q.QueryRow(`SELECT assignment FROM code_requests WHERE job=? AND stage=? AND revision=? AND integrated=?`, job.Job, job.Stage, job.Revision, job.IntegratedVersion).Scan(&ref)
	if errors.Is(err, sql.ErrNoRows) || job.Kind != CodeReview {
		return "", ErrStale
	}
	return ref, err
}

func reviewJobs(tx *sql.Tx) ([]ReviewStatus, error) {
	rows, err := tx.Query(`SELECT DISTINCT c.stage,c.revision,a.integrated,a.accepted,'' AS job FROM normal_coverage c
 JOIN acceptances a ON a.stage=c.release_key AND a.revision=c.revision
 UNION ALL SELECT stage,revision,integrated,'',job FROM code_requests ORDER BY 1,2,5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ReviewStatus
	for rows.Next() {
		var v StageVersion
		var accepted, requested string
		if err = rows.Scan(&v.Stage, &v.Revision, &v.IntegratedVersion, &accepted, &requested); err != nil {
			return nil, err
		}
		kinds := requiredReviews()
		if requested != "" {
			kinds = []string{CodeReview}
		}
		for _, kind := range kinds {
			status := ReviewStatus{ReviewJob: reviewJob(v, kind, accepted)}
			if requested != "" {
				status.Job = requested
			} else if kind == FunctionalQA {
				if own, err := shareQA(tx, &status); err != nil {
					return nil, err
				} else if !own {
					continue
				}
			}
			err = tx.QueryRow(`SELECT reserved,coalesce(session,'') FROM initial_launches WHERE job=? AND not_started IS NULL`, status.Job).Scan(&status.Reserved, &status.Reviewer)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if status.Reviewer != "" {
				status.Report, err = reviewReceipt(tx, status.Job)
				if err != nil {
					return nil, err
				}
			}
			result = append(result, status)
		}
	}
	return result, rows.Err()
}

// shareQA fills in what the QA of a small stage covers and waits for. It is
// false if a small stage accepted later has the QA. One that has started keeps
// what it covers, and a stage accepted after that begins the next.
func shareQA(tx *sql.Tx, r *ReviewStatus) (bool, error) {
	type stage struct {
		name               string
		accepted, launched bool
	}
	small, err := list(tx, func(r *sql.Rows, x *stage) error { return r.Scan(&x.name, &x.accepted, &x.launched) },
		`SELECT j.value,a.stage IS NOT NULL,EXISTS(SELECT 1 FROM initial_launches WHERE job=?2||a.stage AND not_started IS NULL)
 FROM (SELECT finished AS receipt FROM design_starts WHERE json_extract(finished,'$.Output')=?1 UNION ALL SELECT prior FROM design_returns WHERE output=?1) d
 JOIN json_each(d.receipt,'$.Small') j LEFT JOIN acceptances a ON a.revision=?1 AND a.stage='design:'||?1||':'||j.value ORDER BY a.rowid NULLS LAST`, r.Revision, FunctionalQA+":")
	i := slices.IndexFunc(small, func(x stage) bool { return x.name == r.Stage })
	if err != nil || i < 0 {
		return true, err
	}
	for _, x := range small[:i] {
		if r.Also = append(r.Also, x.name); x.launched {
			r.Also = nil
		}
	}
	if own := small[i].launched || i == len(small)-1; own || small[i+1].accepted {
		return own, nil
	}
	// Nothing more comes of a design that is not the current one. On hold it
	// still is: a release or a return ends that.
	start, err := planningSource(tx, DesignReview{Revision: r.Revision, Assignment: "planning-" + r.Revision})
	if err == nil {
		err = checkDesignRelease(tx, start)
	}
	if errors.Is(err, ErrStale) {
		var held bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM `+currentOffer+` JOIN design_state a USING(revision) JOIN design_reviews r ON r.ref=a.review
 WHERE a.assignment=? AND a.basis=? AND r.decision='hold')`, start.ID, start.Basis).Scan(&held); err != nil || !held {
			return true, err
		}
	}
	for _, x := range small[i+1:] {
		r.ToCome = append(r.ToCome, x.name)
	}
	return true, err
}

// checkReviewJob returns the stages that the job covers, its own as the last. A
// request cannot imply acceptance or authorize a different version.
func checkReviewJob(tx *sql.Tx, job ReviewJob) ([]StageRef, error) {
	if !slices.Contains(requiredReviews(), job.Kind) {
		return nil, ErrAuthority
	}
	if _, err := normalReview(tx, job.StageRef); err != nil {
		return nil, err
	}
	if job.Accepted == "" {
		_, err := reviewRequest(tx, job)
		return []StageRef{job.StageRef}, err
	}
	reviews, err := reviewJobs(tx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(reviews, func(r ReviewStatus) bool { return r.ReviewJob == job && len(r.ToCome) == 0 })
	if i < 0 {
		return nil, ErrStale
	}
	var stages []StageRef
	for _, name := range reviews[i].Also {
		stages = append(stages, StageRef{name, job.Revision})
	}
	return append(stages, job.StageRef), nil
}

type ReviewInput struct {
	ReviewJob
	AssignmentRevision, Assignment, DesignBasis string
	Criteria, Design, Trace                     string
	Tickets                                     []string
	Architecture                                string `json:",omitempty"`
	Request                                     string `json:",omitempty"`
	// Only if the assignment changed after the stage's design was released:
	// how to print the one it was released under. The owner approved the words.
	AssignmentWhenDesigned string             `json:",omitempty"`
	ChangesSinceDesigned   []AssignmentChange `json:",omitempty"`
}

// Like a proposal call, the runner receives the verified input and the
// reservation uses the same job, not a reconstruction of its materials.
type ReviewCall struct{ input ReviewInput }

func (c ReviewCall) Input() ReviewInput { return c.input }

// Give reviewers original material before any implementation account. The
// stage query supplies ticket, report and publication evidence separately.
// Mainline is the published history up to the version under review.
func (s *Store) PrepareReview(job ReviewJob, mainline []string) (ReviewCall, error) {
	if len(mainline) == 0 || mainline[0] != job.IntegratedVersion {
		return ReviewCall{}, ErrStale
	}
	var current direction
	var stages []StageRef
	if err := s.change(func(tx *sql.Tx) error {
		var err error
		if stages, err = checkReviewJob(tx, job); err != nil {
			return err
		}
		if current, err = s.direction(tx, job.Revision); err != nil {
			return err
		}
		var reserved, paused bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches WHERE job=? AND not_started IS NULL),paused FROM project_control`, job.Job).Scan(&reserved, &paused); err != nil {
			return err
		}
		if reserved {
			return ErrReserved
		}
		if paused {
			return ErrPaused
		}
		return nil
	}); err != nil {
		return ReviewCall{}, err
	}
	v, err := s.Stage(job.Stage, job.Revision)
	if err != nil {
		return ReviewCall{}, err
	}
	raw, err := s.project.Revision(job.Revision)
	if err != nil {
		return ReviewCall{}, err
	}
	var d FunctionalDesign
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return ReviewCall{}, err
	}
	// Follow the accepted output back to the release the designer saw.
	// A later offer or hold must not substitute today's design. The original
	// requirement is the assignment in force.
	in := ReviewInput{ReviewJob: job, AssignmentRevision: current.inForce, Design: d.Design, Trace: d.Trace}
	if job.Accepted == "" {
		ref, err := reviewRequest(s.db, job)
		if err != nil {
			return ReviewCall{}, err
		}
		if !mergeAsked(ref, job) { // else the order says it all
			if in.Request, err = s.project.Revision(ref); err != nil {
				return ReviewCall{}, err
			}
		}
		if in.Criteria, err = d.criteria(job.Stage); err != nil {
			return ReviewCall{}, err
		}
	} else {
		in.Criteria = v.Acceptance.Criteria
	}
	var architecture, basis string
	direct := v.Release.undesigned()
	if direct { // It was made for no architecture, so the newest counts.
		err = s.db.QueryRow(`SELECT revision,'' FROM `+currentOffer).Scan(&architecture, &basis)
	} else {
		err = s.db.QueryRow(`SELECT r.revision,a.basis FROM design_reviews r
 JOIN design_assignments a USING(revision,assignment)
 JOIN architecture_offers o USING(revision) JOIN production_entry e ON e.architecture=o.job
 WHERE r.ref=? AND r.decision='release'`, d.Review).Scan(&architecture, &basis)
	}
	if err != nil {
		return ReviewCall{}, err
	}
	tickets := v.Tickets
	if len(stages) > 1 {
		var criteria []string
		tickets = nil
		for _, ref := range stages {
			one, err := s.Stage(ref.Stage, ref.Revision)
			if err != nil {
				return ReviewCall{}, err
			}
			criteria = append(criteria, ref.Stage+": "+one.Acceptance.Criteria)
			tickets = append(tickets, one.Tickets...)
		}
		in.Criteria = strings.Join(criteria, "\n")
	}
	for _, ticket := range tickets {
		// A stage goes on while a review of an earlier version waits. Two stages can share a ticket.
		if slices.Contains(in.Tickets, ticket.Order.Ticket) || !slices.ContainsFunc(ticket.Attempts, func(a AttemptEvidence) bool {
			return a.Observation != nil && slices.Contains(mainline, a.Observation.Combined)
		}) {
			continue
		}
		if ticket.Order.BeforeAcceptance != nil {
			in.Tickets = append(in.Tickets, ticket.Order.Ticket)
			continue
		}
		// The stages of one job are of one design, so any of them says it.
		i := slices.IndexFunc(ticket.Order.Planned.Coverage, func(c OrderStage) bool { return slices.Contains(stages, c.StageRef) })
		if i < 0 || !direct && ticket.Order.Planned.Coverage[i].Architecture != architecture {
			return ReviewCall{}, ErrChanged
		}
		in.Tickets = append(in.Tickets, ticket.Order.Ticket)
	}
	if in.Assignment, err = s.project.Revision(in.AssignmentRevision); err != nil {
		return ReviewCall{}, fmt.Errorf("review project assignment: %w", err)
	}
	if len(current.since) != 0 {
		in.AssignmentWhenDesigned = fmt.Sprintf("gui2 architecture read %s %s prints it.", s.project.Workspace, current.since[0].Previous)
		in.ChangesSinceDesigned = current.since
	}
	if !direct {
		if in.DesignBasis, err = s.project.Revision(basis); err != nil {
			return ReviewCall{}, fmt.Errorf("review design assignment: %w", err)
		}
	}
	if job.Kind == CodeReview {
		manifest, err := s.project.Revision(architecture)
		if err != nil {
			return ReviewCall{}, err
		}
		var draft ArchitectureDraft
		if err = json.Unmarshal([]byte(manifest), &draft); err != nil {
			return ReviewCall{}, err
		}
		in.Architecture = draft.Architecture
	}
	return ReviewCall{in}, nil
}

// TakeReview starts the review with the assignment its input was made from.
func (s *Store) TakeReview(call ReviewCall, evidence string) (Reservation, error) {
	job := call.input.ReviewJob
	return s.reserveLaunch(job.Job, evidence, func(tx *sql.Tx) error {
		_, err := checkReviewJob(tx, job)
		return err
	})
}

func reviewReceipt(q queryer, job string) (*ReviewReceipt, error) {
	r := ReviewReceipt{Job: job}
	err := q.QueryRow(`SELECT revision,recorded FROM review_reports WHERE job=?`, job).Scan(&r.Revision, &r.Recorded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func reviewer(q queryer, actor project.Session, job ReviewJob) (string, error) {
	var evidence string
	err := q.QueryRow(`SELECT evidence FROM initial_launches WHERE job=? AND home=? AND session=?`, job.Job, actor.Home, actor.ID).Scan(&evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrAuthority
	}
	return evidence, err
}

// checkFromTicket accepts the ticket that a fault came from: none, or one that
// has started and is not withdrawn, for this stage if one is given.
func checkFromTicket(tx *sql.Tx, ticket string, of StageRef) error {
	if ticket == "" {
		return nil
	}
	names, err := list(tx, func(r *sql.Rows, name *string) error { return r.Scan(name) },
		`SELECT ticket FROM tickets t WHERE ticket IN (SELECT ticket FROM attempts) AND ticket NOT IN (SELECT ticket FROM withdrawn)
 AND (?='' OR `+stageTickets+`) ORDER BY ticket`, of.Stage, of.Stage, of.Revision)
	if err == nil && !slices.Contains(names, ticket) {
		err = fmt.Errorf("FromTicket %q cannot be meant; leave it out or use one of: %s", ticket, strings.Join(names, ", "))
	}
	return err
}

// Keep an in-flight report even during a pause. One immutable receipt per
// reviewer job, not a finding disposition or evidence of a later recheck.
func (s *Store) RecordReview(actor project.Session, report ReviewReport) (ReviewReceipt, error) {
	job := report.ReviewJob
	if _, err := reviewer(s.db, actor, job); err != nil {
		return ReviewReceipt{}, err
	}
	if len(report.Findings) == 0 && !completeRefs(string(report.Evidence)) {
		return ReviewReceipt{}, errors.New("review evidence required")
	}
	// These supply the sources of a linked correction. The proposed
	// implementation is advice, not a prerequisite for reporting the issue.
	for i, f := range report.Findings {
		if !completeRefs(f.Condition, f.Evidence, f.Consequence) {
			return ReviewReceipt{}, fmt.Errorf("incomplete finding %d", i+1)
		}
	}
	data, err := json.Marshal(report)
	if err != nil {
		return ReviewReceipt{}, err
	}
	revision, err := s.project.Retain(string(data))
	if err != nil {
		return ReviewReceipt{}, err
	}
	var result ReviewReceipt
	err = s.change(func(tx *sql.Tx) error {
		stages, err := checkReviewJob(tx, job)
		if err != nil {
			return err
		}
		launch, err := reviewer(tx, actor, job)
		if err != nil {
			return err
		}
		prior, err := reviewReceipt(tx, job.Job)
		if err != nil {
			return err
		}
		if prior != nil {
			if prior.Revision != revision {
				return ErrChanged
			}
			result = *prior
			return nil
		}
		for i, f := range report.Findings {
			var refused error
			if !slices.ContainsFunc(stages, func(ref StageRef) bool {
				err := checkFromTicket(tx, f.FromTicket, ref)
				refused = errors.Join(refused, err)
				return err == nil
			}) {
				return fmt.Errorf("finding %d: %w", i+1, refused)
			}
		}
		result = ReviewReceipt{job.Job, revision, now()}
		_, err = tx.Exec(`INSERT INTO review_reports(job,launch,revision,recorded,findings) VALUES(?,?,?,?,?)`, job.Job, launch, revision, result.Recorded, len(report.Findings))
		return err
	})
	if err != nil {
		return ReviewReceipt{}, err
	}
	return result, nil
}

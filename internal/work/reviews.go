package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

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
}

type ReviewReceipt struct{ Job, Revision, Recorded string }

type Finding struct{ Condition, Evidence, Consequence, ProposedChange string }

type ReviewReport struct {
	ReviewJob
	Examined, Checks, Evidence, Gaps, Conclusion string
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
		publication, err := reviewPublication(tx, job.StageVersion, mainline)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO code_requests(job,stage,revision,integrated,publication,assignment,requested) VALUES(?,?,?,?,?,?,?) ON CONFLICT(job) DO NOTHING`, job.Job, job.Stage, job.Revision, job.IntegratedVersion, publication, ref, now())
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

// Unlike acceptance, a requested review needs only some published work
// of this stage on the verified mainline at the version under review.
func reviewPublication(tx *sql.Tx, v StageVersion, mainline []string) (string, error) {
	if len(mainline) == 0 || mainline[0] != v.IntegratedVersion {
		return "", ErrStale
	}
	rows, err := tx.Query(`SELECT json_extract(l.observation,'$.Combined') FROM normal_coverage c JOIN landings l USING(ticket)
 WHERE c.stage=? AND c.revision=? AND json_extract(l.observation,'$.Failure')='' ORDER BY l.rowid`, v.Stage, v.Revision)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var version string
		if err = rows.Scan(&version); err != nil {
			return "", err
		}
		if slices.Contains(mainline, version) {
			return version, nil
		}
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%w: no publication of this stage in requested version", ErrDependency)
}

func reviewRequest(q queryer, job ReviewJob) (string, error) {
	var ref string
	err := q.QueryRow(`SELECT assignment FROM code_requests WHERE job=? AND stage=? AND revision=? AND integrated=?`, job.Job, job.Stage, job.Revision, job.IntegratedVersion).Scan(&ref)
	if errors.Is(err, sql.ErrNoRows) || job.Kind != CodeReview {
		return "", ErrStale
	}
	return ref, err
}

func reviewJobs(tx *sql.Tx, haveReports, haveRequests bool) ([]ReviewStatus, error) {
	query := `SELECT DISTINCT c.stage,c.revision,a.integrated,a.accepted,'' AS job FROM normal_coverage c
 JOIN acceptances a ON a.stage=c.release_key AND a.revision=c.revision`
	if haveRequests {
		query += ` UNION ALL SELECT stage,revision,integrated,'',job FROM code_requests`
	}
	rows, err := tx.Query(query + ` ORDER BY 1,2,5`)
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
			}
			err = tx.QueryRow(`SELECT reserved,coalesce(session,'') FROM initial_launches WHERE job=? AND not_started IS NULL`, status.Job).Scan(&status.Reserved, &status.Reviewer)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if haveReports && status.Reviewer != "" {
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

// A request cannot imply acceptance or authorize a different version.
func checkReviewJob(tx *sql.Tx, job ReviewJob) error {
	if !slices.Contains(requiredReviews(), job.Kind) {
		return ErrAuthority
	}
	if _, err := normalReview(tx, job.StageRef); err != nil {
		return err
	}
	if job.Accepted == "" {
		_, err := reviewRequest(tx, job)
		return err
	}
	a, err := acceptance(tx, StageRef{stageKey(job.StageRef), job.Revision})
	if err != nil {
		return err
	}
	if a == nil || job != reviewJob(StageVersion{job.StageRef, a.IntegratedVersion}, job.Kind, a.Accepted) {
		return ErrStale
	}
	return nil
}

type ReviewInput struct {
	ReviewJob
	AssignmentRevision, Assignment, DesignBasis string
	Criteria, Design, Trace                     string
	Tickets                                     []string
	Architecture                                string `json:",omitempty"`
	Request                                     string `json:",omitempty"`
	// Only if the assignment changed after the stage's design was released.
	AssignmentWhenDesigned *DesignedUnder     `json:",omitempty"`
	ChangesSinceDesigned   []AssignmentChange `json:",omitempty"`
}

type DesignedUnder struct{ AssignmentRevision, Assignment string }

// Like a proposal call, the runner receives the verified input and the
// reservation uses the same job, not a reconstruction of its materials.
type ReviewCall struct {
	input ReviewInput
	direction
}

func (c ReviewCall) Input() ReviewInput { return c.input }

// Give reviewers original material before any implementation account. The
// stage query supplies ticket, report and publication evidence separately.
// Mainline is the published history up to the version under review.
func (s *Store) PrepareReview(job ReviewJob, mainline []string) (ReviewCall, error) {
	if len(mainline) == 0 || mainline[0] != job.IntegratedVersion {
		return ReviewCall{}, ErrStale
	}
	var current direction
	if err := s.change(func(tx *sql.Tx) error {
		if err := checkReviewJob(tx, job); err != nil {
			return err
		}
		var err error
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
	v, err := Stage(s.project, job.Stage, job.Revision)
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
		if ref != job.Revision { // else the merge asked, and the order says it all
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
	direct := v.Release.Review == job.Revision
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
	for _, ticket := range v.Tickets {
		// A stage goes on while a review of an earlier version waits.
		if !slices.ContainsFunc(ticket.Attempts, func(a AttemptEvidence) bool {
			return a.Observation != nil && a.Observation.Failure == "" && slices.Contains(mainline, a.Observation.Combined)
		}) {
			continue
		}
		if ticket.Order.BeforeAcceptance != nil {
			in.Tickets = append(in.Tickets, ticket.Order.Ticket)
			continue
		}
		stage, _, err := stageObligations(ticket.Order, job.StageRef)
		if err != nil {
			return ReviewCall{}, err
		}
		if !direct && stage.Architecture != architecture {
			return ReviewCall{}, ErrChanged
		}
		in.Tickets = append(in.Tickets, ticket.Order.Ticket)
	}
	if in.Assignment, err = s.project.Revision(in.AssignmentRevision); err != nil {
		return ReviewCall{}, fmt.Errorf("review project assignment: %w", err)
	}
	if len(current.since) != 0 {
		under := DesignedUnder{AssignmentRevision: current.since[0].Previous}
		if under.Assignment, err = s.project.Revision(under.AssignmentRevision); err != nil {
			return ReviewCall{}, fmt.Errorf("assignment when designed: %w", err)
		}
		in.AssignmentWhenDesigned, in.ChangesSinceDesigned = &under, current.since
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
	return ReviewCall{in, current}, nil
}

// TakeReview refuses an input made before the direction changed. The next look
// makes a new one.
func (s *Store) TakeReview(call ReviewCall, evidence string) (Reservation, error) {
	job := call.input.ReviewJob
	return s.reserveLaunch(job.Job, evidence, func(tx *sql.Tx) error {
		if err := checkReviewJob(tx, job); err != nil {
			return err
		}
		current, err := s.direction(tx, job.Revision)
		if err == nil && !reflect.DeepEqual(current, call.direction) {
			err = fmt.Errorf("%w: the project's assignment has changed", ErrStale)
		}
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

// Keep an in-flight report even during a pause. One immutable receipt per
// reviewer job, not a finding disposition or evidence of a later recheck.
func (s *Store) RecordReview(actor project.Session, report ReviewReport) (ReviewReceipt, error) {
	job := report.ReviewJob
	if _, err := reviewer(s.db, actor, job); err != nil {
		return ReviewReceipt{}, err
	}
	if len(report.Findings) == 0 && !completeRefs(report.Evidence) {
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
		if err := checkReviewJob(tx, job); err != nil {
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
		result = ReviewReceipt{job.Job, revision, now()}
		_, err = tx.Exec(`INSERT INTO review_reports(job,launch,revision,recorded,findings) VALUES(?,?,?,?,?)`, job.Job, launch, revision, result.Recorded, len(report.Findings))
		return err
	})
	if err != nil {
		return ReviewReceipt{}, err
	}
	return result, nil
}

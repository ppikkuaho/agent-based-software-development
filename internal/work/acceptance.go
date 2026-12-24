package work

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gui2/internal/project"
)

// A dependency on the capability is not a dependency on one ticket.
type StageRef struct{ Stage, Revision string }

// This is an explicit assisted judgment, not a result inferred from checks.
// Criteria and Evidence refer to retained material. Assessor identifies the
// outside session performing the coordinator's duty, not a new role grant.
type Assessment struct {
	StageRef
	IntegratedVersion, Criteria, Evidence, Assessor string
}

type Acceptance struct {
	Assessment
	Relay    project.Session
	Accepted string
}

const acceptanceSchema = `
CREATE TABLE IF NOT EXISTS acceptances (
 stage TEXT NOT NULL, revision TEXT NOT NULL, integrated TEXT NOT NULL,
 criteria TEXT NOT NULL, evidence TEXT NOT NULL, assessor TEXT NOT NULL,
 relay_home TEXT NOT NULL, relay_id TEXT NOT NULL, accepted TEXT NOT NULL,
 PRIMARY KEY(stage,revision), FOREIGN KEY(stage,revision) REFERENCES releases(stage,revision)
);`

func acceptance(tx queryer, ref StageRef) (*Acceptance, error) {
	a := Acceptance{Assessment: Assessment{StageRef: ref}}
	err := tx.QueryRow(`SELECT integrated,criteria,evidence,assessor,relay_home,relay_id,accepted FROM acceptances WHERE stage=? AND revision=?`, ref.Stage, ref.Revision).Scan(&a.IntegratedVersion, &a.Criteria, &a.Evidence, &a.Assessor, &a.Relay.Home, &a.Relay.ID, &a.Accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

type StageVersion struct {
	StageRef
	IntegratedVersion string
}

type Coverage struct {
	Prerequisites []StageVersion
	Version       string
	Publications  map[string]string
}

// AcceptPrepared records the manager's relay against the exact publications
// Integration verified in the assessed version. Recheck that set inside the
// transaction: no new or unfinished order may slip into the assessment.
func (s *Store) AcceptPrepared(manager project.Session, a Assessment, covered Coverage) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	for _, field := range []string{a.Stage, a.Revision, a.IntegratedVersion, a.Criteria, a.Evidence, a.Assessor} {
		if strings.TrimSpace(field) == "" {
			return errors.New("stage, revision, integrated version, criteria, evidence and assisted assessor required")
		}
	}
	return s.change(func(tx *sql.Tx) error {
		if err := preparedStage(tx, a.Stage, a.Revision); err != nil {
			return err
		}
		old, err := acceptance(tx, a.StageRef)
		if err != nil {
			return err
		}
		if old != nil {
			if old.Assessment != a {
				return ErrChanged
			}
			return nil
		}
		if _, err = active(tx); err != nil {
			return err
		}
		if err = current(tx, a.Stage, a.Revision); err != nil {
			return err
		}
		if covered.Version != a.IntegratedVersion {
			return errors.New("different assessment version")
		}
		if err = checkPublications(tx, a.StageRef, covered.Publications, false); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO acceptances(stage,revision,integrated,criteria,evidence,assessor,relay_home,relay_id,accepted) VALUES(?,?,?,?,?,?,?,?,?)`, a.Stage, a.Revision, a.IntegratedVersion, a.Criteria, a.Evidence, a.Assessor, manager.Home, manager.ID, now())
		return err
	})
}

// The stage view and the transactional publication check must select
// the same tickets, including coverage shared across designs.
func stageTickets(normal, haveFixes bool) string {
	if normal {
		selection := `EXISTS(SELECT 1 FROM normal_coverage c WHERE (c.ticket=t.ticket OR (c.release_key=t.stage AND c.revision=t.revision)) AND c.stage=? AND c.revision=?)
 AND t.ticket NOT IN (SELECT ticket FROM withdrawn)`
		// A withdrawn, never started early fix is not a delivery obligation.
		if haveFixes {
			selection += ` AND NOT (json_type(t.details,'$.BeforeAcceptance') IS NOT NULL AND
 NOT EXISTS(SELECT 1 FROM attempts WHERE ticket=t.ticket) AND EXISTS(
 SELECT 1 FROM finding_fixes f JOIN finding_decisions d ON d.previous=f.decision WHERE f.ticket=t.ticket))`
		}
		return selection
	}
	return "t.stage=? AND t.revision=?"
}

func checkPublications(tx *sql.Tx, ref StageRef, covered map[string]string, normal bool) error {
	rows, err := tx.Query(`SELECT ticket,completed,(SELECT max(attempt) FROM attempts a WHERE a.ticket=t.ticket) FROM tickets t WHERE `+stageTickets(normal, true), ref.Stage, ref.Revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var ticket string
		var done sql.NullString
		var attempt sql.NullInt64
		if err = rows.Scan(&ticket, &done, &attempt); err != nil {
			return err
		}
		if !done.Valid || !attempt.Valid {
			return fmt.Errorf("ticket %s lacks completion evidence", ticket)
		}
		l, err := landing(tx, Attempt{ticket, int(attempt.Int64)})
		if err != nil {
			return err
		}
		if l.Observation == nil || l.Observation.Failure != "" || covered[ticket] != l.Observation.Combined {
			return fmt.Errorf("ticket %s publication not verified in assessed version", ticket)
		}
		n++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n == 0 || n != len(covered) {
		return errors.New("assessment does not cover the stage")
	}
	return nil
}

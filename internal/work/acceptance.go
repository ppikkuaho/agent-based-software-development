package work

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"gui2/internal/project"
)

// A dependency on the capability is not a dependency on one ticket.
type StageRef struct{ Stage, Revision string }

// This is an explicit judgment, not a result inferred from checks. Criteria
// refers to retained material. Assessor is the coordinator's session.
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

// The stage view and the check of an acceptance select the same tickets,
// including coverage shared across designs.
// A withdrawn, never started early fix is not a delivery obligation.
const stageTickets = `EXISTS(SELECT 1 FROM normal_coverage c WHERE (c.ticket=t.ticket OR (c.release_key=t.stage AND c.revision=t.revision)) AND c.stage=? AND c.revision=?)
 AND t.ticket NOT IN (SELECT ticket FROM withdrawn) AND NOT (json_type(t.details,'$.BeforeAcceptance') IS NOT NULL AND t.ticket IN ` + superseded + `)`

// checkPublications says whether that history contains every ticket of the stage.
func checkPublications(tx *sql.Tx, ref StageRef, mainline []string) error {
	rows, err := tx.Query(`SELECT ticket,completed IS NOT NULL,(SELECT coalesce(max(attempt),0) FROM attempts a WHERE a.ticket=t.ticket) FROM tickets t WHERE `+stageTickets, ref.Stage, ref.Revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var last Attempt
		var done bool
		if err = rows.Scan(&last.Ticket, &done, &last.Number); err != nil {
			return err
		}
		if !done {
			return fmt.Errorf("ticket %s lacks completion evidence", last.Ticket)
		}
		l, err := landing(tx, last)
		if err != nil {
			return err
		}
		if l.Observation == nil || !slices.Contains(mainline, l.Observation.Combined) {
			return fmt.Errorf("assessed version does not contain ticket %s", last.Ticket)
		}
	}
	return rows.Err()
}

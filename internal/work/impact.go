package work

import (
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"gui2/internal/project"
)

// ImpactReview confirms that the identified orders remain applicable after
// a hold and recheck of the same functional output. It does not amend them.
type ImpactReview struct {
	Plan, Previous, Evidence string
	Orders                   map[string]string // ticket -> immutable detail revision or linked fix decision
	Prerequisites            map[string]string `json:",omitempty"` // stage -> accepted mainline version, dependency use only
}

const impactSchema = `
CREATE TABLE IF NOT EXISTS claim_reviews (
 ref TEXT PRIMARY KEY NOT NULL, plan TEXT NOT NULL REFERENCES plans(revision),
 previous TEXT NOT NULL REFERENCES planning_reviews(ref),
 review TEXT NOT NULL REFERENCES planning_reviews(ref), recorded TEXT NOT NULL, stages TEXT NOT NULL,
 UNIQUE(previous,review)
);
CREATE TABLE IF NOT EXISTS prerequisite_reviews (
 stage TEXT NOT NULL, revision TEXT NOT NULL, review TEXT NOT NULL REFERENCES planning_reviews(ref),
 ref TEXT NOT NULL, recorded TEXT NOT NULL, PRIMARY KEY(stage,revision,review),
 FOREIGN KEY(stage,revision) REFERENCES acceptances(stage,revision)
);`

const impactRecorded = `SELECT EXISTS(SELECT 1 FROM claim_reviews WHERE ref=?1
 UNION ALL SELECT 1 FROM prerequisite_reviews WHERE ref=?1)`

// resting lists the started tickets with the release of their design that each
// one rests on. Accepted stages retain their old release and judgment. They are
// neither candidates for renewal nor a veto on independent work.
const resting = `(SELECT c.revision AS output,r.review,c.ticket,n.detail,c.stage FROM normal_coverage c
  JOIN normal_claims n USING(ticket) JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision
  WHERE c.ticket NOT IN (SELECT ticket FROM withdrawn) AND NOT EXISTS(SELECT 1 FROM acceptances a WHERE a.stage=r.stage AND a.revision=r.revision)
 UNION ALL SELECT f.revision,f.review,f.ticket,f.decision,NULL FROM fix_authority f JOIN tickets t USING(ticket)
  WHERE t.completed IS NULL AND f.ticket NOT IN (SELECT ticket FROM withdrawn) AND f.ticket IN (SELECT ticket FROM attempts))`

// unconfirmed lists the tickets and accepted stages that rest on an earlier
// release of a design than the one its current plan was compared with.
const unconfirmed = `(WITH released AS (SELECT v.ref,v.output,v.reviewed,p.revision AS plan FROM effective_plans p JOIN planner_turns t USING(job)
  JOIN planning_reviews v ON v.ref=t.release WHERE p.job NOT IN (SELECT job FROM open_planning)
  AND NOT EXISTS(SELECT 1 FROM planning_reviews n WHERE n.output=v.output AND n.rowid>v.rowid))
 SELECT v.ref,v.plan,v.reviewed,'ticket' AS kind,x.ticket AS name FROM released v JOIN ` + resting + ` x ON x.output=v.output AND x.review<>v.ref
 UNION SELECT v.ref,v.plan,v.reviewed,'stage',c.stage FROM released v JOIN normal_coverage c ON c.revision=v.output
  JOIN releases r ON r.stage=c.release_key AND r.revision=c.revision AND r.review<>v.ref JOIN acceptances a ON a.stage=r.stage AND a.revision=r.revision
  WHERE NOT EXISTS(SELECT 1 FROM prerequisite_reviews q WHERE q.stage=r.stage AND q.revision=r.revision AND q.review=v.ref))`

// ConfirmImpact is a manager decision, not a side effect of recording a plan.
// A prior receipt can be read again but never reinstates obsolete authority.
func (s *Store) ConfirmImpact(actor project.Session, decision ImpactReview) (string, error) {
	if actor != s.project.Manager {
		return "", ErrAuthority
	}
	if len(decision.Orders)+len(decision.Prerequisites) == 0 || strings.TrimSpace(decision.Evidence) == "" || !completeRefs(decision.Plan, decision.Previous) {
		return "", ErrChanged
	}
	data, err := json.Marshal(decision)
	if err != nil {
		return "", err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return "", err
	}
	var exists bool
	if err = s.db.QueryRow(impactRecorded, ref).Scan(&exists); err != nil || exists {
		return ref, err
	}
	raw, err := s.project.Revision(decision.Plan)
	if err != nil {
		return "", err
	}
	var plan ImplementationPlan
	if err = json.Unmarshal([]byte(raw), &plan); err != nil {
		return "", err
	}
	if plan.Previous == "" || plan.Release == decision.Previous {
		return "", ErrStale
	}
	if _, err = s.PlannerInput(plan.PlanningRequest); err != nil {
		return "", err
	}
	if _, err = s.project.Revision(decision.Previous); err != nil {
		return "", err
	}
	for _, detail := range decision.Orders {
		if _, err = s.project.Revision(detail); err != nil {
			return "", err
		}
	}
	err = s.change(func(tx *sql.Tx) error {
		if err := tx.QueryRow(impactRecorded, ref).Scan(&exists); err != nil || exists {
			return err
		}
		if _, err := productionRoom(tx); err != nil {
			return err
		}
		if err := checkCurrentPlanning(tx, plan.PlanningRequest); err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM effective_plans WHERE job=? AND revision=?)`, plan.Job, decision.Plan).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrStale
		}
		// A manager may confirm an unaffected prerequisite independently of
		// any pending orders. Do not rewrite its acceptance or release, or
		// authorize new work on the accepted stage.
		for stage, version := range decision.Prerequisites {
			key := stageKey(StageRef{stage, plan.Output})
			result, err := tx.Exec(`INSERT INTO prerequisite_reviews(stage,revision,review,ref,recorded)
    SELECT a.stage,a.revision,?,?,? FROM acceptances a JOIN releases r USING(stage,revision)
    WHERE a.stage=? AND a.revision=? AND a.integrated=? AND r.review=?
    ON CONFLICT DO NOTHING`, plan.Release, ref, now(), key, plan.Output, version, decision.Previous)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrStale
			}
		}
		if len(decision.Orders) == 0 {
			return nil
		}
		// preserveClaims rejects any change to a started ticket's implementation
		// basis and coverage when the planner records a revision. Verify the
		// manager saw every affected claim, including intervening starts.
		rows, err := tx.Query(`SELECT ticket,detail,stage FROM `+resting+` WHERE output=? AND review=?`, plan.Output, decision.Previous)
		if err != nil {
			return err
		}
		defer rows.Close()
		affected := map[string]string{}
		stages := map[string]bool{}
		var fixes []string
		for rows.Next() {
			var ticket, detail string
			var stage sql.NullString
			if err = rows.Scan(&ticket, &detail, &stage); err != nil {
				return err
			}
			if stage.Valid {
				stages[stage.String] = true
			} else {
				fixes = append(fixes, detail)
			}
			affected[ticket] = detail
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if !maps.Equal(affected, decision.Orders) {
			return ErrStale
		}
		names, err := json.Marshal(slices.Sorted(maps.Keys(stages)))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO claim_reviews(ref,plan,previous,review,recorded,stages) VALUES(?,?,?,?,?,?)`, ref, decision.Plan, decision.Previous, plan.Release, now(), string(names)); err != nil {
			return err
		}
		for _, fix := range fixes {
			if _, err = tx.Exec(`INSERT INTO fix_impacts(decision,ref) VALUES(?,?)`, fix, ref); err != nil {
				return err
			}
		}
		// Use exactly the compared set, even if a completed ticket contributes
		// to both an accepted stage and an unaccepted one.
		for stage := range stages {
			key := stageKey(StageRef{Stage: stage, Revision: plan.Output})
			if _, err = tx.Exec(`UPDATE releases SET review=? WHERE stage=? AND revision=? AND review=?`, plan.Release, key, plan.Output, decision.Previous); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return ref, nil
}

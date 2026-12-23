package work_test

import (
	"errors"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Leave QA open when the parent goes on to deliver dependent work.
func checkIndependentReviews(t *testing.T, p project.Project, s *work.Store, accepted work.Acceptance) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	jobs := func() map[string]work.ReviewStatus {
		t.Helper()
		inv, err := work.Inspect(p)
		must(err)
		if len(inv.Reviews) != 2 {
			t.Fatal(inv.Reviews)
		}
		result := map[string]work.ReviewStatus{}
		for _, job := range inv.Reviews {
			if job.StageRef != accepted.StageRef || job.Accepted != accepted.Accepted || job.IntegratedVersion != accepted.IntegratedVersion {
				t.Fatal(job)
			}
			result[job.Kind] = job
		}
		return result
	}
	pair := jobs()
	qa, code := pair[work.FunctionalQA].ReviewJob, pair[work.CodeReview].ReviewJob
	mainline := []string{accepted.IntegratedVersion, "published-I", "published-T"}
	qaCall, err := s.PrepareReview(qa, mainline)
	input := qaCall.Input()
	must(err)
	if input.Criteria != accepted.Criteria || input.Architecture != "" || len(input.Tickets) != 2 || input.Trace != "map" {
		t.Fatal(input)
	}
	codeCall, err := s.PrepareReview(code, mainline)
	input = codeCall.Input()
	must(err)
	if input.Architecture != "read notes" {
		t.Fatal(input)
	}
	for _, source := range []work.ReviewInput{qaCall.Input(), codeCall.Input()} {
		original, err := p.Revision(source.AssignmentRevision)
		must(err)
		if original != "Preserve every line, including a final line without a newline. Example: a\nb" || source.Assignment != original || source.DesignBasis != "reader input" || source.Design != "reader design" {
			t.Fatal("wrong source for independent comparison", source)
		}
	}
	stale := code
	stale.IntegratedVersion = "unreviewed"
	if _, err = s.PrepareReview(stale, []string{stale.IntegratedVersion}); !errors.Is(err, work.ErrStale) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, true))
	if _, err = s.TakeReview(qaCall, t.TempDir()); !errors.Is(err, work.ErrPaused) {
		t.Fatal("pause after preparation", err)
	}
	must(s.Pause(p.Manager, false))
	a, err := s.TakeReview(qaCall, t.TempDir())
	must(err)
	if _, err = s.TakeReview(qaCall, t.TempDir()); !errors.Is(err, work.ErrReserved) {
		t.Fatal(err)
	}
	b, err := s.TakeReview(codeCall, t.TempDir())
	must(err)
	qaActor := project.Session{Home: p.Manager.Home, ID: "qa"}
	codeActor := project.Session{Home: p.Manager.Home, ID: "code"}
	must(s.AttachInitial(a, qaActor))
	if err = s.AttachInitial(b, qaActor); err == nil {
		t.Fatal("same session took both reviews")
	}
	must(s.AttachInitial(b, codeActor))
	report := work.ReviewReport{ReviewJob: code, Examined: "reader", Checks: "compared index and reader", Evidence: "two independent line scanners", Gaps: "large files", Conclusion: "discrepancy", Findings: []work.Finding{{Condition: "same line counts", Evidence: "index omits final unterminated line", Consequence: "cannot locate last line"}}}
	if _, err = s.RecordReview(qaActor, report); !errors.Is(err, work.ErrAuthority) {
		t.Fatal(err)
	}
	if _, err = s.RecordReview(codeActor, work.ReviewReport{ReviewJob: code}); err == nil {
		t.Fatal("review job alone counted as evidence")
	}
	must(s.Pause(p.Manager, true))
	report.Findings = append(report.Findings, work.Finding{Condition: "reader behavior matches approved design", Evidence: "ambiguous encoding", Consequence: "lost accents", ProposedChange: "clarify requirement"})
	receipt, err := s.RecordReview(codeActor, report)
	must(err)
	again, err := s.RecordReview(codeActor, report)
	must(err)
	if receipt != again {
		t.Fatal("duplicate report")
	}
	report.Conclusion = "withdrawn"
	if _, err = s.RecordReview(codeActor, report); !errors.Is(err, work.ErrChanged) {
		t.Fatal(err)
	}
	must(s.Pause(p.Manager, false))
	pair = jobs()
	if pair[work.FunctionalQA].Report != nil || pair[work.FunctionalQA].Reviewer != qaActor.ID || pair[work.CodeReview].Report == nil || *pair[work.CodeReview].Report != receipt {
		t.Fatal(pair)
	}
	t.Run("finding decisions", func(t *testing.T) { checkFindingDecisions(t, p, s, receipt) })
}

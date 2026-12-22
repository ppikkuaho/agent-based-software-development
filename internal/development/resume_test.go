package development

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A fetched infrastructure exit can precede check.exit. A stopped collector
// must not strand the checkout, or let a different job clear the request.
func TestFetchedInfrastructureExit(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no pool client in this offline exercise
	c := GoCheck{Runs: t.TempDir()}
	dir := filepath.Join(c.Runs, "run-1")
	stage := filepath.Join(dir, "stage-1")
	id := "dir-stage-1-abcd-gui2-check-261222-200001-abcd"
	job := filepath.Join(stage, "offload-jobs", id)
	if err := os.MkdirAll(job, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := request{Stage: stage, Result: Result{Run: "run-1", Revision: "rev", Log: filepath.Join(dir, "transport.log"), Storage: &Storage{}}}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "key"), data)
	write(r.Log, []byte("offload: "+id+" on desktop\n"))
	write(filepath.Join(job, "exit"), []byte("2\n"))
	for _, repo := range []string{"other", stage} {
		meta, err := json.Marshal(struct {
			ID, Repo string
			Argv     []string
		}{id, repo, r.checkArgs()})
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(job, "meta.json"), meta)
		_, found, err := c.interrupted("key", "rev")
		if !found || err == nil {
			t.Fatal("expected unavailable or unresolved", found, err)
		}
		result, err := c.Result(r.Run)
		if repo != stage && err == nil {
			t.Fatal("foreign job cleared the request")
		}
		if repo == stage && (err != nil || result.Outcome != "unavailable" || !result.Recovered) {
			t.Fatal("terminal job still blocks a repaired check", result, err)
		}
	}
	if _, found, err := c.interrupted("key", "rev"); found || err != nil {
		t.Fatal("completed check rediscovered", found, err)
	}
}

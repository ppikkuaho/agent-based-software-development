package development

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// interrupted repeats the request that was recorded under "check-key".
func interrupted(c GoCheck) (Result, bool, error) {
	r, err := c.pending("check-key", "rev")
	if r == nil || err != nil {
		return Result{}, false, err
	}
	return c.resume(context.Background(), r)
}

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
	write(filepath.Join(dir, "check-key"), data)
	write(filepath.Join(dir, "check.sh"), []byte(checkScript))
	write(r.Log, []byte("offload: "+id+" on desktop\n"))
	write(filepath.Join(job, "exit"), []byte("2\n"))
	for _, repo := range []string{"other", stage} {
		meta, err := json.Marshal(struct {
			ID, Repo string
			Argv     []string
		}{id, repo, r.args(checkScript)})
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(job, "meta.json"), meta)
		_, found, err := interrupted(c)
		if !found || err == nil {
			t.Fatal("expected unavailable or unresolved", found, err)
		}
		result, err := c.Result(r.Run)
		if repo != stage && (err != nil || result.Outcome != "unfinished") {
			t.Fatal("foreign job cleared the request")
		}
		if repo == stage && (err != nil || result.Outcome != "unavailable" || !result.Recovered) {
			t.Fatal("terminal job still blocks a repaired check", result, err)
		}
	}
	if _, found, err := interrupted(c); found || err != nil {
		t.Fatal("completed check rediscovered", found, err)
	}
}

// A lost client can leave a job that ended without a verdict, or only part
// of its files. The first must free the checkout for a new check, even with
// a changed SDK; the second must wait for the rest. The infrastructure exit
// above needs no such distinction.
func TestFetchedJobWithoutVerdict(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no pool client in this offline exercise
	const id = "dir-stage-1-abcd-gui2-check-261222-200001-abcd"
	receipt := map[string]string{"out/inputs.sha256": "inputs", "out/environment": id + "\nlaptop\n", "out/phase": "test"}
	with := func(files map[string]string) map[string]string {
		all := maps.Clone(receipt)
		maps.Copy(all, files)
		return all
	}
	for name, tc := range map[string]struct {
		files map[string]string // a trailing slash is an empty directory
		said  string            // offload's last line, before the destination
		ended bool
	}{
		"stopped before the check":    {map[string]string{"exit": "1", "out/": ""}, "", true},
		"log cut off":                 {with(map[string]string{"exit": "0", "out/check.exit": "0", "out/test.log": `{"Action":"start","Package":"p"}`}), "", true},
		"removed by the scheduler":    {nil, "removed", true},
		"output could not be packed":  {map[string]string{"exit": "1"}, "completed", true},
		"output not unpacked, exit 1": {map[string]string{"exit": "1"}, "", false},
		"output not unpacked, exit 0": {map[string]string{"exit": "0"}, "", false},
		"exit not written":            {nil, "", false},
		"verdict on other inputs": {with(map[string]string{"exit": "0", "out/check.exit": "0",
			"out/test.log": `{"Action":"start","Package":"p"}{"Action":"pass","Package":"p"}`}), "", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := GoCheck{Runs: t.TempDir()}
			dir := filepath.Join(c.Runs, "run-1")
			stage := filepath.Join(dir, "stage-1")
			job := filepath.Join(stage, "offload-jobs", id)
			r := request{Stage: stage, Result: Result{Run: "run-1", Revision: "rev", Inputs: "inputs", Log: filepath.Join(dir, "transport.log"), Storage: &Storage{}}}
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			encode := func(v any) []byte {
				data, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			write(filepath.Join(dir, "check.sh"), []byte(checkScript))
			write(filepath.Join(dir, "check-key"), encode(r))
			write(filepath.Join(job, "meta.json"), encode(map[string]any{"ID": id, "Repo": stage, "Argv": r.args(checkScript)}))
			for path, data := range tc.files {
				if strings.HasSuffix(path, "/") {
					if err := os.MkdirAll(filepath.Join(job, path), 0700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				write(filepath.Join(job, path), []byte(data))
			}
			log := "offload: " + id + " on any Linux host\n"
			if tc.said != "" {
				log += "offload: " + id + " " + tc.said + " -> " + job + "\n"
			}
			write(r.Log, []byte(log))
			got, found, err := interrupted(c)
			if !found || err == nil || got.Outcome != "unavailable" {
				t.Fatal("expected unavailable", got, found, err)
			}
			if saved, _ := c.Result(r.Run); (saved.Outcome != "unfinished") != tc.ended || errors.Is(err, errPoolExit) != tc.ended {
				t.Fatalf("ended %v, got %v", tc.ended, err)
			}
			if _, again, _ := interrupted(c); again == tc.ended {
				t.Fatal("a repeat would not start as expected")
			}
		})
	}
}

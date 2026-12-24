package development

import (
	"strings"
	"testing"
)

func TestPackageFailureBeforeNamedTests(t *testing.T) {
	const start = `{"Action":"start","Package":"fixture"}`
	const panicLine = `{"Action":"output","Package":"fixture","Output":"panic: package configuration failed\n"}`
	const fail = `{"Action":"fail","Package":"fixture"}`
	const frame = `{"Action":"output","Package":"fixture","OutputType":"frame","Output":"FAIL\tfixture\t0.005s\n"}`
	for _, tc := range []struct{ log, want string }{
		{start + panicLine + fail + `{"Action":"output","Package":"other","Output":"ok  \tother\n"}`, "fixture: panic: package configuration failed"},
		{start + `{"Action":"output","Package":"fixture","Output":"exit status 1\n"}` + fail, "fixture: exit status 1"},
		{start + `{"Action":"fail","Package":"fixture","Test":"TestBroken"}` + panicLine + fail, "fixture.TestBroken"},
		{start + `{"Action":"output","Package":"fixture","Output":"setup rejected\n"}` + frame + fail, "fixture: package test failed"},
		{start + `{"Action":"pass","Package":"fixture","Test":"TestOK"}` + frame + fail, "fixture: package test failed"},
		{start + `{"Action":"output","Package":"fixture","Output":"fork/exec /tmp/fixture.test: permission denied\n"}` + frame + fail, ""},
		{start + panicLine + `{"Action":"output","Package":"fixture","Output":"signal: killed\n"}` + frame + fail, ""},
		{start + panicLine, ""},
		{start + fail, ""},
		{start + panicLine + `{"Action":"fail","Package":"other"}`, ""},
		{start + `{"Action":"output","Package":"fixture","Output":"signal: killed\n"}` + fail, ""},
		{start + `{"Action":"output","Package":"fixture","Output":"panic: write: disk quota exceeded\n"}` + fail, ""},
	} {
		r := Result{Outcome: "unavailable"}
		err := summarize("test", 1, tc.log, &r)
		if tc.want == "" {
			if err == nil || r.Outcome != "unavailable" {
				t.Errorf("unexpected verdict for %s: %+v", tc.log, r)
			}
		} else if err != nil || r.Outcome != "fail" || len(r.Failures) != 1 || r.Failures[0] != tc.want {
			t.Errorf("want %q, got %+v, %v", tc.want, r, err)
		}
		if said := strings.Join(r.LastLines, "\n"); strings.Contains(said, "ok  \tother") || strings.Contains(tc.want, "configuration failed") && !strings.Contains(said, "configuration failed") {
			t.Errorf("last lines %q of %s", said, tc.log)
		}
	}
}

func TestStorageFailureIsNotAProductVerdict(t *testing.T) {
	for _, tc := range []struct {
		phase, log  string
		unavailable bool
	}{
		{"build", "main.go:7:2: write /tmp/x.o: no space left on device\n", true},
		{"build", "main.go:7:2: undefined: missing\n", false},
		{"test", `{"Action":"output","Output":"    example_test.go:5: write data: disk quota exceeded\n"}
{"Action":"fail","Package":"example","Test":"TestSave"}`, true},
		{"test", `{"Action":"fail","Package":"example","Test":"TestSave"}`, false},
	} {
		r := Result{Outcome: "unavailable"}
		err := summarize(tc.phase, 1, tc.log, &r)
		if tc.unavailable {
			if err == nil || r.Outcome != "unavailable" {
				t.Errorf("storage reported as product result: %+v, %v", r, err)
			}
		} else if err != nil || r.Outcome != "fail" {
			t.Errorf("lost product failure: %+v, %v", r, err)
		}
	}
}

// Exit 0 and one finished package do not show that the log is whole. The
// lines are from go1.27.3; a test binary may print any text of its own.
func TestPassNeedsEveryStartedPackageToFinish(t *testing.T) {
	const whole = `{"Action":"start","Package":"fix/notests"}
{"Action":"output","Package":"fix/notests","Output":"?   \tfix/notests\t[no test files]\n"}
{"Action":"skip","Package":"fix/notests","Elapsed":0}
{"Action":"start","Package":"fix/cached"}
{"Action":"output","Package":"fix/cached","Output":"ok  \tfix/cached\t(cached)\n"}
{"Action":"pass","Package":"fix/cached","Elapsed":0}
`
	const started = whole + `{"Action":"start","Package":"fix/noise"}
{"Action":"output","Package":"fix/noise","Output":"signal: killed\n"}
`
	for _, tc := range []struct{ name, log, want string }{
		{"whole", started + `{"Action":"pass","Package":"fix/noise","Elapsed":0.1}`, "pass"},
		// The first state of a new project. Agents had to add a test to satisfy the check.
		{"no test yet", whole[:strings.Index(whole, `{"Action":"start","Package":"fix/cached"}`)], "pass"},
		{"cut after start", whole + `{"Action":"start","Package":"fix/noise"}`, "unavailable"},
		{"cut after output", started, "unavailable"},
	} {
		r := Result{Outcome: "unavailable"}
		if err := summarize("test", 0, tc.log, &r); r.Outcome != tc.want || (err == nil) != (tc.want == "pass") {
			t.Errorf("%s: want %s, got %+v, %v", tc.name, tc.want, r, err)
		} else if r.LastLines[0] != "?   \tfix/notests\t[no test files]" {
			t.Errorf("%s: last lines %q", tc.name, r.LastLines)
		}
	}
}

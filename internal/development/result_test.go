package development

import "testing"

func TestPackageFailureBeforeNamedTests(t *testing.T) {
	const start = `{"Action":"start","Package":"fixture"}`
	const panicLine = `{"Action":"output","Package":"fixture","Output":"panic: package configuration failed\n"}`
	const fail = `{"Action":"fail","Package":"fixture"}`
	const frame = `{"Action":"output","Package":"fixture","OutputType":"frame","Output":"FAIL\tfixture\t0.005s\n"}`
	for _, tc := range []struct{ log, want string }{
		{start + panicLine + fail, "fixture: panic: package configuration failed"},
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

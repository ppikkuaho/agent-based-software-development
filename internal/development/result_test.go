package development

import "testing"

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

package commands_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The owner's point 20: the session that speaks for them starts no builder
// outside GUI 2, and no other conversation is stopped. The script is called as
// Claude Code calls it, and never with the real settings.
func TestBarrier(t *testing.T) {
	folder := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Read here, so that Go runs the test again when the script changes.
	script, err := os.ReadFile("barrier.py")
	if err != nil {
		t.Fatal(err)
	}
	settings := write("settings.json", []byte("{}"))
	// The whole environment: nothing of the real one but PATH.
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + folder}
	source := write("source.py", script)
	install := func(session, name string) []byte {
		t.Helper()
		cmd := exec.Command("python3", "-I", source, "install", name)
		cmd.Env = append(env, "CLAUDE_CONFIG_DIR="+folder, "CORE_HOME="+filepath.Join(folder, "core home"), "CLAUDE_CODE_SESSION_ID="+session)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("install %s: %v\n%s", name, err, out)
		}
		data, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var installed struct {
		Hooks struct {
			PreToolUse []struct {
				Matcher string
				Hooks   []struct{ Command string }
			}
		}
	}
	if err := json.Unmarshal(install("speaks", "The other"), &installed); err != nil {
		t.Fatal(err)
	}
	entry := installed.Hooks.PreToolUse[0]
	if entry.Matcher != "Agent|SendMessage" {
		t.Errorf("Claude Code asks before %q", entry.Matcher)
	}

	command := entry.Hooks[0].Command
	t.Run("decisions", func(t *testing.T) {
		barrierDecisions(t, folder, env, command)
	})

	// A user can share our matcher and have another script with a similar name.
	fixture := func(command string) []byte {
		quoted, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(`{"hooks":{"PreToolUse":[
			{"matcher":"Agent|SendMessage","hooks":[
				{"type":"command","command":"python3 /other/barrier.py"},
				{"type":"command","command":` + string(quoted) + `,"timeout":5},
				{"type":"command","command":"echo keep-me"}]},
			{"matcher":"Read","hooks":[{"type":"command","command":"/other/my-barrier.py"}]}
		]}}`)
	}
	decode := func(data []byte) any {
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	write("settings.json", fixture(command))
	next := strings.Replace(command, "speaks 'The other'", "next New", 1)
	if got := install("next", "New"); !reflect.DeepEqual(decode(got), decode(fixture(next))) {
		t.Fatalf("replacement changed more than our command or left the old one:\n%s", got)
	}
}

func barrierDecisions(t *testing.T, folder string, env []string, command string) {
	const refusal = `Not started. What belongs into GUI 2 or one of its projects is built by GUI 2: tell its manager what is wanted.
If this only reads, checks, searches or compares, begin the text with "Read only: build nothing." and send it again.
If GUI 2 cannot work at all and this gets it going again, begin with "Repair:" and say what is broken. The owner sees it.`
	log := filepath.Join(folder, "core home", "commands", "barrier.log")
	logged := ""
	for _, c := range []struct {
		name, session, tool, input string
		refused                    bool
		line                       string // what the log gains, after the time
	}{
		{"agent", "speaks", "Agent", `{"description":"Draw it","prompt":"Draw the part"}`, true, "refused  Agent  Draw it"},
		{"message", "speaks", "SendMessage", `{"to":"The other [6f]","message":"Build it"}`, true, "refused  SendMessage  Build it"},
		{"reads", "speaks", "Agent", `{"prompt":"Read only: build nothing. Compare"}`, false, ""},
		{"repair", "speaks", "Agent", `{"prompt":"Repair: core does not start"}`, false, "repair  Agent  Repair: core does not start"},
		{"another receiver", "speaks", "SendMessage", `{"to":"audit","message":"Build it"}`, false, ""},
		{"address", "speaks", "SendMessage", `{"to":"uds:/tmp/cc-socks/1.sock","message":"Build it"}`, true, "refused  SendMessage  Build it"},
		{"own agent", "speaks", "SendMessage", `{"to":"a82b2ffe565020e7c","message":"Mend it"}`, true, "refused  SendMessage  Mend it"},
		{"another session named like an agent", "speaks", "SendMessage", `{"to":"a82b2ffe565020e7c review","message":"Build it"}`, false, ""},
		{"another conversation", "another", "Agent", `{"prompt":"Build it"}`, false, ""},
		{"message of another conversation", "another", "SendMessage", `{"to":"The other","message":"Build it"}`, false, ""},
	} {
		ask := exec.Command("sh", "-c", command)
		ask.Env = env
		ask.Stdin = strings.NewReader(`{"session_id":"` + c.session + `","tool_name":"` + c.tool + `","tool_input":` + c.input + `}`)
		out, err := ask.CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", c.name, err, out)
			continue
		}
		var answer struct {
			HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
		}
		if c.refused {
			if err := json.Unmarshal(out, &answer); err != nil {
				t.Errorf("%s: %v\n%s", c.name, err, out)
			}
			if got := answer.HookSpecificOutput; got.HookEventName != "PreToolUse" || got.PermissionDecision != "deny" || got.PermissionDecisionReason != refusal {
				t.Errorf("%s: not refused with the agreed sentences:\n%s", c.name, out)
			}
		} else if len(out) > 0 {
			t.Errorf("%s: should get through without a word:\n%s", c.name, out)
		}
		now, err := os.ReadFile(log)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		gained := strings.TrimPrefix(string(now), logged)
		logged = string(now)
		if c.line == "" && gained != "" || c.line != "" && (!strings.HasSuffix(gained, "  "+c.line+"\n") || strings.Count(gained, "\n") != 1) {
			t.Errorf("%s: the log gained %q, not %q", c.name, gained, c.line)
		}
	}
}

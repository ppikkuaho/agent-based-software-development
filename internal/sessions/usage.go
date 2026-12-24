package sessions

import "gui2/internal/project"

// Usage is the sum of the model calls of a conversation, over all its turns. A
// compaction is a call. A refresh of the cache is none, but its tokens count.
// Input includes Cached.
type Usage struct {
	Calls                 int
	Input, Cached, Output int64
	Unmeasured            int // answers whose usage the service did not report; not in the tokens
	Unreadable            int // lines of the journal that may have been calls
}

// ReadUsage fails as ReadJournal does.
func ReadUsage(ref project.Session) (Usage, error) {
	j, err := ReadJournal(ref)
	u := Usage{Unreadable: j.Unreadable}
	for _, e := range j.Events {
		if e.Call == nil {
			continue
		}
		if e.Kind == Called {
			u.Calls++
		}
		if t := e.Call.Tokens; t != nil {
			u.Input += t.Input
			u.Cached += t.Cached
			u.Output += t.Output
		} else {
			u.Unmeasured++
		}
	}
	return u, err
}

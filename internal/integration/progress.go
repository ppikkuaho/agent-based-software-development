package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Where a submission is that was offered to the queue.
const (
	InLine   = "in line"  // others are ahead of it
	Checking = "checking" // merged onto main as it will be, and checked
	Ended    = "ended"    // the queue is done with it, and Work does not know yet
)

type Progress struct {
	State string
	Since string // of a check
	Tip   string // the merged commit that is checked
}

// Progress says, from the queue's own files, where each request is, by the
// stream it was offered under. It changes nothing. A stream it does not name
// has neither a request nor a result.
func (q Queue) Progress() (map[string]Progress, error) {
	if _, err := os.Stat(q.State); err != nil {
		return nil, err
	}
	// The queue writes a result before it drops the request, so in this order
	// none is missed.
	refs, err := output(q.Authority, "git", "for-each-ref", "--format=%(refname)", "refs/queue/", "refs/queue-front/")
	if err != nil {
		return nil, err
	}
	found := map[string]Progress{}
	for _, ref := range strings.Fields(refs) {
		found[filepath.Base(filepath.Dir(ref))] = Progress{State: InLine}
	}
	var train struct {
		Items []struct {
			Request struct{ Stream string }
			Tip     string
			Started string `json:"tests_started"`
		}
	}
	data, err := os.ReadFile(filepath.Join(q.State, "train.json"))
	if err == nil {
		err = json.Unmarshal(data, &train)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil // It has not had a request yet.
	}
	if err != nil {
		return nil, err
	}
	for _, item := range train.Items {
		found[item.Request.Stream] = Progress{Checking, item.Started, item.Tip}
	}
	rows, err := q.results()
	for _, row := range rows {
		found[row.Stream] = Progress{State: Ended}
	}
	return found, err
}

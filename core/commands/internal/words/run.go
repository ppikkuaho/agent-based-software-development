package words

import (
	"errors"

	"core/commands/internal/way"
)

// run is `core run 'COMMAND'` and `core run stop N`.
func run(p Parts, r way.Request) way.Answer {
	return refused(errors.New("core run is not built yet."))
}

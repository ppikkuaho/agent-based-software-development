package words

import (
	"errors"

	"core/commands/internal/way"
)

// handIn is `core hand-in [N]`.
func handIn(p Parts, r way.Request) way.Answer {
	return refused(errors.New("core hand-in is not built yet."))
}

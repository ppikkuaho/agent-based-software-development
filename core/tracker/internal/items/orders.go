package items

import (
	"fmt"

	"core/storage"
)

// atOnce has how many orders may be under way at once, by project.
var atOnce = storage.Of[int]("tracker", "orders")

// mostOrders is far above what one Mac bears; whoever says more has made a slip.
const mostOrders = 1000

func (t Items) Orders(a *storage.Act, project string) int {
	if n, ok := atOnce.Get(a, project); ok {
		return n
	}
	return 8
}

// SetOrders fills only this project: at a start the number of another one may not be
// recorded yet.
func (t Items) SetOrders(a *storage.Act, project string, n int) error {
	if n < 0 || n > mostOrders {
		return fmt.Errorf("A project has from 0 to %d builders at once, not %d.", mostOrders, n)
	}
	atOnce.Put(a, project, n)
	t.fill(a, project)
	return nil
}

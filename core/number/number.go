// Package number is no part. It has only the words that all parts share: a
// number and its state.
package number

// N is a number from the one row for items, runs and changes.
type N int64

// Is says how something that has a number stands.
type Is int

const (
	Open Is = iota
	Good
	Bad
)

// State is how something stands, and why.
type State struct {
	Is  Is
	Why string
}

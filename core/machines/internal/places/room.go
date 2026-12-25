//go:build !darwin

package places

// The program has its home on a Mac. Elsewhere only tests have places on its own
// machine, and that is never full.

func measure() {}

func full(percent, ours, needs int) string { return "" }

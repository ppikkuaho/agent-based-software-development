package main

import (
	"cmp"
	"fmt"
	"strings"

	"gui2/internal/work"
)

func reviewName(kind string) string {
	if kind == work.FunctionalQA {
		return "QA"
	}
	return "Code review"
}

func count(n int, one string) string {
	if n != 1 {
		one += "s"
	}
	return fmt.Sprintf("%d %s", n, one)
}

// line is a text from the records on one line, and not all of a long one.
func line(text string) string  { return cut(text, 240) }
func short(text string) string { return cut(text, 48) }

func cut(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return cmp.Or(text, "text missing")
}

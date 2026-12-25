package automations

import (
	"fmt"
	"strings"

	"core/number"
)

// red is the text of the automation that comes with the program.
const red = "Main does not pass its check. Nothing is merged until a change makes it pass. The output:"

// withOutput is the text of an item when main is red. output is main's, or empty.
func withOutput(text, output string) string {
	if output != "" {
		text += "\n\n" + output
	}
	return text
}

// withChanges is the text of an item after changes in the folder; "": anywhere.
func withChanges(text, folder string, changes []number.N) string {
	numbers := strings.ReplaceAll(strings.Trim(fmt.Sprint(changes), "[]"), " ", ", ")
	if folder != "" {
		numbers = folder + ": " + numbers
	}
	return text + "\n\n" + numbers
}

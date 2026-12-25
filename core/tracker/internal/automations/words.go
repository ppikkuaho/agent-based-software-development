package automations

// red is the text of the item for the test engineer. output is main's, or empty.
func red(output string) string {
	text := "Main does not pass its check. Nothing is merged until a change makes it pass. The output:"
	if output != "" {
		text += "\n\n" + output
	}
	return text
}

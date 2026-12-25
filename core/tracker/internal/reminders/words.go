package reminders

// woken is the message of a wake: its text as it was given, and below it what
// turned bad.
func woken(text, bad string) string {
	if bad == "" {
		return text
	}
	return text + "\n\n" + bad
}

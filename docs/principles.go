// Package docs builds into the program what it gives to other projects.
package docs

import _ "embed" // Go builds in only files at or below the folder of the package.

//go:embed principles.md
var Principles string

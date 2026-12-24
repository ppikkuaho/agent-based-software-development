package sessions

// Sandbox is where a command sees and touches only what is named here, and the
// tools of this Mac. The rules are in sandbox.sb. Equal ones are the same
// sandbox, also for another process.
type Sandbox struct {
	Read, Write []string // folders, by their real paths
	Door        string   // the socket that GUI2_DOOR names, if there is one
	Env         []string // the whole environment; Command adds the compiler and the door
}

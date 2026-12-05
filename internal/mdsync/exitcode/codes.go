// Package exitcode holds mdsync process exit codes.
package exitcode

const (
	// OK is a fully successful run.
	OK = 0
	// Usage is a command-line usage error.
	Usage = 1
	// Conflict is a merge or content conflict. A .conflict- file was written.
	// This is 5, not 2: exit 2 collides with common shell/grep conventions.
	Conflict = 5
	// Transport is an SSH/transport failure. No files should have been touched.
	Transport = 3
	// Config is invalid configuration or a configured path that cannot be used.
	Config = 4
	// NeedsHuman is a situation that needs a person but is not a content conflict:
	// a delete was detected and not propagated, or plain sync only reported a
	// dirty-rollback file. No .conflict- file is written for these cases.
	// NeedsHuman and Conflict share exit 5. A run with both still exits 5.
	NeedsHuman = 5
)

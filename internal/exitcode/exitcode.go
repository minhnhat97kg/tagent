// Package exitcode holds the process exit codes of the tagent CLI. Both the
// command code in cmd/tagent and the internal packages it moves into use it.
package exitcode

// Exit codes, following the sysexits convention:
//
//	0   success
//	1   runtime failure (tmux error, pane gone, agent waiting)
//	2   argument error
//	124 wait timed out (timeout(1) convention, so scripts can tell a timeout apart)
//	70  EX_SOFTWARE — known command but not yet implemented
//	127 command does not exist
const (
	OK             = 0
	Failure        = 1
	Usage          = 2
	Timeout        = 124
	NotImplemented = 70
	UnknownCommand = 127
)

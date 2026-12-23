//go:build unix

package media

import "syscall"

// nonblock lets opening a named pipe return at once, with or without a writer.
// It has no effect on regular files.
const nonblock = syscall.O_NONBLOCK

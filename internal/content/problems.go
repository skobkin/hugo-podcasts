package content

import (
	"fmt"
	"slices"
	"strings"
)

// Problems collects diagnostics so that one run reports all of them.
type Problems []string

// Add records a diagnostic. The owner says where to look, the field what to
// change; field may be empty.
func (p *Problems) Add(owner, field, format string, args ...any) {
	message := owner + ": "
	if field != "" {
		message += field + ": "
	}
	*p = append(*p, message+fmt.Sprintf(format, args...))
}

// Err returns all diagnostics in a stable order, or nil if there are none.
func (p Problems) Err() error {
	if len(p) == 0 {
		return nil
	}
	return p
}

func (p Problems) Error() string {
	sorted := slices.Compact(slices.Sorted(slices.Values(p)))
	return strings.Join(sorted, "\n")
}

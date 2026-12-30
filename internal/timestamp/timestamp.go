// Package timestamp writes times the way the contract does.
package timestamp

import (
	"time"
)

const isoMillisLayout = "2006-01-02T15:04:05.000Z"

func Format(at time.Time) string {
	return at.UTC().Format(isoMillisLayout)
}

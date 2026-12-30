// Package textlimit cuts text to a size without breaking a character.
package textlimit

import (
	"unicode/utf8"
)

// truncate cuts to at most maxBytes without splitting a UTF-8 sequence.
func Truncate(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// TruncateHead keeps the last maxBytes bytes, starting on a rune boundary.
func TruncateHead(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	cut := len(value) - maxBytes
	for cut < len(value) && value[cut]&0xC0 == 0x80 {
		cut++
	}
	return value[cut:]
}

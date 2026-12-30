package job

import (
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

// AWS IoT Jobs refuses an update whose details break these limits, and the command then looks stuck
// for ever.
const (
	maxDetails        = 10
	maxDetailKeyBytes = 128
)

// Acceptable returns the update with details AWS takes: names of letters, digits and `:_-`, values of
// one line, none empty, ten at most.
func (update Update) Acceptable() Update {
	if len(update.StatusDetails) == 0 {
		return update
	}
	details := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(update.StatusDetails)) {
		value := oneLine(update.StatusDetails[key])
		if value == "" || key == "" {
			continue
		}
		if len(details) == maxDetails {
			break
		}
		details[textlimit.Truncate(strings.Map(keyCharacter, key), maxDetailKeyBytes)] = textlimit.Truncate(value, MaxDetailBytes)
	}
	update.StatusDetails = details
	return update
}

func keyCharacter(character rune) rune {
	isAllowed := character < unicode.MaxASCII && (unicode.IsLetter(character) || unicode.IsDigit(character) || strings.ContainsRune(":_-", character))
	if isAllowed {
		return character
	}
	return '-'
}

// oneLine keeps lines apart with a bar. AWS refuses every character of Unicode's class C, which also
// holds invisible ones such as a zero-width space.
func oneLine(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(strings.ToValidUTF8(value, "?")), "\n", " | ")
	return strings.TrimSpace(strings.Map(func(character rune) rune {
		if unicode.Is(unicode.C, character) {
			return ' '
		}
		return character
	}, value))
}

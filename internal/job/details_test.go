package job

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDetailsAreWhatAWSAccepts(t *testing.T) {
	update := Update{Status: Succeeded, StatusDetails: map[string]string{
		"printer/kitchen.1 ñ": "ok",
		"log":                 "one\ntwo\tthree\u200b\n",
		"empty":               " \n",
		"invalid":             "a\xffb",
		"long":                strings.Repeat("ñ", 1000),
	}}
	want := map[string]string{"printer-kitchen-1--": "ok", "log": "one | two three", "invalid": "a?b", "long": strings.Repeat("ñ", 512)}
	if got := update.Acceptable(); got.Status != Succeeded || !reflect.DeepEqual(got.StatusDetails, want) {
		t.Errorf("got %q", got.StatusDetails)
	}
	many := Update{StatusDetails: map[string]string{}}
	for index := range 40 {
		many.StatusDetails[fmt.Sprint(index)] = "x"
	}
	if count := len(many.Acceptable().StatusDetails); count != 10 {
		t.Errorf("%d details", count)
	}
}

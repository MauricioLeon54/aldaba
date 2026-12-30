package credentials

import (
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

func TestParseCredentialsAnswerValidatesEveryLimit(t *testing.T) {
	pair := func(text string) string {
		return `{"requestId":"r1","credentialsVersion":1,"credentials":{"printer":` + text + `}}`
	}
	for _, payload := range []string{
		`{`, `[]`,
		`{"credentialsVersion":1,"credentials":{}}`,
		`{"requestId":"r1","credentialsVersion":1}`,
		`{"requestId":"r1","credentials":{}}`,
		`{"requestId":"r1","credentialsVersion":1.5,"credentials":{}}`,
		`{"requestId":"r1","credentialsVersion":1,"credentials":"admin"}`,
		pair(`{"password":"b"}`), pair(`{"username":"a"}`), pair(`{"username":"","password":"b"}`), pair(`{"username":"a","password":7}`),
		pair(`{"username":"a","password":"b\nc"}`), pair(`{"username":"a","password":"` + strings.Repeat("p", 129) + `"}`),
		pair(`{"username":"a","password":"b","padding":"` + strings.Repeat("x", maxCredentialsAnswerBytes) + `"}`),
	} {
		if _, err := parseAnswer([]byte(payload)); err == nil {
			t.Errorf("expected %s to be refused", textlimit.Truncate(payload, 120))
		}
	}
	answer, err := parseAnswer([]byte(pair(`{"username":"ñandú","password":"` + strings.Repeat("ñ", 128) + `"}`)))
	if err != nil || answer.held.byAdapter["printer"].Username != "ñandú" {
		t.Fatalf("128 characters, not bytes, are valid: %v", err)
	}
	if none, err := parseAnswer([]byte(`{"requestId":"r2","credentials":null}`)); err != nil || none.held != nil {
		t.Fatalf("null means none: %v", err)
	}
}

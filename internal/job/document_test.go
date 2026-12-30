package job

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseJobDocumentAcceptsOnlyTheClosedList(t *testing.T) {
	validUpdate := `{"operation":"updateAgent","version":"0.2.0","url":"https://s3.amazonaws.com/b/k","sha256":"` + strings.Repeat("a", 64) + `","signature":"MEUC"}`
	cases := []struct {
		document  string
		wantError string
	}{
		{`{"operation":"restartAgent"}`, ""},
		{`{"operation":"reboot"}`, ""},
		{`{"operation":"checkDevices"}`, ""},
		{`{"operation":"collectDiagnostics"}`, ""},
		{validUpdate, ""},
		{`{"operation":"runShell","command":"rm -rf /"}`, "unsupported operation"},
		{`{"operation":"updateImage"}`, "unsupported operation"},
		{`{}`, "unsupported operation"},
		{`not json`, "not valid JSON"},
		{`{"operation":"updateAgent","url":"https://x","sha256":"` + strings.Repeat("a", 64) + `","signature":"s"}`, "version"},
		{`{"operation":"updateAgent","version":"0.2.0","url":"http://x","sha256":"` + strings.Repeat("a", 64) + `","signature":"s"}`, "https"},
		{`{"operation":"updateAgent","version":"0.2.0","url":"https://x","sha256":"abc","signature":"s"}`, "sha256"},
		{`{"operation":"updateAgent","version":"0.2.0","url":"https://x","sha256":"` + strings.Repeat("a", 64) + `"}`, "signature"},
		{`{"operation":"updateAgent","version":"../../etc","url":"https://x","sha256":"` + strings.Repeat("a", 64) + `","signature":"s"}`, "version"},
	}
	for _, testCase := range cases {
		_, err := ParseDocument(json.RawMessage(testCase.document))
		if testCase.wantError == "" && err != nil {
			t.Errorf("%s: unexpected error %v", testCase.document, err)
		}
		if testCase.wantError != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantError)) {
			t.Errorf("%s: expected an error mentioning %q, got %v", testCase.document, testCase.wantError, err)
		}
	}
}

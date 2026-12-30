package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestCredentialsNeverPrintThemselves(t *testing.T) {
	credentials := Credentials{Username: "operator", Password: "pw-9f3c1e"}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("x", "credentials", credentials, "pointer", &credentials)
	encoded, _ := json.Marshal(map[string]any{"credentials": credentials})
	for _, printed := range []string{fmt.Sprintf("%v %+v %#v %s %v", credentials, credentials, credentials, &credentials, &credentials), logged.String(), string(encoded)} {
		if strings.Contains(printed, "pw-9f3c1e") || strings.Contains(printed, "operator") {
			t.Errorf("credentials printed: %s", printed)
		}
	}
}

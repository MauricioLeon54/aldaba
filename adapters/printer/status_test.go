package printer

import (
	"bytes"
	"io"
	"net"
	"testing"
)

// talkingPrinter answers questions and prints nothing.
func talkingPrinter(t *testing.T, answers map[string]string) string {
	return startPrinter(t, "127.0.0.1:0", func(connection *net.TCPConn) {
		var heard []byte
		piece := make([]byte, 16)
		for {
			count, err := connection.Read(piece)
			if err != nil {
				return
			}
			heard = append(heard, piece[:count]...)
			for question, answer := range answers {
				if bytes.HasSuffix(heard, []byte(question)) {
					_, _ = io.WriteString(connection, answer)
					heard = nil
				}
			}
		}
	}).listener.Addr().String()
}

func TestAPrinterSaysWhatIsWrong(t *testing.T) {
	escpos := func(offline string, paper string) map[string]string {
		return map[string]string{"\x10\x04\x02": offline, "\x10\x04\x04": paper}
	}
	zpl := func(paperOut string, pause string, headUp string, ribbonOut string) map[string]string {
		return map[string]string{"~HS": "\x02030," + paperOut + "," + pause + ",1245,000,0,0,0,000,0,0,0\x03\r\n\x02000,0," + headUp + "," + ribbonOut + ",0,2,6,0,00000000,1,000\x03\r\n\x021234,0\x03\r\n"}
	}
	cases := map[string]struct {
		language language
		answers  map[string]string
		want     string
	}{
		"escpos ready":                   {"escpos", escpos("\x12", "\x12"), ""},
		"escpos cover":                   {"escpos", escpos("\x16", "\x72"), "COVER_OPEN"},
		"escpos paper":                   {"escpos", escpos("\x32", "\x7e"), "OUT_OF_PAPER"},
		"escpos paper by its sensor":     {"escpos", escpos("\x12", "\x72"), "OUT_OF_PAPER"},
		"escpos paper low":               {"escpos", escpos("\x12", "\x1e"), "PAPER_LOW"},
		"escpos error":                   {"escpos", escpos("\x52", "\x12"), "ERROR"},
		"escpos without bit 4":           {"escpos", escpos("\x06", "\x02"), "COVER_OPEN"},
		"escpos after an unasked notice": {"escpos", escpos("\x11\x14\x12", "\x12"), ""},
		"escpos silent":                  {"escpos", nil, "NO_ANSWER"},
		"zpl ready":                      {"zpl", zpl("0", "0", "0", "0"), ""},
		"zpl paper":                      {"zpl", zpl("1", "1", "0", "0"), "OUT_OF_PAPER"},
		"zpl head":                       {"zpl", zpl("1", "1", "1", "0"), "COVER_OPEN"},
		"zpl ribbon":                     {"zpl", zpl("0", "1", "0", "1"), "OUT_OF_RIBBON"},
		"zpl paused":                     {"zpl", zpl("0", "1", "0", "0"), "PAUSED"},
		"zpl nonsense":                   {"zpl", map[string]string{"~HS": "\x02\x03\x02\x03"}, "NO_ANSWER"},
		// A printer nobody said the language of must never be asked: it would print the question.
		"unknown language": {"", map[string]string{"": "\x72"}, ""},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			box := newBox(t, t.TempDir(), "boot", map[string]string{"kitchen": talkingPrinter(t, testCase.answers)})
			box.service.printers["kitchen"].language = testCase.language
			health := box.service.Check(t.Context())
			if !health[0].Reachable || health[0].Status != testCase.want {
				t.Errorf("got %+v, want %q", health[0], testCase.want)
			}
		})
	}
}

func TestAnUnknownPrinterIsNeverAsked(t *testing.T) {
	printer := startPrinter(t, "127.0.0.1:0", nil)
	box := newBox(t, t.TempDir(), "boot", map[string]string{"kitchen": printer.listener.Addr().String()})
	box.service.Check(t.Context())
	printer.awaitPrinted(t)
}

func TestAPrinterThatLeftHasNoStatus(t *testing.T) {
	box := newBox(t, t.TempDir(), "boot", map[string]string{"kitchen": closedAddress(t)})
	box.service.printers["kitchen"].status.Store("OUT_OF_PAPER")
	if health := box.service.Check(t.Context()); health[0].Reachable || health[0].Status != "" {
		t.Errorf("got %+v", health[0])
	}
}

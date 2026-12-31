package printer

import (
	"bufio"
	"io"
	"net"
	"strings"
	"time"
)

type language string

const statusTimeout = time.Second

// What a printer can say is wrong. A code and never its own text: the server decides the words.
const (
	statusOutOfPaper  = "OUT_OF_PAPER"
	statusCoverOpen   = "COVER_OPEN"
	statusOutOfRibbon = "OUT_OF_RIBBON"
	statusPaused      = "PAUSED"
	statusError       = "ERROR"
	statusPaperLow    = "PAPER_LOW"
	// statusNoAnswer: it takes connections but did not say how it is. Some Zebra printers do this when they
	// are out of labels.
	statusNoAnswer = "NO_ANSWER"
)

var statusQuestions = map[language]func(connection io.ReadWriter) (string, error){"escpos": askESCPOS, "zpl": askZPL}

// ask returns what is wrong, or nothing when all is well or the printer's language is not configured.
func (printer *printer) ask(connection *net.TCPConn) string {
	question := statusQuestions[printer.language]
	if question == nil {
		return ""
	}
	_ = connection.SetDeadline(time.Now().Add(statusTimeout))
	status, err := question(connection)
	if err != nil {
		return statusNoAnswer
	}
	return status
}

// askESCPOS uses DLE EOT, which a printer answers at once, even without paper. It prints nothing.
func askESCPOS(connection io.ReadWriter) (string, error) {
	offline, err := askByte(connection, 2)
	if err != nil {
		return "", err
	}
	paper, err := askByte(connection, 4)
	if err != nil {
		return "", err
	}
	switch {
	case offline&0x04 != 0:
		return statusCoverOpen, nil
	case offline&0x20 != 0 || paper&0x60 != 0:
		return statusOutOfPaper, nil
	case offline&0x40 != 0:
		return statusError, nil
	case paper&0x0c != 0:
		return statusPaperLow, nil
	}
	return "", nil
}

func askByte(connection io.ReadWriter, kind byte) (byte, error) {
	if _, err := connection.Write([]byte{0x10, 0x04, kind}); err != nil {
		return 0, err
	}
	answer := make([]byte, 1)
	for {
		if _, err := io.ReadFull(connection, answer); err != nil {
			return 0, err
		}
		// Every answer to DLE EOT has these bits fixed (some makers do not use bit 4). Anything else is something the printer says on its own.
		if answer[0]&0x83 == 0x02 {
			return answer[0], nil
		}
	}
}

// askZPL uses ~HS, three lines of comma-separated values. The first two say what matters here.
func askZPL(connection io.ReadWriter) (string, error) {
	if _, err := io.WriteString(connection, "~HS"); err != nil {
		return "", err
	}
	reader := bufio.NewReader(io.LimitReader(connection, 512))
	var lines [2][]string
	for index := range lines {
		line, err := reader.ReadString(0x03)
		if err != nil {
			return "", err
		}
		lines[index] = strings.Split(strings.Trim(line, "\x02\x03\r\n"), ",")
	}
	if len(lines[0]) < 3 || len(lines[1]) < 4 {
		return "", io.ErrUnexpectedEOF
	}
	switch {
	case lines[1][2] == "1":
		return statusCoverOpen, nil
	case lines[0][1] == "1":
		return statusOutOfPaper, nil
	case lines[1][3] == "1":
		return statusOutOfRibbon, nil
	case lines[0][2] == "1":
		return statusPaused, nil
	}
	return "", nil
}

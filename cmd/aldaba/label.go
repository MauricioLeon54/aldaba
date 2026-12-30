package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"regexp"
	"strings"

	"rsc.io/qr"

	"github.com/MauricioLeon54/aldaba/deploy/openwrt"
)

var (
	serialPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)
	colorPattern  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

func networkScript() []byte { return openwrt.NetworkScript }

// readSerial takes the address of the WAN port as the box or its sticker writes it.
func readSerial(raw string) (string, error) {
	serial := strings.ToLower(strings.NewReplacer(":", "", "-", "", " ", "").Replace(strings.TrimSpace(raw)))
	if !serialPattern.MatchString(serial) {
		return "", fmt.Errorf("%q is not a serial: 12 digits from 0 to 9 and a to f", raw)
	}
	return serial, nil
}

// label writes a 62 by 29 mm label, a common size of label printers, with the serial as text and QR.
func (tool tool) label(ctx context.Context, rawSerial string, logoPath string, color string, path string) error {
	serial, err := readSerial(rawSerial)
	if err != nil {
		return err
	}
	if !colorPattern.MatchString(color) {
		return fmt.Errorf("color %q must look like #12203A", color)
	}
	product, err := tool.readProfile(ctx)
	if err != nil {
		return err
	}
	// Everything on the left fits in 28 mm, so the QR code keeps the white margin scanners need.
	nameSize := min(5, 28/(0.62*float64(len(product.DisplayName))))
	brand := fmt.Sprintf(`<text x="3" y="9.5" font-size="%.2f" font-weight="700" fill="%s">%s</text>`, nameSize, color, escape(product.DisplayName))
	if logoPath != "" {
		logo, err := os.ReadFile(logoPath)
		if err != nil {
			return err
		}
		if !strings.Contains(string(logo), "<svg") {
			return fmt.Errorf("%s is not an SVG file", logoPath)
		}
		brand = fmt.Sprintf(`<image x="3" y="3" width="28" height="9" preserveAspectRatio="xMinYMid meet" href="data:image/svg+xml;base64,%s"/>`, base64.StdEncoding.EncodeToString(logo))
	}
	code, err := qr.Encode(serial, qr.M)
	if err != nil {
		return err
	}
	drawn := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="62mm" height="29mm" viewBox="0 0 62 29" font-family="Helvetica, Arial, sans-serif">
<rect width="62" height="29" fill="#fff"/>
%s
<text x="3" y="18" font-size="3.2" font-family="Menlo, Consolas, monospace" font-weight="700">%s</text>
<text x="3" y="25.5" font-size="2" fill="#444">WAN: internet · LAN: devices</text>
<path transform="translate(36 2.5) scale(%.4f)" d="%s"/>
</svg>
`, brand, groupSerial(serial), 24/float64(code.Size), drawModules(code))
	if err := os.WriteFile(path, []byte(drawn), 0o644); err != nil {
		return err
	}
	tool.say("wrote %s", path)
	return nil
}

// groupSerial is easier to read aloud over the phone.
func groupSerial(serial string) string {
	return serial[:4] + " " + serial[4:8] + " " + serial[8:]
}

func drawModules(code *qr.Code) string {
	var path strings.Builder
	for y := range code.Size {
		for x := 0; x < code.Size; x++ {
			start := x
			for x < code.Size && code.Black(x, y) {
				x++
			}
			if x > start {
				fmt.Fprintf(&path, "M%d %dh%dv1h-%dz", start, y, x-start, x-start)
			}
		}
	}
	return path.String()
}

func escape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

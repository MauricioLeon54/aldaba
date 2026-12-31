package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"rsc.io/qr"

	"github.com/MauricioLeon54/aldaba/deploy/openwrt"
)

const defaultColor = "#111111"

var serialPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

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
	product, err := tool.readProfile(ctx)
	if err != nil {
		return err
	}
	// What the flags say wins over the profile.
	if color != "" {
		product.Color = color
	}
	if logoPath != "" {
		if product.Logo, err = os.ReadFile(logoPath); err != nil {
			return err
		}
	}
	if err := errors.Join(product.Validate(), checkLogo(product.Logo)); err != nil {
		return err
	}
	// Everything on the left fits in 28 mm, so the QR code keeps the white margin scanners need.
	nameSize := min(5, 28/(0.62*float64(len(product.DisplayName))))
	brand := fmt.Sprintf(`<text x="3" y="9.5" font-size="%.2f" font-weight="700" fill="%s">%s</text>`, nameSize, cmp.Or(product.Color, defaultColor), escape(product.DisplayName))
	if len(product.Logo) > 0 {
		brand = fmt.Sprintf(`<image x="3" y="3" width="28" height="9" preserveAspectRatio="xMinYMid meet" href="data:image/svg+xml;base64,%s"/>`, base64.StdEncoding.EncodeToString(product.Logo))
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

// checkLogo reads the whole drawing: a broken one would leave an empty space on every label.
func checkLogo(logo []byte) error {
	if len(logo) == 0 {
		return nil
	}
	decoder := xml.NewDecoder(bytes.NewReader(logo))
	root := ""
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("the logo is not a valid SVG: %w", err)
		}
		if element, isElement := token.(xml.StartElement); isElement && root == "" {
			root = element.Name.Local
		}
	}
	if root != "svg" {
		return errors.New("the logo is not an SVG")
	}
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

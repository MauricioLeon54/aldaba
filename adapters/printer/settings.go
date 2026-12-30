package printer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"

	"github.com/MauricioLeon54/aldaba/adapter"
)

const (
	defaultPort = 9100
	maxPrinters = 32
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,49}$`)

type settings struct {
	Printers []struct {
		ID   string `json:"id"`
		Host string `json:"host"`
		Port int    `json:"port"`
	} `json:"printers"`
	DownloadHost string `json:"downloadHost"`
}

func configure(raw json.RawMessage, access adapter.Access) (adapter.Service, error) {
	var parsed settings
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, errors.New("settings are not valid")
	}
	if len(parsed.Printers) == 0 || len(parsed.Printers) > maxPrinters {
		return nil, fmt.Errorf("printers must list 1 to %d printers", maxPrinters)
	}
	service := &service{
		access:       access,
		downloadHost: parsed.DownloadHost,
		downloader:   &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		printers:     map[string]*printer{},
		boot:         readBootClock,
		timing:       defaultTiming,
		resultReady:  make(chan struct{}, 1),
	}
	addresses := map[string]bool{}
	for _, configured := range parsed.Printers {
		if !idPattern.MatchString(configured.ID) || service.printers[configured.ID] != nil {
			return nil, errors.New("a printer id is invalid or repeated")
		}
		// An IP literal inside a private network: a printer job must never be able to leave the site.
		ip := net.ParseIP(configured.Host)
		if ip == nil || !ip.IsPrivate() {
			return nil, fmt.Errorf("printer %s: host must be a private IP address", configured.ID)
		}
		port := configured.Port
		if port == 0 {
			port = defaultPort
		}
		address := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		if port < 1 || port > 65535 || addresses[address] {
			return nil, fmt.Errorf("printer %s: port is out of range or the address is repeated", configured.ID)
		}
		addresses[address] = true
		service.printers[configured.ID] = newPrinter(configured.ID, address)
		service.order = append(service.order, configured.ID)
	}
	return service, nil
}

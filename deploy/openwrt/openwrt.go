// Package openwrt holds what turns an OpenWrt router into a box.
package openwrt

import (
	_ "embed"
	"strings"
)

//go:embed box.init
var initScript string

//go:embed box-network.sh
var NetworkScript []byte

//go:embed image/Dockerfile
var ImageBuilder []byte

// InitScript is the service's start script.
func InitScript(serviceName string) []byte {
	return []byte(strings.ReplaceAll(initScript, "__SERVICE__", serviceName))
}

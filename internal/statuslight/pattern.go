package statuslight

// Pattern is docs/design.md: what a technician on site reads from the box.
type Pattern int

const (
	FastBlink Pattern = iota // no cloud: check the WAN cable
	SlowBlink                // cloud, but a device does not answer or the box has no site yet: check the LAN cable
	Solid                    // cloud, and every device answered
)

// ledTimings are the kernel timer trigger's delay_on/delay_off in ms; solid uses no trigger.
var ledTimings = map[Pattern][2]int{
	FastBlink: {100, 100},
	SlowBlink: {1000, 1000},
}

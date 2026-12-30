package profile

import (
	"fmt"
)

// ServiceName is the binary's, the init script's and the configuration directory's name.
func (profile Profile) ServiceName() string { return profile.ID + "-box" }

// The names of docs/contract.md §1 and §2, one function each so the two ends cannot drift apart.

// ThingName is the box's device name and MQTT client id.
func (profile Profile) ThingName(stage string, serial string) string {
	return fmt.Sprintf("%s-%s-box-%s", profile.ID, stage, serial)
}

// ProvisioningTemplate is what a new box registers with.
func (profile Profile) ProvisioningTemplate(stage string) string {
	return fmt.Sprintf("%s-%s-box", profile.ID, stage)
}

// BoxTopic is a topic about the box itself, such as telemetry.
func (profile Profile) BoxTopic(stage string, thingName string, name string) string {
	return fmt.Sprintf("%s/%s/box/%s/%s", profile.ID, stage, thingName, name)
}

// AdapterTopic is a topic of one adapter at one site: request, response or event.
func (profile Profile) AdapterTopic(stage string, siteID string, adapter string, name string) string {
	return fmt.Sprintf("%s/%s/site/%s/%s/%s", profile.ID, stage, siteID, adapter, name)
}

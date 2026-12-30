package job

import "strings"

type Topics struct {
	Prefix            string
	NotifyNext        string
	StartNext         string
	StartNextAccepted string
	StartNextRejected string
}

func BuildTopics(thingName string) Topics {
	prefix := "$aws/things/" + thingName + "/jobs"
	return Topics{
		Prefix:            prefix,
		NotifyNext:        prefix + "/notify-next",
		StartNext:         prefix + "/start-next",
		StartNextAccepted: prefix + "/start-next/accepted",
		StartNextRejected: prefix + "/start-next/rejected",
	}
}

func (topics Topics) Update(jobID string) string {
	return topics.Prefix + "/" + jobID + "/update"
}

func (topics Topics) Subscriptions() []string {
	return []string{topics.NotifyNext, topics.StartNextAccepted, topics.StartNextRejected, topics.Prefix + "/+/update/rejected"}
}

// IsRefusedUpdate reports whether topic says that AWS did not take a status.
func (topics Topics) IsRefusedUpdate(topic string) bool {
	return strings.HasPrefix(topic, topics.Prefix+"/") && strings.HasSuffix(topic, "/update/rejected")
}

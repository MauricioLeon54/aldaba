package shadow

// Topics are the named shadow `config` topics of docs/contract.md §5.
type Topics struct {
	Get            string
	GetAccepted    string
	GetRejected    string
	Update         string
	UpdateDelta    string
	UpdateRejected string
}

func BuildTopics(thingName string) Topics {
	prefix := "$aws/things/" + thingName + "/shadow/name/config"
	return Topics{
		Get:            prefix + "/get",
		GetAccepted:    prefix + "/get/accepted",
		GetRejected:    prefix + "/get/rejected",
		Update:         prefix + "/update",
		UpdateDelta:    prefix + "/update/delta",
		UpdateRejected: prefix + "/update/rejected",
	}
}

func (topics Topics) Subscriptions() []string {
	return []string{topics.GetAccepted, topics.GetRejected, topics.UpdateDelta, topics.UpdateRejected}
}

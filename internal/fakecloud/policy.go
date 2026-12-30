package fakecloud

import (
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/MauricioLeon54/aldaba/deploy/aws"
)

// The account the template is rendered for. Its ids are as long as real ones, for the size limit.
const arnPrefix = "arn:aws:iot:us-east-2:123456789012:"

// policy is an AWS IoT policy as the template deploys it.
type policy struct {
	Text       string
	statements []statement
}

type statement struct {
	actions   []string
	resources []string
}

// RenderPolicy returns a policy resource of deploy/aws/stage.yml as AWS would store it.
func RenderPolicy(resource string, productID string, stage string) (policy, error) {
	var template struct {
		Resources map[string]struct {
			Properties struct {
				PolicyDocument yaml.Node `yaml:"PolicyDocument"`
			} `yaml:"Properties"`
		} `yaml:"Resources"`
	}
	if err := yaml.Unmarshal([]byte(aws.StageTemplate), &template); err != nil {
		return policy{}, err
	}
	document := template.Resources[resource].Properties.PolicyDocument
	if document.Kind != yaml.MappingNode {
		return policy{}, fmt.Errorf("%s is not a policy of the template", resource)
	}
	substitute := strings.NewReplacer("${ProductId}", productID, "${Stage}", stage, "${AWS::Partition}", "aws", "${AWS::Region}", "us-east-2", "${AWS::AccountId}", "123456789012", "${!", "${")
	var render func(node *yaml.Node)
	render = func(node *yaml.Node) {
		if node.Tag == "!Sub" {
			node.Value, node.Tag = substitute.Replace(node.Value), "!!str"
		}
		for _, child := range node.Content {
			render(child)
		}
	}
	render(&document)

	var parsed map[string]any
	if err := document.Decode(&parsed); err != nil {
		return policy{}, err
	}
	rendered := policy{Text: compactJSON(parsed)}
	for _, raw := range parsed["Statement"].([]any) {
		fields := raw.(map[string]any)
		if fields["Effect"] != "Allow" {
			return policy{}, fmt.Errorf("%s: only Allow statements are understood here", resource)
		}
		rendered.statements = append(rendered.statements, statement{actions: listOf(fields["Action"]), resources: listOf(fields["Resource"])})
	}
	return rendered, nil
}

func listOf(value any) []string {
	if single, ok := value.(string); ok {
		return []string{single}
	}
	var list []string
	for _, item := range value.([]any) {
		list = append(list, item.(string))
	}
	return list
}

// allows evaluates one action for a client. A box without a site has no siteId attribute, and a line
// that needs it matches nothing.
func (policy policy) allows(action string, resource string, clientID string, siteID string) bool {
	for _, statement := range policy.statements {
		for _, allowed := range statement.actions {
			if allowed != action {
				continue
			}
			for _, pattern := range statement.resources {
				pattern = strings.ReplaceAll(pattern, "${iot:Connection.Thing.ThingName}", clientID)
				if strings.Contains(pattern, "${iot:Connection.Thing.Attributes[siteId]}") {
					if siteID == "" {
						continue
					}
					pattern = strings.ReplaceAll(pattern, "${iot:Connection.Thing.Attributes[siteId]}", siteID)
				}
				if matches(pattern, arnPrefix+resource) {
					return true
				}
			}
		}
	}
	return false
}

// matches is IAM's `*`: any characters, slashes included.
func matches(pattern string, value string) bool {
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	for index, part := range parts[1:] {
		if index == len(parts)-2 {
			return strings.HasSuffix(value, part)
		}
		at := strings.Index(value, part)
		if at < 0 {
			return false
		}
		value = value[at+len(part):]
	}
	return value == ""
}

func compactJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

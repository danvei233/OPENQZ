package master

import "context"

// NetworkRule describes a node firewall, port-forwarding or domain rule.
type NetworkRule struct {
	ControllerRuleID    string `json:"-"`
	ControllerTaskID    string `json:"-"`
	Kind                string `json:"kind"`
	Name                string `json:"name"`
	Direction           string `json:"direction,omitempty"`
	Method              string `json:"method,omitempty"`
	IP                  string `json:"ip,omitempty"`
	Port                string `json:"port,omitempty"`
	Protocol            string `json:"protocol,omitempty"`
	Priority            string `json:"priority,omitempty"`
	SourcePort          string `json:"sourcePort,omitempty"`
	DestinationPort     string `json:"destinationPort,omitempty"`
	DestinationIP       string `json:"destinationIP,omitempty"`
	Domain              string `json:"domain,omitempty"`
	LegacySystem        bool   `json:"legacySystem,omitempty"`
	LegacyPublicAddress string `json:"legacyPublicAddress,omitempty"`
}

type InstanceNetworkRule struct {
	ID         string       `json:"id"`
	InstanceID string       `json:"instanceId"`
	State      string       `json:"state"`
	TaskID     string       `json:"taskId,omitempty"`
	NodeID     string       `json:"nodeId,omitempty"`
	Message    string       `json:"message,omitempty"`
	Location   RuleLocation `json:"-"`
	Rule       NetworkRule  `json:"rule"`
}

// RuleLocation retains the endpoint that accepted a rule, so later node changes
// and VM migrations keep cleanup directed at that endpoint.
type RuleLocation struct {
	NodeID     string `json:"nodeId"`
	Type       string `json:"type"`
	URL        string `json:"url"`
	ForwardURL string `json:"forwardUrl"`
	PortPool   string `json:"portPool,omitempty"`
	// LegacyPort retains the VM-node dispatch of the QZ KVM port API.
	// The alias fields protect port allocation and are never dispatch targets.
	LegacyPort             bool   `json:"legacyPort,omitempty"`
	LegacyPortPreviousURL  string `json:"legacyPortPreviousUrl,omitempty"`
	LegacyPortAllocatorURL string `json:"legacyPortAllocatorUrl,omitempty"`
}

func NetworkRuleLocation(node Node) RuleLocation {
	forwarding, _ := node.Options["forward_url"].(string)
	pool, _ := node.Options["port_pool"].(string)
	return RuleLocation{NodeID: node.ID, Type: node.Type, URL: node.URL, ForwardURL: forwarding, PortPool: pool}
}

func networkRuleDispatchLocation(node Node, kind string) RuleLocation {
	location := NetworkRuleLocation(node)
	if node.Type == "kvm" && kind == "domain" {
		location.ForwardURL = ""
	}
	if node.Type == "kvm" && kind == "port" {
		location.LegacyPort = true
		location.LegacyPortAllocatorURL = location.ForwardURL
		location.ForwardURL = ""
	}
	return location
}

func (location RuleLocation) Apply(node Node) Node {
	node.Type, node.URL = location.Type, location.URL
	node.Options = map[string]any{"forward_url": location.ForwardURL}
	if location.PortPool != "" {
		node.Options["port_pool"] = location.PortPool
	}
	return node
}

type NetworkRuleReapplyPlan struct {
	Task           Task                `json:"task"`
	Source         InstanceNetworkRule `json:"source"`
	SourceLocation RuleLocation        `json:"sourceLocation"`
	Target         RuleLocation        `json:"target"`
	TargetRule     NetworkRule         `json:"targetRule"`
	Phase          string              `json:"phase"`
}

type NetworkRuleClient interface {
	ApplyNetworkRule(context.Context, Node, Instance, NetworkRule, bool) error
}

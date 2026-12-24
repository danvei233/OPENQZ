package master

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type ConsoleDetails struct {
	WebRemote               bool           `json:"webRemote,omitempty"`
	VirtualType             string         `json:"-"`
	ControllerVersion       string         `json:"controllerVersion"`
	MonitorHistorySupported bool           `json:"monitorHistorySupported,omitempty"`
	AreaName                string         `json:"areaName,omitempty"`
	LineName                string         `json:"lineName,omitempty"`
	OSName                  string         `json:"osName,omitempty"`
	Traffic                 string         `json:"traffic,omitempty"`
	PublicAddress           string         `json:"publicAddress,omitempty"`
	RemoteAddress           string         `json:"remoteAddress,omitempty"`
	Usage                   map[string]int `json:"usage"`
}

var consoleDNS = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func ConsoleAddress(value string) string {
	value = strings.TrimSpace(value)
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		return ip.String()
	}
	labels := strings.Split(strings.TrimSuffix(value, "."), ".")
	if len(value) > 253 || len(labels) < 2 || !strings.ContainsAny(labels[len(labels)-1], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return ""
	}
	for _, label := range labels {
		if !consoleDNS.MatchString(label) {
			return ""
		}
	}
	return value
}

func consolePublicAddress(value string) string {
	value = ConsoleAddress(value)
	if ip, err := netip.ParseAddr(value); err == nil {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return ""
		}
	}
	return value
}

func (s *Service) PortalConsole(ctx context.Context, instance Instance) (ConsoleDetails, error) {
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return ConsoleDetails{}, err
	}
	out := ConsoleDetails{VirtualType: node.Type, ControllerVersion: "青州", Usage: map[string]int{}}
	hostID, _, err := ControllerIDs(node, instance)
	if err != nil {
		return ConsoleDetails{}, err
	}
	if hostID > 0 {
		out.WebRemote = remotePlatform(node.Type) != ""
		out.ControllerVersion = "新的"
		out.MonitorHistorySupported = true
	}
	text := func(data map[string]any, key string) string {
		x, _ := data[key].(string)
		return strings.TrimSpace(x)
	}
	area := text(node.Options, "area_id")
	if line, err := s.repo.Resource(ctx, "lines", text(node.Options, "line_id")); err == nil {
		out.LineName = text(line, "name")
		if id := text(line, "areaId"); id != "" {
			area = id
		}
	}
	if region, err := s.repo.Resource(ctx, "areas", area); err == nil {
		out.AreaName = text(region, "name")
	}
	if hostID > 0 {
		if images, err := s.ManagedTemplates(ctx, hostID, node.Type); err == nil {
			for _, image := range images {
				if instance.OSType != "" && strings.EqualFold(instance.OSType, "windows") != (image.OSType == "windows") {
					continue
				}
				if instance.MatchesManagedTemplate(node.Type, image.FileName, image.SystemID) {
					out.OSName = image.Name
					break
				}
			}
		}
	} else if images, err := s.repo.Resources(ctx, "images"); err == nil {
		for _, image := range images {
			name := text(image, "fileName")
			if name == instance.OS && text(image, "osType") == instance.OSType {
				out.OSName = text(image, "name")
				break
			}
		}
	}
	if value := instance.Network["traffic"]; value != nil {
		out.Traffic = fmt.Sprint(value)
	}
	for _, kind := range []string{"snapshot", "backup"} {
		if rows, err := s.repo.RecoveryPoints(ctx, instance.ID, kind); err == nil {
			out.Usage[kind] = 0
			for _, row := range rows {
				if row.State != "failed" {
					out.Usage[kind]++
				}
			}
		}
	}
	var rules []InstanceNetworkRule
	if repo, ok := s.repo.(networkRuleRepository); ok {
		if rows, err := repo.NetworkRules(ctx, instance.ID); err == nil {
			rules = rows
			keys := map[string]string{"port": "portMapping", "firewall": "firewall", "domain": "domain"}
			for _, key := range keys {
				out.Usage[key] = 0
			}
			for _, row := range rows {
				if key := keys[row.Rule.Kind]; key != "" && row.State != "failed" && !row.Rule.LegacySystem {
					out.Usage[key]++
				}
			}
		}
	}
	nat := fmt.Sprint(instance.Network["is_nat"])
	isNAT := nat == "true" || nat == "1"
	if isNAT {
		forward := text(node.Options, "forward_url")
		if forward != "" && !strings.Contains(forward, "://") {
			forward = "http://" + forward
		}
		if parsed, err := url.Parse(forward); err == nil && parsed.User == nil {
			out.PublicAddress = consolePublicAddress(parsed.Hostname())
		}
	}
	for _, key := range []string{"eth1", "ipv4", "ipv6"} {
		nic, _ := instance.Network[key].(map[string]any)
		if out.PublicAddress == "" {
			out.PublicAddress = consolePublicAddress(text(nic, "public_ip"))
		}
		if out.PublicAddress == "" && !isNAT {
			out.PublicAddress = consolePublicAddress(text(nic, "ip"))
		}
	}
	if !isNAT {
		out.RemoteAddress = out.PublicAddress
		return out, nil
	}
	target := "22"
	if strings.EqualFold(instance.OSType, "windows") {
		target = "3389"
	}
	host, port, match := "", "", 0
	for _, row := range rules {
		rule := row.Rule
		if row.State != "ready" || row.NodeID != node.ID || !rule.LegacySystem || rule.Kind != "port" ||
			rule.DestinationPort != target || strings.EqualFold(rule.Protocol, "udp") {
			continue
		}
		number, err := strconv.Atoi(rule.SourcePort)
		if err != nil || number < 1 || number > 65535 {
			continue
		}
		host = out.PublicAddress
		if host == "" {
			host = consolePublicAddress(rule.LegacyPublicAddress)
		}
		port = strconv.Itoa(number)
		match++
	}
	if match == 1 && host != "" {
		out.PublicAddress = host
		out.RemoteAddress = net.JoinHostPort(host, port)
	}
	return out, nil
}

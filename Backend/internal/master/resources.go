package master

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"openqz/domain"
)

var resourceIdentityFields = map[string]string{
	"areas": "name", "lines": "name", "ip-pools": "name",
	"public-ips": "ip", "private-ips": "ip", "nat-ips": "ip",
	"images": "name", "products": "name",
}

func resourceValidKind(kind string) bool { _, ok := resourceIdentityFields[kind]; return ok }
func (s *Service) Resources(ctx context.Context, kind string) ([]map[string]any, error) {
	if !resourceValidKind(kind) {
		return nil, ErrInvalid
	}
	return s.repo.Resources(ctx, kind)
}
func (s *Service) validateResource(ctx context.Context, kind string, data, patch map[string]any) error {
	field, ok := resourceIdentityFields[kind]
	if !ok {
		return ErrInvalid
	}
	value, ok := data[field].(string)
	value = strings.TrimSpace(value)
	if !ok || value == "" || len(value) > 255 {
		return ErrInvalid
	}
	data[field] = value
	// New records require these fields. Legacy records can still receive unrelated patches.
	required := func(key string) bool {
		_, changed := patch[key]
		return patch == nil || changed
	}
	if kind == "images" {
		fileName, _ := data["fileName"].(string)
		osType, _ := data["osType"].(string)
		if !validOS(fileName, osType, "validation-password") {
			return fmt.Errorf("%w: 请填写有效的镜像文件名和系统类型", ErrInvalid)
		}
		if err := validateResourceNumbers(data, map[string]resourceNumber{
			"limitCpu": {0, 256, true}, "limitMemory": {0, 2048, false},
			"limitMemoryMB": {0, 2097152, true}, "sort": {-2147483648, 2147483647, true},
		}); err != nil {
			return err
		}
	}
	if kind == "products" {
		if price, exists := data["price"]; exists {
			if _, ok := ProductPrice(price); !ok {
				return fmt.Errorf("%w: 套餐月价须为非负金额，整数最多 14 位，小数最多 2 位", ErrInvalid)
			}
		} else {
			data["price"] = 0
		}
		if data["cpu"] == nil || data["memoryGB"] == nil {
			return fmt.Errorf("%w: 请填写 CPU 核数和内存", ErrInvalid)
		}
		if err := validateResourceNumbers(data, map[string]resourceNumber{
			"cpu": {1, 256, true}, "memoryGB": {0.125, 2048, false},
			"dataDiskGB": {0, 131072, true}, "cpuLimit": {1, 100, true},
			"bandwidth": {0, 10000000, true}, "trafficGB": {0, 2147483647, true},
			"gpuCapacity": {0, 1024, true}, "gpuResolution": {0, 4, true},
			"backupNum": {0, 1000, true}, "snapshotNum": {0, 1000, true},
			"ipNum": {0, 4096, true}, "portNum": {0, 65535, true}, "domainNum": {0, 10000, true},
		}); err != nil {
			return err
		}
	}
	if strings.HasSuffix(kind, "ips") {
		if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
			return fmt.Errorf("%w: IPv4 地址无效", ErrInvalid)
		}
		if kind == "nat-ips" && !ValidNATAddress(value) {
			return fmt.Errorf("%w: NAT 地址须在 %s 网段", ErrInvalid, NATNetworkCIDR)
		}
		for _, field := range []struct{ key, label string }{{"netmask", "掩码"}, {"gateway", "网关"}} {
			raw, _ := data[field.key].(string)
			address := strings.TrimSpace(raw)
			if kind == "public-ips" && required(field.key) && address == "" {
				return fmt.Errorf("%w: 请填写公网 IP %s", ErrInvalid, field.label)
			}
			if raw != "" {
				if ip := net.ParseIP(address); ip == nil || ip.To4() == nil {
					return fmt.Errorf("%w: 网络地址无效", ErrInvalid)
				}
			}
		}
	}
	reference := func(key, target string) error {
		id, _ := data[key].(string)
		if id == "" {
			return nil
		}
		_, err := s.repo.Resource(ctx, target, id)
		return err
	}
	if kind == "lines" {
		for key, allowed := range map[string][]string{
			"controllerPolicy": {"auto", "managed", "legacy"},
			"imagePolicy":      {"union", "intersection"},
			"schedulePolicy":   {"resources", "count"},
		} {
			value, _ := data[key].(string)
			if _, ok := data[key]; ok && !slices.Contains(allowed, value) {
				return fmt.Errorf("%w: 线路策略 %s 的值无效", ErrInvalid, key)
			}
		}
		cidr, _ := data["natCidr"].(string)
		gateway, _ := data["natGateway"].(string)
		if (cidr != "" || gateway != "") && !ValidSubnet(cidr, gateway) {
			return domain.ErrSubnet
		}
		if area, _ := data["areaId"].(string); required("areaId") && strings.TrimSpace(area) == "" {
			return fmt.Errorf("%w: 请选择所属地区", ErrInvalid)
		}
		if err := reference("areaId", "areas"); err != nil {
			return err
		}
		if images, exists := data["imageIds"]; exists && images != nil {
			values, ok := images.([]any)
			if !ok {
				return ErrInvalid
			}
			for _, value := range values {
				id, ok := value.(string)
				if !ok {
					return ErrInvalid
				}
				if _, err := s.repo.Resource(ctx, "images", id); err != nil {
					return err
				}
			}
		}
	}
	if kind == "public-ips" || kind == "private-ips" {
		if err := reference("poolId", "ip-pools"); err != nil {
			return err
		}
	}
	return nil
}

var productAmount = regexp.MustCompile(`^[0-9]{1,14}(\.[0-9]{1,2})?$`)

// ProductPrice formats Lightboat's DECIMAL(16,2) in yuan without rounding a
// malformed amount into a different sale price. Imported rows can use strings.
func ProductPrice(raw any) (string, bool) {
	var value string
	switch v := raw.(type) {
	case float64:
		value = strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		value = strconv.Itoa(v)
	case string:
		value = strings.TrimSpace(v)
	}
	if !productAmount.MatchString(value) {
		return "", false
	}
	whole, fraction, _ := strings.Cut(value, ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	return whole + "." + (fraction + "00")[:2], true
}

type resourceNumber struct {
	min, max float64
	integer  bool
}

func validateResourceNumbers(data map[string]any, fields map[string]resourceNumber) error {
	for key, limits := range fields {
		raw, exists := data[key]
		if !exists {
			continue
		}
		var value float64
		switch number := raw.(type) {
		case float64:
			value = number
		case int:
			value = float64(number)
		default:
			return domain.InvalidNumber(key, limits.min, limits.max, limits.integer)
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value < limits.min || value > limits.max || limits.integer && math.Trunc(value) != value {
			return domain.InvalidNumber(key, limits.min, limits.max, limits.integer)
		}
	}
	return nil
}
func (s *Service) SaveResource(ctx context.Context, kind, id string, data map[string]any, create bool) (map[string]any, error) {
	if !resourceValidKind(kind) {
		return nil, ErrInvalid
	}
	if data == nil {
		return nil, ErrInvalid
	}
	delete(data, "_legacy_ip_order")
	var patch map[string]any
	if create {
		var err error
		id, err = s.nextID(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		old, err := s.repo.Resource(ctx, kind, id)
		if err != nil {
			return nil, err
		}
		if canonical, ok := old["id"].(string); ok {
			id = canonical
		}
		if ip, ok := data["ip"].(string); ok && strings.TrimSpace(ip) != old["ip"] {
			delete(old, "_legacy_ip_order")
		}
		for key, value := range data {
			old[key] = value
		}
		patch = data
		data = old
	}
	delete(data, "id")
	delete(data, "createdAt")
	delete(data, "updatedAt")
	if err := s.validateResource(ctx, kind, data, patch); err != nil {
		return nil, err
	}
	if err := s.repo.SaveResource(ctx, kind, id, data, create); err != nil {
		return nil, err
	}
	data["id"] = id
	return data, nil
}
func (s *Service) DeleteResource(ctx context.Context, kind, id string) error {
	if !resourceValidKind(kind) {
		return ErrInvalid
	}
	return s.repo.DeleteResource(ctx, kind, id)
}
func (s *Service) BatchIPResources(ctx context.Context, kind string, data map[string]any) ([]map[string]any, error) {
	if kind != "public-ips" && kind != "private-ips" && kind != "nat-ips" {
		return nil, ErrInvalid
	}
	first, _ := data["start"].(string)
	last, _ := data["end"].(string)
	startIP := net.ParseIP(first).To4()
	endIP := net.ParseIP(last).To4()
	if startIP == nil || endIP == nil {
		return nil, ErrInvalid
	}
	start, end := binary.BigEndian.Uint32(startIP), binary.BigEndian.Uint32(endIP)
	if end < start || end-start > 4095 {
		return nil, ErrInvalid
	}
	rows := make([]map[string]any, 0, end-start+1)
	for address := uint64(start); address <= uint64(end); address++ {
		entry := map[string]any{}
		for key, value := range data {
			if key != "start" && key != "end" && key != "createdAt" && key != "updatedAt" {
				entry[key] = value
			}
		}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, uint32(address))
		entry["ip"] = ip.String()
		if err := s.validateResource(ctx, kind, entry, nil); err != nil {
			return nil, err
		}
		rows = append(rows, entry)
	}
	if repo, ok := s.repo.(interface {
		AllocateIDs(context.Context, int) ([]string, error)
	}); ok {
		ids, err := repo.AllocateIDs(ctx, len(rows))
		if err != nil {
			return nil, err
		}
		for i, id := range ids {
			rows[i]["id"] = id
		}
	} else {
		return nil, ErrInvalid
	}
	if err := s.repo.BatchResources(ctx, kind, rows); err != nil {
		return nil, err
	}
	return rows, nil
}

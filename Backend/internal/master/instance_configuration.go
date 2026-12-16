package master

import (
	"fmt"
	"math"
	"net"

	"openqz/domain"
)

type configurationRange struct{ min, max float64 }

var configurationNumbers = map[string]configurationRange{
	"cpu_limit": {1, 100}, "ram_start": {0, 2097152},
	"os_size": {0, 131072}, "os_iops_max": {0, 2147483647}, "data_iops_max": {0, 2147483647},
	"os_disk_maxiops": {0, 2147483647}, "data_disk_maxiops": {0, 2147483647},
	"os_read": {0, 2147483647}, "os_write": {0, 2147483647},
	"data_read": {0, 2147483647}, "data_write": {0, 2147483647},
	"bandwidth_in": {0, 10000000}, "bandwidth": {0, 10000000},
	"vlanid1": {0, 4094}, "vlanid2": {0, 4094},
	"resolution": {0, 4}, "gpu_capacity": {0, 1024},
	"metal": {1, 2}, "is_vnc": {1, 2},
}

var configurationFlags = map[string]bool{
	"memory_dynamic": true, "diff_disk": true, "open_gpu": true, "is_nat": true,
}

var configurationNetworkKeys = []string{"bandwidth", "vlanid1", "vlanid2", "is_nat"}

// InstanceConfiguration exposes editable values from the persisted creation snapshot.
func InstanceConfiguration(network map[string]any) map[string]any {
	options, _ := network["_qz_creation_options"].(map[string]any)
	result := map[string]any{}
	for key, value := range options {
		_, numeric := configurationNumbers[key]
		switch {
		case numeric:
			result[key] = imageNumber(value)
		case configurationFlags[key]:
			result[key] = configurationFlag(value)
		case key == "mdevid":
			result[key] = fmt.Sprint(value)
		}
	}
	for _, key := range configurationNetworkKeys {
		if value, ok := network[key]; ok {
			if configurationFlags[key] {
				result[key] = configurationFlag(value)
			} else {
				result[key] = imageNumber(value)
			}
		}
	}
	return result
}

func configuredOptions(original, changes map[string]any, memoryMB int) (map[string]any, error) {
	result := make(map[string]any, len(original)+len(changes))
	for key, value := range original {
		result[key] = value
	}
	for key, raw := range changes {
		if limits, ok := configurationNumbers[key]; ok {
			var number float64
			switch value := raw.(type) {
			case float64:
				number = value
			case int:
				number = float64(value)
			default:
				return nil, domain.InvalidNumber(key, limits.min, limits.max, true)
			}
			if math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < limits.min || number > limits.max {
				return nil, domain.InvalidNumber(key, limits.min, limits.max, true)
			}
			result[key] = int(number)
			continue
		}
		if configurationFlags[key] {
			flag, ok := raw.(bool)
			if !ok {
				return nil, fmt.Errorf("%w: 请为%s选择开启或关闭", ErrInvalid, domain.FieldName(key))
			}
			result[key] = flag
			continue
		}
		if key == "mdevid" {
			id, ok := raw.(string)
			if !ok || len(id) > 160 {
				return nil, ErrInvalid
			}
			for _, char := range id {
				if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.' || char == ':') {
					return nil, ErrInvalid
				}
			}
			result[key] = id
			continue
		}
		return nil, fmt.Errorf("%w: 云主机配置项无法识别，请刷新页面后重新填写", ErrInvalid)
	}
	if configurationFlag(result["memory_dynamic"]) {
		minimum := imageNumber(result["ram_start"])
		if minimum < 128 || minimum > float64(memoryMB) {
			return nil, fmt.Errorf("%w: 动态内存起始值须在 128 MB 与实例内存之间", ErrInvalid)
		}
	}
	return result, nil
}

func configurationFlag(value any) bool {
	return value == true || value == 1 || value == float64(1) || value == "1"
}

func ConfigurationNetwork(network, options, changes map[string]any) map[string]any {
	result := make(map[string]any, len(network)+1)
	for key, value := range network {
		result[key] = value
	}
	for _, key := range configurationNetworkKeys {
		if value, exists := changes[key]; exists {
			result[key] = value
		}
	}
	result["_qz_creation_options"] = options
	return result
}

func InstanceIPAddresses(network map[string]any) []string {
	result := []string{}
	seen := map[string]bool{}
	add := func(value any) {
		if item, ok := value.(map[string]any); ok {
			value = item["ip"]
		}
		address, ok := value.(string)
		if ok && net.ParseIP(address) != nil && !seen[address] {
			result = append(result, address)
			seen[address] = true
		}
	}
	for _, key := range []string{"eth1", "eth2"} {
		nic, _ := network[key].(map[string]any)
		add(nic["ip"])
		add(nic["public_ip"])
		if addresses, ok := nic["attachip"].([]any); ok {
			for _, address := range addresses {
				add(address)
			}
		}
	}
	if addresses, ok := network["otherip"].([]any); ok {
		for _, address := range addresses {
			add(address)
		}
	}
	return result
}

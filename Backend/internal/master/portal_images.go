package master

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type PortalImage struct {
	SystemID string `json:"systemId,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	FileName string `json:"fileName"`
	OSType   string `json:"osType"`
	Family   string `json:"family"`
}

func (s *Service) PortalImages(ctx context.Context, principal Principal, id string) ([]PortalImage, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return nil, err
	}
	hostID, _, err := ControllerIDs(node, instance)
	if err != nil {
		return nil, err
	}
	if hostID > 0 {
		return s.ManagedTemplates(ctx, hostID, node.Type, instance.OSType)
	}
	lineID, _ := node.Options["line_id"].(string)
	return s.LineImages(ctx, lineID, instance.CPU, instance.MemoryMB)
}

// LineImages applies the legacy catalog and its hardware limits before provisioning.
func (s *Service) LineImages(ctx context.Context, lineID string, cpu, memoryMB int) ([]PortalImage, error) {
	result := make([]PortalImage, 0)
	if lineID == "" {
		return result, nil
	}
	line, err := s.repo.Resource(ctx, "lines", lineID)
	if err != nil {
		return nil, err
	}
	if line["disabled"] == true {
		return result, nil
	}
	allowed := make(map[string]bool)
	imageIDs, _ := line["imageIds"].([]any)
	for _, imageID := range imageIDs {
		if value, ok := imageID.(string); ok {
			allowed[value] = true
		}
	}
	images, err := s.repo.Resources(ctx, "images")
	if err != nil {
		return nil, err
	}
	sort.SliceStable(images, func(i, j int) bool {
		return imageNumber(images[i]["sort"]) < imageNumber(images[j]["sort"])
	})
	families := map[string]string{"windows": "Windows", "centos": "CentOS", "ubuntu": "Ubuntu", "debian": "Debian"}
	for _, image := range images {
		imageID, _ := image["id"].(string)
		name, _ := image["name"].(string)
		fileName, _ := image["fileName"].(string)
		osType, _ := image["osType"].(string)
		minimumMemory := imageNumber(image["limitMemory"]) * 1024
		if value, exists := image["limitMemoryMB"]; exists {
			minimumMemory = imageNumber(value)
		}
		if !allowed[imageID] || image["disabled"] == true || families[osType] == "" || !validImage.MatchString(fileName) || strings.TrimSpace(name) == "" ||
			imageNumber(image["limitCpu"]) > float64(cpu) || minimumMemory > float64(memoryMB) {
			continue
		}
		result = append(result, PortalImage{ID: imageID, Name: name, FileName: fileName, OSType: osType, Family: families[osType]})
	}
	return result, nil
}

func imageNumber(value any) float64 {
	switch number := value.(type) {
	case float64:
		return number
	case int:
		return float64(number)
	case json.Number:
		result, _ := number.Float64()
		return result
	case string:
		result, _ := strconv.ParseFloat(number, 64)
		return result
	default:
		return 0
	}
}

func (s *Service) validatePortalReinstallImage(ctx context.Context, principal Principal, id, name, osType string) error {
	images, err := s.PortalImages(ctx, principal, id)
	if err != nil {
		return err
	}
	for _, image := range images {
		if image.FileName == name && image.OSType == osType {
			return nil
		}
	}
	return ErrForbidden
}

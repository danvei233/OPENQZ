// Package plugin defines the rules for selecting plugins to start.
package plugin

import (
	"errors"
	"fmt"
	"sort"

	"github.com/Masterminds/semver/v3"
)

var ErrMissing = errors.New("plugin not found")

type Node struct {
	Version       string
	Dependencies  map[string]string
	Running       bool
	InvalidReason string
	Contracts     []string
}

type ContractConflict struct {
	Contract, Owner, Candidate string
}

func (e *ContractConflict) Error() string {
	return fmt.Sprintf("contract %s is reserved by %s; disable it before enabling %s", e.Contract, e.Owner, e.Candidate)
}

// CheckExclusive checks the full activation plan before any process starts.
// reserved lists existing owners in priority order.
func CheckExclusive(order, reserved []string, graph map[string]Node) error {
	owners := map[string]string{}
	for _, name := range reserved {
		for _, contract := range graph[name].Contracts {
			if owners[contract] == "" {
				owners[contract] = name
			}
		}
	}
	for _, name := range order {
		for _, contract := range graph[name].Contracts {
			if owner := owners[contract]; owner != "" && owner != name {
				return &ContractConflict{contract, owner, name}
			}
			owners[contract] = name
		}
	}
	return nil
}

// StartOrder returns a dependency-first plan, or no plan if any edge fails.
// Running plugins satisfy edges but require no startup action.
func StartOrder(target string, graph map[string]Node) ([]string, error) {
	seen := map[string]uint8{}
	var order []string
	var visit func(string) error
	visit = func(name string) error {
		switch seen[name] {
		case 1:
			return fmt.Errorf("dependency cycle at %s", name)
		case 2:
			return nil
		}
		node, ok := graph[name]
		if !ok {
			return fmt.Errorf("%s: %w", name, ErrMissing)
		}
		if node.InvalidReason != "" {
			return errors.New(node.InvalidReason)
		}
		if node.Running {
			return nil
		}
		seen[name] = 1
		keys := make([]string, 0, len(node.Dependencies))
		for dep := range node.Dependencies {
			keys = append(keys, dep)
		}
		sort.Strings(keys)
		for _, dep := range keys {
			n, ok := graph[dep]
			if !ok {
				return fmt.Errorf("missing dependency: %s", dep)
			}
			constraint, e := semver.NewConstraint(node.Dependencies[dep])
			version, ve := semver.StrictNewVersion(n.Version)
			if e != nil || ve != nil || !constraint.Check(version) {
				return fmt.Errorf("%s: incompatible dependency %s", name, dep)
			}
			if e := visit(dep); e != nil {
				return e
			}
		}
		seen[name] = 2
		order = append(order, name)
		return nil
	}
	if err := visit(target); err != nil {
		return nil, err
	}
	return order, nil
}

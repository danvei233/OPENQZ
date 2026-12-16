package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	contracts "openqz/controller/Interface"
)

const BaseContract = "plugin"

func (c Contract) BuiltIn() bool { return contracts.BuiltIn(c.Name) }

func (c Contract) Unique() bool {
	return c.Name != BaseContract && (c.Exclusive == nil || *c.Exclusive)
}

func (c Contract) RoutePrefix() string {
	if !c.Unique() || len(c.Routes) == 0 {
		return ""
	}
	if c.Prefix != "" {
		return c.Prefix
	}
	return "/c/" + c.Name
}

func ValidateContract(c Contract, existing Contracts) error {
	if !ident.MatchString(c.Name) || !filepath.IsLocal(c.Name+".json") {
		return errors.New("invalid contract name")
	}
	if c.Prefix != "" && (!strings.HasPrefix(c.Prefix, "/c/") || !ident.MatchString(strings.TrimPrefix(c.Prefix, "/c/"))) {
		return errors.New("prefix must have the form /c/<name>")
	}
	if len(c.Description) > 16384 {
		return errors.New("contract description exceeds 16 KiB")
	}
	for name, other := range existing {
		if name != c.Name && strings.EqualFold(name, c.Name) {
			return fmt.Errorf("contract name conflicts with %s", name)
		}
		if prefix := c.RoutePrefix(); name != c.Name && prefix != "" && strings.EqualFold(other.RoutePrefix(), prefix) {
			return fmt.Errorf("route prefix is already assigned to %s", name)
		}
	}
	if _, err := validateRoutes(c.Routes); err != nil {
		return err
	}
	seen := make(map[string]bool, len(c.Functions))
	for _, fn := range c.Functions {
		if !ident.MatchString(fn) || seen[fn] {
			return fmt.Errorf("invalid or duplicate function %q", fn)
		}
		seen[fn] = true
	}
	return nil
}

func WriteContract(dir string, contract Contract) error {
	data, err := json.MarshalIndent(contract, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".contract-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(append(data, '\n'))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, contract.Name+".json"))
}

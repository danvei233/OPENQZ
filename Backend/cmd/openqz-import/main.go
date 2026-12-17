package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"openqz/internal/legacyqz"
	"openqz/internal/store"
)

func main() {
	input := flag.String("source", "", "read-only legacy JSON snapshot")
	config := flag.String("config", "", "installed OpenQZ master JSON config; defaults to a read-only preview")
	dryRun := flag.Bool("dry-run", false, "check installed master and import into a disposable database")
	target := flag.String("output", "", "new SQLite database path (must not exist)")
	reconcile := flag.String("reconcile-ports", "", "preview legacy port repair against an existing SQLite database")
	ipOrder := flag.String("restore-ip-order", "", "preview restoring legacy IP allocation order in an offline OpenQZ SQLite copy")
	quota := flag.String("restore-reinstall-quota", "", "preview restoring legacy daily reinstall quotas in a migrated offline OpenQZ SQLite copy")
	credentials := flag.String("restore-credentials", "", "restore missing legacy instance credentials in an offline OpenQZ SQLite copy")
	apply := flag.Bool("apply", false, "commit the selected migration or repair")
	lightboat := flag.Bool("lightboat-ids", false, "restore billing IDs from the original snapshot on an installed master")
	flag.Parse()
	var err error
	switch {
	case *lightboat && *config == "":
		err = errors.New("-lightboat-ids requires -config")
	case *dryRun && (*apply || *config == ""):
		err = errors.New("-dry-run requires -config and excludes -apply")
	case *config != "" && (*target != "" || *reconcile != "" || *credentials != "" || *ipOrder != "" || *quota != ""):
		err = errors.New("-config is exclusive with output and repair modes")
	case *lightboat:
		err = runMasterMode(*input, *config, *apply, os.Stdout, true)
	case *config != "":
		err = runMaster(*input, *config, *apply, os.Stdout)
	case *quota != "" && (*target != "" || *reconcile != "" || *credentials != "" || *ipOrder != ""):
		err = errors.New("-restore-reinstall-quota is exclusive with other repair modes")
	case *quota != "":
		var tables map[string][]map[string]string
		if tables, err = loadSnapshot(*input); err == nil {
			var changed int
			if changed, err = store.ReconcileLegacyReinstallQuota(context.Background(), *quota, tables, *apply); err == nil {
				err = writeReport(os.Stdout, map[string]any{"apply": *apply, "rows": changed})
			}
		}
	case *ipOrder != "" && (*target != "" || *reconcile != "" || *credentials != ""):
		err = errors.New("-restore-ip-order is exclusive with -output, -reconcile-ports and -restore-credentials")
	case *ipOrder != "":
		var tables map[string][]map[string]string
		if tables, err = loadSnapshot(*input); err == nil {
			var changed int
			if changed, err = store.ReconcileLegacyIPOrder(context.Background(), *ipOrder, tables, *apply); err == nil {
				err = writeReport(os.Stdout, map[string]any{"apply": *apply, "rows": changed})
			}
		}
	case *credentials != "" && (*target != "" || *reconcile != "" || !*apply):
		err = errors.New("-restore-credentials requires -apply and is exclusive with -output and -reconcile-ports")
	case *credentials != "":
		err = runCredentialRestore(*input, *credentials, os.Stdout)
	case *reconcile != "" && *target != "":
		err = errors.New("-reconcile-ports and -output are mutually exclusive")
	case *reconcile != "":
		err = runPortRepair(*input, *reconcile, *apply, os.Stdout)
	case *apply:
		err = errors.New("-apply requires -config, -reconcile-ports, -restore-credentials, -restore-ip-order or -restore-reinstall-quota")
	default:
		err = run(*input, *target, os.Stdout)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func runMaster(input, path string, apply bool, output io.Writer) error {
	return runMasterMode(input, path, apply, output, false)
}

func runMasterMode(input, path string, apply bool, output io.Writer, lightboat bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var config struct {
		Driver string `json:"dbDriver"`
		DSN    string `json:"dbDSN"`
		Key    string `json:"storageKey"`
	}
	if json.Unmarshal(data, &config) != nil || config.DSN == "" || config.Driver == "" {
		return errors.New("expected an installed OpenQZ config with dbDriver and dbDSN")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(config.Key))
	if err != nil || len(key) != 32 {
		return errors.New("config storageKey must be a Base64-encoded 32-byte key")
	}
	tables, err := loadSnapshot(input)
	if err != nil {
		return err
	}
	if lightboat {
		ids := legacyqz.ExternalIDs(tables)
		if err := store.RestoreLightboatIDs(context.Background(), config.Driver, config.DSN, key, ids, apply); err != nil {
			return err
		}
		return writeReport(output, map[string]any{"apply": apply, "sourceHosts": len(ids["instance"])})
	}
	report := new(legacyqz.Report)
	batch, err := legacyqz.PrepareForMaster(tables, report)
	if err != nil {
		return err
	}
	if err = store.ImportLegacyMaster(context.Background(), config.Driver, config.DSN, key, batch, report, apply); err != nil {
		return err
	}
	return writeReport(output, report)
}

func loadSnapshot(input string) (map[string][]map[string]string, error) {
	if input == "" {
		return nil, errors.New("-source is required")
	}
	source, err := os.Open(input)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	const maxSnapshot = 128 << 20
	stat, err := source.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxSnapshot {
		return nil, errors.New("source must be a regular snapshot file no larger than 128 MiB")
	}
	decoder := json.NewDecoder(io.LimitReader(source, maxSnapshot))
	var tables map[string][]map[string]string
	if err = decoder.Decode(&tables); err != nil {
		return nil, fmt.Errorf("invalid snapshot JSON: %w", err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, errors.New("snapshot contains additional or malformed data")
	}
	return tables, nil
}

func runPortRepair(input, target string, apply bool, output io.Writer) error {
	tables, err := loadSnapshot(input)
	if err != nil {
		return err
	}
	results, err := store.ReconcileLegacyPorts(context.Background(), target, tables, apply)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, item := range results {
		counts[item.Outcome]++
	}
	return writeReport(output, struct {
		Apply   bool                     `json:"apply"`
		Counts  map[string]int           `json:"counts"`
		Results []store.LegacyPortRepair `json:"results"`
	}{apply, counts, results})
}

func run(input, target string, output io.Writer) error {
	if input == "" || target == "" {
		return errors.New("-source and -output are required")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("OPENQZ_STORAGE_KEY")))
	if err != nil || len(key) != 32 {
		return errors.New("OPENQZ_STORAGE_KEY must be a Base64-encoded 32-byte key")
	}
	tables, err := loadSnapshot(input)
	if err != nil {
		return err
	}
	report := &legacyqz.Report{}
	batch, err := legacyqz.Prepare(tables, report)
	if err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(target), ".openqz-import-*.db")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if err = out.Close(); err != nil {
		return err
	}
	repo, err := store.Open("sqlite", out.Name(), key)
	if err != nil {
		return err
	}
	importErr := repo.ImportLegacy(context.Background(), batch, report)
	if err = errors.Join(importErr, repo.Close()); err != nil {
		return err
	}
	if err = os.Link(out.Name(), target); err != nil {
		return fmt.Errorf("publish new database: %w", err)
	}
	return writeReport(output, report)
}

func runCredentialRestore(input, target string, output io.Writer) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("OPENQZ_STORAGE_KEY")))
	if err != nil || len(key) != 32 {
		return errors.New("OPENQZ_STORAGE_KEY must be a Base64-encoded 32-byte key")
	}
	tables, err := loadSnapshot(input)
	if err != nil {
		return err
	}
	hosts, ok := tables["host_vps"]
	if !ok {
		return errors.New("snapshot missing host_vps")
	}
	stat, err := os.Stat(target)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() == 0 {
		return errors.New("target must be an existing nonempty OpenQZ SQLite copy")
	}
	repo, err := store.Open("sqlite", target, key)
	if err != nil {
		return err
	}
	counts, restoreErr := repo.RestoreLegacyCredentials(context.Background(), hosts)
	if err := errors.Join(restoreErr, repo.Close()); err != nil {
		return err
	}
	return writeReport(output, counts)
}

func writeReport(output io.Writer, value any) error {
	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

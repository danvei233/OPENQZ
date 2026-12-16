package store

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"openqz/internal/master"
)

func TestMovingInstancePreservesUnverifiedRule(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/network-rules.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&nodeRow{}, &networkRuleRow{}); err != nil {
		t.Fatal(err)
	}
	nodes := []nodeRow{
		{ID: "source", Name: "Source", Type: "kvm", URL: "http://source.example"},
		{ID: "target", Name: "Target", Type: "kvm", URL: "http://target.example"},
	}
	if err := db.Create(&nodes).Error; err != nil {
		t.Fatal(err)
	}
	original := networkRuleRow{ID: "legacy", InstanceID: "vm", Kind: "firewall", ClaimKey: "legacy-claim", RuleJSON: "{}", State: "unverified", NodeID: "source", TaskID: "0",
		LocationJSON: `{"nodeId":"source","url":"http://source.example"}`, Message: "待核实"}
	verified := networkRuleRow{ID: "verified", InstanceID: "vm", Kind: "firewall", ClaimKey: "verified-claim", RuleJSON: "{}", State: "ready", NodeID: "source"}
	if err := db.Create(&[]networkRuleRow{original, verified}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateNetworkRuleLocations(db, master.Task{SourceNodeID: "source", TargetNodeID: "target"}, instanceRow{ID: "vm"}); err != nil {
		t.Fatal(err)
	}
	var saved networkRuleRow
	if err := db.First(&saved, "id = ?", original.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved != original {
		t.Fatalf("unverified rule changed after moving instance: %+v", saved)
	}
	saved = networkRuleRow{}
	if err := db.First(&saved, "id = ?", verified.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.State != "needs_reapply" || saved.NodeID != "target" {
		t.Fatalf("verified rule did not follow instance: %+v", saved)
	}
}

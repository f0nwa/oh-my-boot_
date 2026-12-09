package control

import (
	"context"
	"testing"
)

func TestNetworkDriverStore(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)
	mac := "a4:bb:6d:14:cb:f7"
	// The canonical schema supports a clean installation immediately.
	var driver string
	if _, err := store.AddMachine(ctx, mac, MachineEdit{Name: "preserved"}); err != nil {
		t.Fatal(err)
	}
	machines, err := store.Machines(ctx)
	if err != nil || len(machines) != 1 || machines[0].ID <= 0 || machines[0].NetworkDriver != "" {
		t.Fatalf("fresh machines=%+v %v", machines, err)
	}
	machineID := machines[0].ID
	ruleID, err := store.AddMacRule(ctx, MacRule{Prefixes: []string{"a4:bb:6d", "d4:be:d9"}, Title: "preserved rule"})
	if err != nil || ruleID <= 0 {
		t.Fatalf("add rule=%d %v", ruleID, err)
	}
	if err := store.Pool.QueryRow(ctx, "SELECT network_driver FROM mac_prefix_rules").Scan(&driver); err != nil || driver != "" {
		t.Fatalf("mac_prefix_rules default=%q %v", driver, err)
	}
	if _, err := store.Pool.Exec(ctx, "UPDATE mac_prefix_rules SET network_driver='other'"); err == nil {
		t.Fatal("mac_prefix_rules accepted invalid driver")
	}
	if err := store.SetMachineNetworkDriver(ctx, mac, "snp"); err != nil {
		t.Fatal(err)
	}
	if err := store.EditMachine(ctx, machineID, MachineEdit{Name: "renamed"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMachineImport(ctx, []machineImportChange{{MachineID: machineID, MAC: mac, Edit: MachineEdit{Name: "imported"}}}); err != nil {
		t.Fatal(err)
	}
	if added, err := store.AddMachine(ctx, mac, MachineEdit{}); err != nil || added {
		t.Fatalf("duplicate add=%v %v", added, err)
	}
	machines, err = store.Machines(ctx)
	if err != nil || len(machines) != 1 || machines[0].NetworkDriver != "snp" || machines[0].Name != "imported" {
		t.Fatalf("machines=%+v %v", machines, err)
	}
	if err := store.EditMacRule(ctx, MacRule{ID: ruleID, Prefixes: []string{"a4:bb:6d", "d4:be:d9"}, Title: "preserved rule", NetworkDriver: "ipxe"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMacRule(ctx, MacRule{Prefixes: []string{"bc:24:11"}, Title: "empty"}); err != nil {
		t.Fatal(err)
	}
	// Duplicate prefix across rules must fail with conflict.
	if _, err := store.AddMacRule(ctx, MacRule{Prefixes: []string{"d4:be:d9"}, Title: "conflict"}); err == nil {
		t.Fatal("duplicate prefix across rules was accepted")
	}
	rules, err := store.MacRules(ctx)
	if err != nil || len(rules) != 2 {
		t.Fatalf("rules=%+v %v", rules, err)
	}
	snapshot, err := store.BootDriverRules(ctx)
	if err != nil || len(snapshot) != 3 {
		t.Fatalf("snapshot=%+v %v", snapshot, err)
	}
	found := map[string]string{}
	for _, rule := range snapshot {
		found[rule.Match] = rule.Driver
	}
	if found[mac] != "snp" || found["a4:bb:6d"] != "ipxe" || found["d4:be:d9"] != "ipxe" {
		t.Fatal(found)
	}
}

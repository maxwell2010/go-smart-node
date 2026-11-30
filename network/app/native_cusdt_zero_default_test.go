//go:build !mintcandy_bridge_lab

package app

import "testing"

func TestCUSDTZeroDefaultPendingDenied(t *testing.T) {
	if !defaultZeroMigrationForbidden([]byte(`{"mode":"ZERO_SUPPLY_PROFILE_V2"}`), false) {
		t.Fatal("profile V2 pending mode accepted in default binary")
	}
	if !defaultZeroMigrationForbidden([]byte(`{"mode":"ZERO_SUPPLY_V1","supply_atoms":"5000000000000000000000"}`), false) {
		t.Fatal("pending zero consent without applied record accepted")
	}
	if !defaultZeroMigrationForbidden(nil, true) {
		t.Fatal("orphan active zero record accepted")
	}
	if !defaultZeroMigrationForbidden([]byte(`{`), false) {
		t.Fatal("malformed stored consent accepted")
	}
	if defaultZeroMigrationForbidden(nil, false) {
		t.Fatal("ordinary default state changed")
	}
	if defaultZeroMigrationForbidden([]byte(`{"old_owner":"legacy","supply_atoms":"5000"}`), false) {
		t.Fatal("positive legacy dispatch changed")
	}
}

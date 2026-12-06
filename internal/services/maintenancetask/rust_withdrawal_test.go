package maintenancetask

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWithdrawOwnedApplicationMissingEntryRequiresConsistentHistory(t *testing.T) {
	previousGate, previousJournal, previousArchive, previousRoot := ownedWithdrawalGate, ownedWithdrawalJournal, ownedWithdrawalArchive, stateRoot
	t.Cleanup(func() {
		ownedWithdrawalGate, ownedWithdrawalJournal, ownedWithdrawalArchive, stateRoot = previousGate, previousJournal, previousArchive, previousRoot
	})
	stateRoot = t.TempDir()
	ownedWithdrawalGate = func(context.Context, bool) (func(), error) { return func() {}, nil }
	ownedWithdrawalArchive = func(path string, _ int64) ([]byte, error) { return os.ReadFile(path) }
	c := Contract{Kind: ApplicationJob, ID: 83, SiteID: 7}
	identity := uuid.NewString()
	j := journal{Entries: map[int]registration{}, Invocations: map[string]invocation{}}
	ownedWithdrawalJournal = func() (journal, error) { return j, nil }
	execute := func(want string) {
		t.Helper()
		if err := WithdrawOwnedApplication(t.Context(), c, "/canonical/panel.db", identity); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing registration ignored contradictory evidence: %v", err)
		}
	}
	j.Entries[241] = registration{Contract: Contract{ID: 241}, Identity: identity}
	execute("different registration")
	delete(j.Entries, 241)
	v := invocation{Registration: registration{Contract: c, Identity: identity}}
	j.Invocations["current"] = v
	execute("no prior invocation")
	delete(j.Invocations, "current")
	if err := os.Mkdir(filepath.Join(stateRoot, "history"), 0700); err != nil {
		t.Fatal(err)
	}
	bytes, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateRoot, "history", "archived.json"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	execute("no prior invocation")
}

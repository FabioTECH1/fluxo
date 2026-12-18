package phpupdate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"fluxo/internal/database"
	"github.com/google/uuid"
)

func TestUpdateWithoutRollbackRequiresDurableExplicitAcknowledgement(t *testing.T) {
	m := testStore(t)
	p := testPlan(t)
	p.Rollback = RollbackCapability{Reason: "Previous package is no longer published"}
	raw, _ := json.Marshal(p)
	if _, err := database.DB.Exec("UPDATE php_update_plans SET payload=? WHERE id=?", string(raw), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Enqueue(context.Background(), "apply", p.Version, p.ID, "", "tester", ""); !errors.Is(err, ErrRollbackAcknowledgement) {
		t.Fatalf("missing acknowledgement accepted: %v", err)
	}
	var n int
	if err := database.DB.QueryRow("SELECT COUNT(*) FROM php_update_operations").Scan(&n); err != nil || n != 0 {
		t.Fatalf("unapproved update was queued: %d %v", n, err)
	}
	o, err := m.Enqueue(context.Background(), "apply", p.Version, p.ID, "", "tester", "", true)
	if err != nil {
		t.Fatal(err)
	}
	var acknowledged bool
	if err = database.DB.QueryRow("SELECT acknowledge_no_rollback FROM php_update_approvals WHERE operation_id=?", o.ID).Scan(&acknowledged); err != nil || !acknowledged {
		t.Fatalf("approval was not retained: %v %v", acknowledged, err)
	}
}

func TestGenerationCannotOverwriteANewerAttempt(t *testing.T) {
	m := testStore(t)
	o, err := m.Enqueue(context.Background(), "check", "", "", "", "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	g := recoveryGeneration{ID: o.ID, Head: o.ID, Version: "8.4", State: "prepared", Goal: "after"}
	if err = createGeneration(g); err != nil {
		t.Fatal(err)
	}
	if err = finish(o.ID, "succeeded", "fixture"); err != nil {
		t.Fatal(err)
	}
	newer, err := m.Enqueue(context.Background(), "check", "", "", "", "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.Exec("UPDATE php_update_generations SET head_operation_id=? WHERE id=?", newer.ID, g.ID); err != nil {
		t.Fatal(err)
	}
	if err = saveGeneration(g); !errors.Is(err, ErrPlanChanged) {
		t.Fatalf("stale attempt overwrote generation: %v", err)
	}
}

func TestSharedRollbackKeepsCompletedGenerationUntilWorkerPreflight(t *testing.T) {
	ctx := context.Background()
	m := testStore(t)
	p := testPlan(t)
	update, err := m.Enqueue(ctx, "apply", p.Version, p.ID, uuid.NewString(), "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	original := recoveryGeneration{
		ID: update.ID, Head: update.ID, Version: p.Version, PlanID: p.ID,
		State: "succeeded", Goal: "after", VerifiedGoal: "after",
		Archives: archiveManifest{
			RollbackAvailable: true,
			Packages:          []Package{{Name: "php-common", Architecture: "all", SharedDependency: true}},
		},
	}
	if err = createGeneration(original); err != nil {
		t.Fatal(err)
	}
	if err = finish(update.ID, "succeeded", "fixture"); err != nil {
		t.Fatal(err)
	}
	review := RecoveryPlan{
		ID: uuid.NewString(), GenerationID: original.ID, Head: original.Head,
		Kind: "rollback", Goal: "before", Version: p.Version, CreatedAt: time.Now().Unix(),
	}
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.Exec("INSERT INTO php_update_recovery_plans(id,generation_id,payload,created_at) VALUES (?,?,?,?)", review.ID, review.GenerationID, string(raw), review.CreatedAt); err != nil {
		t.Fatal(err)
	}
	rollback, err := m.EnqueueRecovery(ctx, review.ID, uuid.NewString(), "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := generationForOperation(rollback.ID)
	if err != nil || digest(queued) != digest(original) {
		t.Fatalf("queuing the rollback changed the completed generation: %+v, %v", queued, err)
	}
	if err = finish(rollback.ID, "failed", "fixture dependency conflict"); err != nil {
		t.Fatal(err)
	}
	completed, err := currentGeneration(update.ID)
	if err != nil || digest(completed) != digest(original) {
		t.Fatalf("completed generation was lost on preflight failure: %+v, %v", completed, err)
	}
	retry, err := m.EnqueueRecovery(ctx, review.ID, uuid.NewString(), "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = advanceRecoveryHead(database.DB, &completed, retry.ID, review.Goal); err != nil {
		t.Fatal(err)
	}
	active, err := currentGeneration(retry.ID)
	if err != nil || active.Head != retry.ID || active.Goal != "before" || !active.Pending {
		t.Fatalf("ready rollback did not take ownership: %+v, %v", active, err)
	}
}

package db

import (
	"testing"
	"time"
)

// gateAuditRow is one row of target_gate_audit_log as the tests read it.
type gateAuditRow struct {
	ID         int64
	ChangedAt  time.Time
	ChangedBy  string
	RemoteAddr string
	Before     bool
	After      bool
}

// gateAuditRows returns the audit rows of a task, oldest first.
func gateAuditRows(t *testing.T, d *DB, taskID int64) []gateAuditRow {
	t.Helper()
	rows, err := d.Query(`SELECT id, changed_at, changed_by, remote_addr, before, after
FROM target_gate_audit_log WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []gateAuditRow
	for rows.Next() {
		var r gateAuditRow
		if err := rows.Scan(&r.ID, &r.ChangedAt, &r.ChangedBy, &r.RemoteAddr, &r.Before, &r.After); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// gateAuditTask creates a task with an explicit gate state and removes it, its
// audit rows and its pins at the end of the test.
func gateAuditTask(t *testing.T, d *DB, gate bool) *Task {
	t.Helper()
	task, err := d.CreateTaskWithOptions("target gate audit", "who changed the gate", TaskCreateOptions{TargetGate: &gate})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DeleteTask(task.ID)
		_, _ = d.Exec(`DELETE FROM target_gate_audit_log WHERE task_id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM target_pins WHERE task_id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id=$1`, task.ID)
	})
	return task
}

func taskGateOptOut(t *testing.T, d *DB, taskID int64) bool {
	t.Helper()
	var optOut bool
	if err := d.QueryRow(`SELECT target_gate_opt_out FROM tasks WHERE id=$1`, taskID).Scan(&optOut); err != nil {
		t.Fatal(err)
	}
	return optOut
}

// A target_gate flip writes exactly one audit row, in the same transaction as
// the update, with the previous value, the new value, the actor and the peer
// address.
func TestUpdateTaskTargetGateAudit(t *testing.T) {
	d := openTargetDB(t)
	task := gateAuditTask(t, d, false)

	on := true
	updated, err := d.UpdateTask(task.ID, TaskPatch{TargetGate: &on, TargetGateActor: "alice", TargetGateRemoteAddr: "203.0.113.7"})
	if err != nil {
		t.Fatal(err)
	}
	if updated == nil || !updated.TargetGate {
		t.Fatalf("updated = %+v, want target_gate on", updated)
	}
	// The gate and its opt-out flag move together, as before.
	if optOut := taskGateOptOut(t, d, task.ID); optOut {
		t.Fatal("target_gate_opt_out is set after enabling the gate")
	}

	rows := gateAuditRows(t, d, task.ID)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d (%+v), want exactly 1", len(rows), rows)
	}
	row := rows[0]
	if row.Before || !row.After {
		t.Fatalf("audit row before/after = %v/%v, want false/true", row.Before, row.After)
	}
	if row.ChangedBy != "alice" || row.RemoteAddr != "203.0.113.7" {
		t.Fatalf("audit row actor/remote = %q/%q, want alice/203.0.113.7", row.ChangedBy, row.RemoteAddr)
	}
	if row.ChangedAt.IsZero() || time.Since(row.ChangedAt) > time.Minute {
		t.Fatalf("audit row changed_at = %v, want now", row.ChangedAt)
	}
}

// A patch that does not touch target_gate writes no audit row, even when it
// carries actor fields (they are only meaningful for a gate change).
func TestUpdateTaskWithoutTargetGateWritesNoAuditRow(t *testing.T) {
	d := openTargetDB(t)
	task := gateAuditTask(t, d, false)

	name := "renamed without a gate change"
	quiet := false
	updated, err := d.UpdateTask(task.ID, TaskPatch{
		Name: &name, PlanQuietMode: &quiet,
		TargetGateActor: "mallory", TargetGateRemoteAddr: "198.51.100.9",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated == nil || updated.Name != name || updated.PlanQuietMode {
		t.Fatalf("updated = %+v, want the name and quiet-mode change", updated)
	}
	if rows := gateAuditRows(t, d, task.ID); len(rows) != 0 {
		t.Fatalf("audit rows = %+v, want none for a patch without target_gate", rows)
	}
}

// Two consecutive flips produce two rows, in the order the flips happened,
// each carrying the value that was there before it.
func TestUpdateTaskTargetGateAuditRecordsEachFlipInOrder(t *testing.T) {
	d := openTargetDB(t)
	task := gateAuditTask(t, d, false)

	on, off := true, false
	if _, err := d.UpdateTask(task.ID, TaskPatch{TargetGate: &on, TargetGateActor: "alice", TargetGateRemoteAddr: "203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateTask(task.ID, TaskPatch{TargetGate: &off, TargetGateActor: "bob", TargetGateRemoteAddr: "203.0.113.8"}); err != nil {
		t.Fatal(err)
	}

	rows := gateAuditRows(t, d, task.ID)
	if len(rows) != 2 {
		t.Fatalf("audit rows = %d (%+v), want 2", len(rows), rows)
	}
	want := []gateAuditRow{
		{ChangedBy: "alice", RemoteAddr: "203.0.113.7", Before: false, After: true},
		{ChangedBy: "bob", RemoteAddr: "203.0.113.8", Before: true, After: false},
	}
	for i, w := range want {
		if rows[i].ChangedBy != w.ChangedBy || rows[i].RemoteAddr != w.RemoteAddr ||
			rows[i].Before != w.Before || rows[i].After != w.After {
			t.Fatalf("row %d = %+v, want %+v", i, rows[i], w)
		}
		if rows[i].ChangedAt.IsZero() {
			t.Fatalf("row %d has no changed_at", i)
		}
		if i > 0 && rows[i].ID <= rows[i-1].ID {
			t.Fatalf("row ids %d then %d are not increasing", rows[i-1].ID, rows[i].ID)
		}
	}
}

// A gate update of a task that is gone writes nothing and reports nil.
func TestUpdateTaskTargetGateAuditMissingTask(t *testing.T) {
	d := openTargetDB(t)
	on := true
	updated, err := d.UpdateTask(1<<62-1, TaskPatch{TargetGate: &on, TargetGateActor: "alice"})
	if err != nil || updated != nil {
		t.Fatalf("UpdateTask(missing) = %+v, %v; want nil, nil", updated, err)
	}
}

// A refused audit insert rolls the gate update back: the flag cannot move
// without its row, because both statements share one transaction.
func TestUpdateTaskTargetGateAuditIsAtomic(t *testing.T) {
	d := openTargetDB(t)
	task := gateAuditTask(t, d, false)
	const constraint = `target_gate_audit_test_poison`
	if _, err := d.Exec(`ALTER TABLE target_gate_audit_log ADD CONSTRAINT ` + constraint + ` CHECK (changed_by <> 'poison')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`ALTER TABLE target_gate_audit_log DROP CONSTRAINT IF EXISTS ` + constraint)
	})

	on := true
	if _, err := d.UpdateTask(task.ID, TaskPatch{TargetGate: &on, TargetGateActor: "poison"}); err == nil {
		t.Fatal("the update succeeded although the audit insert was refused")
	}
	var gate bool
	if err := d.QueryRow(`SELECT target_gate FROM tasks WHERE id=$1`, task.ID).Scan(&gate); err != nil {
		t.Fatal(err)
	}
	if gate {
		t.Fatal("target_gate moved although the audit insert was refused")
	}
}

// TargetGatePosture counts alive, non-terminal tasks: an ungated active task
// counts as ungated and opted out, a gated one counts in neither, and a
// completed task is ignored. The counts are read on demand, so a flip shows up
// immediately.

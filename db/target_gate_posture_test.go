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

func TestTargetGatePostureCountsActiveTasks(t *testing.T) {
	d := openTargetDB(t)
	baseline, err := d.TargetGatePosture()
	if err != nil {
		t.Fatal(err)
	}

	gateAuditTask(t, d, false) // ungated active: one more ungated and one more opted out
	gated := gateAuditTask(t, d, true)
	finished := gateAuditTask(t, d, false)
	// failed is one of the terminal statuses the boot banner excludes.
	if err := d.SetStatus(finished.ID, "failed"); err != nil {
		t.Fatal(err)
	}
	// "done" is the status a normally finished task carries (db.IsTerminal); the
	// old banner-only list missed it, so it must not inflate the live count.
	done := gateAuditTask(t, d, false)
	if err := d.SetStatus(done.ID, "done"); err != nil {
		t.Fatal(err)
	}

	posture, err := d.TargetGatePosture()
	if err != nil {
		t.Fatal(err)
	}
	if posture.UngatedActiveTasks != baseline.UngatedActiveTasks+1 {
		t.Fatalf("ungated = %d, want baseline %d + 1 (gated %d, failed %d, done %d must not count)",
			posture.UngatedActiveTasks, baseline.UngatedActiveTasks, gated.ID, finished.ID, done.ID)
	}
	if posture.OptedOutActiveTasks != baseline.OptedOutActiveTasks+1 {
		t.Fatalf("opted out = %d, want baseline %d + 1", posture.OptedOutActiveTasks, baseline.OptedOutActiveTasks)
	}

	// The gate is opened on the gated task: the posture follows without a restart.
	off := false
	if _, err := d.UpdateTask(gated.ID, TaskPatch{TargetGate: &off}); err != nil {
		t.Fatal(err)
	}
	posture, err = d.TargetGatePosture()
	if err != nil {
		t.Fatal(err)
	}
	if posture.UngatedActiveTasks != baseline.UngatedActiveTasks+2 || posture.OptedOutActiveTasks != baseline.OptedOutActiveTasks+2 {
		t.Fatalf("posture after the flip = %+v, want baseline %+v + 2/+2", posture, baseline)
	}
}

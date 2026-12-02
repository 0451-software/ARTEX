package db

import (
	"testing"
)

// postureTask creates a task with an explicit gate state and removes it and its
// pins when the test ends.
func postureTask(t *testing.T, d *DB, gate bool) *Task {
	t.Helper()
	task, err := d.CreateTaskWithOptions("target gate posture", "count ungated tasks", TaskCreateOptions{TargetGate: &gate})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DeleteTask(task.ID)
		_, _ = d.Exec(`DELETE FROM target_pins WHERE task_id=$1`, task.ID)
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id=$1`, task.ID)
	})
	return task
}

func TestTargetGatePostureCountsActiveTasks(t *testing.T) {
	d := openTargetDB(t)
	baseline, err := d.TargetGatePosture()
	if err != nil {
		t.Fatal(err)
	}

	postureTask(t, d, false) // ungated active: one more ungated and one more opted out
	gated := postureTask(t, d, true)
	finished := postureTask(t, d, false)
	// failed is one of the terminal statuses the boot banner excludes.
	if err := d.SetStatus(finished.ID, "failed"); err != nil {
		t.Fatal(err)
	}
	// "done" is the status a normally finished task carries (db.IsTerminal); the
	// old banner-only list missed it, so it must not inflate the live count.
	done := postureTask(t, d, false)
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

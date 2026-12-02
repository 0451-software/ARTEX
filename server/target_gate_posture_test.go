package server

import (
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func postureCount(t *testing.T, body map[string]any, field string) int {
	t.Helper()
	n, ok := body[field].(float64)
	if !ok {
		t.Fatalf("%s = %v (%T), want a number in %v", field, body[field], body[field], body)
	}
	return int(n)
}

func TestTargetGatePostureEndpoint(t *testing.T) {
	g := newGateServer(t)
	rec := httptest.NewRecorder()
	g.s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/target-gate/posture", nil))
	if rec.Code != 401 {
		t.Fatalf("GET posture without a token: %d, want 401", rec.Code)
	}
	code, body := g.do(t, "GET", "/api/target-gate/posture", "")
	if code != 200 {
		t.Fatalf("GET posture: %d %v", code, body)
	}
	baselineUngated := postureCount(t, body, "ungated_active_tasks")
	baselineOptedOut := postureCount(t, body, "opted_out_active_tasks")

	on, off := true, false
	gated := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	ungated := g.newTask(t, db.TaskCreateOptions{TargetGate: &off})
	finished := g.newTask(t, db.TaskCreateOptions{TargetGate: &off})
	finishedID, err := strconv.ParseInt(finished.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	// failed is one of the terminal statuses the boot banner excludes.
	if err := g.m.pg.SetStatus(finishedID, "failed"); err != nil {
		t.Fatal(err)
	}

	code, body = g.do(t, "GET", "/api/target-gate/posture", "")
	if code != 200 {
		t.Fatalf("GET posture: %d %v", code, body)
	}
	t.Logf("GET /api/target-gate/posture = %d %v", code, body)
	if got := postureCount(t, body, "ungated_active_tasks"); got != baselineUngated+1 {
		t.Fatalf("ungated = %d, want baseline %d + 1 (gated %s and failed %s must not count)", got, baselineUngated, gated.ID, finished.ID)
	}
	if got := postureCount(t, body, "opted_out_active_tasks"); got != baselineOptedOut+1 {
		t.Fatalf("opted out = %d, want baseline %d + 1", got, baselineOptedOut)
	}

	// Opening the gate on the ungated task moves the counts back.
	if code, body := g.do(t, "PATCH", "/api/tasks/"+ungated.ID, `{"target_gate":true}`); code != 200 {
		t.Fatalf("PATCH target_gate: %d %v", code, body)
	}
	code, body = g.do(t, "GET", "/api/target-gate/posture", "")
	if code != 200 {
		t.Fatalf("GET posture: %d %v", code, body)
	}
	if got := postureCount(t, body, "ungated_active_tasks"); got != baselineUngated {
		t.Fatalf("ungated after the flip = %d, want the baseline %d", got, baselineUngated)
	}
	if got := postureCount(t, body, "opted_out_active_tasks"); got != baselineOptedOut {
		t.Fatalf("opted out after the flip = %d, want the baseline %d", got, baselineOptedOut)
	}
}

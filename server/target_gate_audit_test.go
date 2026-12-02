package server

import (
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The target-gate audit over the real mux: a gate change through the task
// metadata endpoint leaves a row attributed to the caller, and the posture
// endpoint counts the active tasks on demand.

type gateAuditRecord struct {
	ChangedBy  string
	RemoteAddr string
	Before     bool
	After      bool
}

// gateAuditRecords returns the audit rows of a task, oldest first, and removes
// them when the test ends.
func (g *gateServer) gateAuditRecords(t *testing.T, id string) []gateAuditRecord {
	t.Helper()
	taskID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = g.m.pg.Exec(`DELETE FROM target_gate_audit_log WHERE task_id=$1`, taskID) })
	rows, err := g.m.pg.Query(`SELECT changed_by, remote_addr, before, after
FROM target_gate_audit_log WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []gateAuditRecord
	for rows.Next() {
		var r gateAuditRecord
		if err := rows.Scan(&r.ChangedBy, &r.RemoteAddr, &r.Before, &r.After); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func postureCount(t *testing.T, body map[string]any, field string) int {
	t.Helper()
	n, ok := body[field].(float64)
	if !ok {
		t.Fatalf("%s = %v (%T), want a number in %v", field, body[field], body[field], body)
	}
	return int(n)
}

// PATCH /api/tasks/{id} with target_gate records the change with the JWT
// subject of the caller and the peer address, alongside the row update.
func TestTaskMetadataPatchTargetGateAudit(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})

	code, body := g.do(t, "PATCH", "/api/tasks/"+task.ID, `{"target_gate":true}`)
	if code != 200 || body["target_gate"] != true {
		t.Fatalf("PATCH target_gate: %d %v, want 200 with target_gate true", code, body)
	}

	rows := g.gateAuditRecords(t, task.ID)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %+v, want exactly 1", rows)
	}
	row := rows[0]
	// signJWT's subject is ARTEX; httptest sets the peer to 192.0.2.1.
	if row.ChangedBy != "ARTEX" || row.RemoteAddr != "192.0.2.1" {
		t.Fatalf("audit row actor/remote = %q/%q, want ARTEX/192.0.2.1", row.ChangedBy, row.RemoteAddr)
	}
	if row.Before || !row.After {
		t.Fatalf("audit row before/after = %v/%v, want false/true", row.Before, row.After)
	}

	// A rename leaves the gate, and the audit, alone.
	code, body = g.do(t, "PATCH", "/api/tasks/"+task.ID, `{"name":"renamed"}`)
	if code != 200 || body["name"] != "renamed" {
		t.Fatalf("PATCH name: %d %v", code, body)
	}
	if rows := g.gateAuditRecords(t, task.ID); len(rows) != 1 {
		t.Fatalf("audit rows after a rename = %+v, want the one gate row", rows)
	}
}

// GET /api/target-gate/posture is authenticated and counts the active tasks on
// every call: gated tasks do not count, undated active tasks do, terminal
// tasks do not, and a gate change shows up without a restart.

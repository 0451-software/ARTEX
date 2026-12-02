package server

import "net/http"

// targetGatePosture returns the live target-gate posture of the active tasks.
// It is computed on every call, so an operator who changes a gate in the
// console sees the current counts instead of the boot-time banner.
func (s *Server) targetGatePosture(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	posture, err := pg.TargetGatePosture()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, posture)
}

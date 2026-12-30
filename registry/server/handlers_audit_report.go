package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/dejanradmanovic/event-spec/registry"
)

// maxAuditReportBytes is far more than a report of a large codebase has.
const maxAuditReportBytes = 10 << 20

func (s *Server) handleGetAuditReport(w http.ResponseWriter, r *http.Request) {
	report, err := s.st.GetAuditReport(r.Context(), r.PathValue("name"))
	if err != nil {
		writeEventError(w, err)
		return
	}
	jsonOK(w, report)
}

// handleUploadAuditReport keeps a source's latest report. Fields it doesn't know are ignored, so
// that a newer CLI can upload to it.
func (s *Server) handleUploadAuditReport(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, err := s.st.GetSource(r.Context(), name); err != nil {
		writeEventError(w, err)
		return
	}
	var report registry.AuditReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAuditReportBytes)).Decode(&report); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			jsonError(w, "the report is larger than 10 MB", http.StatusRequestEntityTooLarge)
			return
		}
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	switch {
	case report.Source != "" && report.Source != name:
		jsonError(w, "the report is of another source, "+report.Source, http.StatusBadRequest)
		return
	case report.Commit == "" || report.Branch == "" || report.CommitTime.IsZero():
		jsonError(w, "commit, commit_time and branch are required", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC().Truncate(time.Second)
	report.Source = name
	report.UploadedAt = now
	report.CommitTime = report.CommitTime.UTC().Truncate(time.Second)
	if report.CommitTime.After(now) {
		// Someone's clock is wrong. The next commits would count as older ones.
		report.CommitTime = now
	}

	current, err := s.st.GetAuditReport(r.Context(), name)
	if err != nil && !errors.Is(err, registry.ErrNotFound) {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stored := false
	if current == nil || !sameAuditReport(*current, report) {
		if stored, err = s.st.SaveAuditReport(r.Context(), report); err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if stored {
		current = &report
	} else if current, err = s.st.GetAuditReport(r.Context(), name); err != nil {
		writeEventError(w, err)
		return
	}
	jsonOK(w, registry.AuditUpload{
		Stored: stored, Commit: current.Commit, Branch: current.Branch, UploadedAt: current.UploadedAt,
	})
}

// sameAuditReport reports whether a and b differ only in when they were uploaded, and by
// which version of the CLI.
func sameAuditReport(a, b registry.AuditReport) bool {
	a.UploadedAt, a.CLIVersion = b.UploadedAt, b.CLIVersion
	return reflect.DeepEqual(a, b)
}

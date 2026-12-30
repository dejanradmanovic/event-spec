package registry

import "time"

// AuditReport is what `event-spec audit` found in the code of one source. It is the output of
// `--report json`, and the body and the answer of /v1/sources/{name}/audit.
type AuditReport struct {
	Source       string        `json:"source"`
	Language     string        `json:"language"`
	ScannedFiles int           `json:"scanned_files"`
	Coverage     AuditCoverage `json:"coverage"`
	Used         []AuditUsed   `json:"used"`
	Unused       []AuditUnused `json:"unused"`
	Rogue        []AuditRogue  `json:"rogue"`

	// The rest is only in an uploaded report. The files in one are relative to the root of the
	// repository.
	Commit     string    `json:"commit,omitempty"`
	CommitTime time.Time `json:"commit_time,omitzero"`
	Branch     string    `json:"branch,omitempty"`
	CLIVersion string    `json:"cli_version,omitempty"`
	// UploadedAt is set by the server.
	UploadedAt time.Time `json:"uploaded_at,omitzero"`
}

// AuditCoverage counts the events of an AuditReport.
type AuditCoverage struct {
	TotalEvents  int     `json:"total_events"`
	UsedEvents   int     `json:"used_events"`
	UnusedEvents int     `json:"unused_events"`
	RogueEvents  int     `json:"rogue_events"`
	CoveragePct  float64 `json:"coverage_pct"`
}

// AuditUsed is an event whose generated wrapper is called. Event is its namespace/name.
type AuditUsed struct {
	Event     string          `json:"event"`
	Version   string          `json:"version"`
	Locations []AuditLocation `json:"locations"`
}

// AuditUnused is an event with no call to its wrapper. Event is its namespace/name.
type AuditUnused struct {
	Event    string `json:"event"`
	Version  string `json:"version"`
	SpecFile string `json:"spec_file"`
	Required bool   `json:"required,omitempty"`
}

// AuditRogue is an event sent with a raw track call. EventName is the name in the code, which
// can be the event_name of a spec.
type AuditRogue struct {
	EventName string          `json:"event_name"`
	Locations []AuditLocation `json:"locations"`
}

// AuditLocation is a call in the code.
type AuditLocation struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// AuditUpload answers an upload. Commit, Branch and UploadedAt are of the report that the
// server has now. Stored is false if that isn't the uploaded one: it had the same already, or
// one of a newer commit of the branch.
type AuditUpload struct {
	Stored     bool      `json:"stored"`
	Commit     string    `json:"commit"`
	Branch     string    `json:"branch"`
	UploadedAt time.Time `json:"uploaded_at"`
}

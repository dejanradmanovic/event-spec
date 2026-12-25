package ui

import (
	"html/template"
	"io/fs"
	"net/http"
)

// Handler is the HTTP handler for the web admin UI.
type Handler struct {
	st         Store
	hooksState HooksEnabled
	uptime     Uptime
	pinger     DestinationPinger  // optional; nil means destinations show as "unknown"
	checker    DestinationChecker // optional; nil means any config is saved
	mux        *http.ServeMux
}

// New creates a Handler backed by st.
func New(st Store, hooksEnabled HooksEnabled, uptime Uptime, pinger DestinationPinger, checker DestinationChecker) *Handler {
	h := &Handler{
		st:         st,
		hooksState: hooksEnabled,
		uptime:     uptime,
		pinger:     pinger,
		checker:    checker,
		mux:        http.NewServeMux(),
	}
	h.routes()
	return h
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) routes() {
	staticSub, _ := fs.Sub(FS, "static")
	h.mux.Handle("GET /ui/static/", http.StripPrefix("/ui/static/", http.FileServer(http.FS(staticSub))))

	h.mux.HandleFunc("GET /ui/status", h.handleStatusPage) // public — no auth required
	h.mux.HandleFunc("GET /ui/login", h.handleLoginForm)
	h.mux.HandleFunc("POST /ui/login", h.handleLogin)
	h.mux.HandleFunc("POST /ui/logout", h.handleLogout)
	h.mux.HandleFunc("GET /ui/bootstrap", h.handleBootstrapForm)
	h.mux.HandleFunc("POST /ui/bootstrap", h.handleBootstrap)

	h.mux.HandleFunc("GET /ui/", h.withSession(RoleViewer, h.handleDashboard))
	h.mux.HandleFunc("GET /ui/events", h.withSession(RoleViewer, h.handleEventList))
	h.mux.HandleFunc("GET /ui/events/new", h.withSession(RolePublisher, h.handleNewEventForm))
	h.mux.HandleFunc("POST /ui/events/new", h.withSession(RolePublisher, h.handlePublishNewEvent))
	h.mux.HandleFunc("GET /ui/events/{ns}/{name}", h.withSession(RoleViewer, h.handleEventDetail))
	h.mux.HandleFunc("GET /ui/events/{ns}/{name}/diff", h.withSession(RoleViewer, h.handleEventDiff))
	h.mux.HandleFunc("GET /ui/events/{ns}/{name}/edit", h.withSession(RolePublisher, h.handleEditEventForm))
	h.mux.HandleFunc("POST /ui/events/{ns}/{name}/edit", h.withSession(RolePublisher, h.handlePublishEventEdit))
	h.mux.HandleFunc("GET /ui/audit", h.withSession(RoleAdmin, h.handleAudit))
	h.mux.HandleFunc("GET /ui/settings/keys", h.withSession(RoleAdmin, h.handleKeys))
	h.mux.HandleFunc("POST /ui/settings/keys", h.withSession(RoleAdmin, h.handleCreateKey))
	h.mux.HandleFunc("DELETE /ui/settings/keys/{id}", h.withSession(RoleAdmin, h.handleRevokeKey))
	h.mux.HandleFunc("GET /ui/settings/webhooks", h.withSession(RoleAdmin, h.handleWebhooks))
	h.mux.HandleFunc("POST /ui/settings/webhooks", h.withSession(RoleAdmin, h.handleAddWebhook))
	h.mux.HandleFunc("DELETE /ui/settings/webhooks/{id}", h.withSession(RoleAdmin, h.handleRemoveWebhook))
	h.mux.HandleFunc("GET /ui/settings/config", h.withSession(RoleAdmin, h.handleConfig))
	h.mux.HandleFunc("PUT /ui/settings/config/{key}", h.withSession(RoleAdmin, h.handleSetConfig))
	h.mux.HandleFunc("GET /ui/settings/apps", h.withSession(RoleAdmin, h.handleAppList))
	h.mux.HandleFunc("GET /ui/settings/apps/new", h.withSession(RoleAdmin, h.handleNewAppForm))
	h.mux.HandleFunc("POST /ui/settings/apps/new", h.withSession(RoleAdmin, h.handleCreateApp))
	h.mux.HandleFunc("GET /ui/settings/apps/{name}", h.withSession(RoleAdmin, h.handleAppDetail))
	h.mux.HandleFunc("GET /ui/settings/apps/{name}/edit", h.withSession(RoleAdmin, h.handleEditAppForm))
	h.mux.HandleFunc("POST /ui/settings/apps/{name}/edit", h.withSession(RoleAdmin, h.handleUpdateApp))
	h.mux.HandleFunc("DELETE /ui/settings/apps/{name}", h.withSession(RoleAdmin, h.handleDeleteApp))
	h.mux.HandleFunc("GET /ui/settings/destinations", h.withSession(RoleAdmin, h.handleDestinationList))
	h.mux.HandleFunc("GET /ui/settings/destinations/new", h.withSession(RoleAdmin, h.handleNewDestinationForm))
	h.mux.HandleFunc("POST /ui/settings/destinations/new", h.withSession(RoleAdmin, h.handleCreateDestination))
	h.mux.HandleFunc("GET /ui/settings/destinations/{name}", h.withSession(RoleAdmin, h.handleDestinationDetail))
	h.mux.HandleFunc("GET /ui/settings/destinations/{name}/edit", h.withSession(RoleAdmin, h.handleEditDestinationForm))
	h.mux.HandleFunc("POST /ui/settings/destinations/{name}/edit", h.withSession(RoleAdmin, h.handleUpdateDestination))
	h.mux.HandleFunc("DELETE /ui/settings/destinations/{name}", h.withSession(RoleAdmin, h.handleDeleteDestination))
}

// --- template rendering ---

type baseData struct {
	Title  string
	UserID string
	Role   string
	Flash  string
	IsErr  bool
}

func newBase(r *http.Request, title string) baseData {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	return baseData{Title: title, UserID: userID, Role: role}
}

func (h *Handler) render(w http.ResponseWriter, page string, data any) {
	t, err := template.New("").ParseFS(FS, "templates/base.html", "templates/"+page+".html")
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "base", data); err != nil {
		_ = err
	}
}

func (h *Handler) renderPartial(w http.ResponseWriter, page, block string, data any) {
	t, err := template.New("").ParseFS(FS, "templates/"+page+".html")
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = t.ExecuteTemplate(w, block, data)
}

func (h *Handler) renderLogin(w http.ResponseWriter, flash string, isErr bool) {
	t, err := template.New("").ParseFS(FS, "templates/login.html")
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = t.ExecuteTemplate(w, "login", struct {
		Flash string
		IsErr bool
	}{flash, isErr})
}

func (h *Handler) renderErrorPage(w http.ResponseWriter, r *http.Request, status int, title, msg string) {
	b := newBase(r, title)
	w.WriteHeader(status)
	h.render(w, "error", struct {
		baseData
		Message string
	}{b, msg})
}

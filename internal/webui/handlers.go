package webui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jesterboy38-sudo/OpenSro-Console/internal/agentconfig"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/bootsettings"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/itemcatalog"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/opensroapi"
)

var (
	errBadRequest = errors.New("malformed request body")
	errBadLogin   = errors.New("invalid username or password")
)

// auditReason prefixes every operator-API reason with the signed-in
// console admin's name, so OpenSRO's own audit log is legible on its own
// ("mattadmin: banned for RMT advertising") without needing to cross-
// reference the console's session log separately.
func auditReason(username, reason string) string {
	if reason == "" {
		return username + ": (no reason given)"
	}
	return username + ": " + reason
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decodeBody(r *http.Request, out any) bool {
	return json.NewDecoder(r.Body).Decode(out) == nil
}

// --- login ---------------------------------------------------------------

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request struct{ Username, Password string }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	admin, found := s.cfg.FindAdmin(request.Username)
	if !found || !agentconfig.VerifyPassword(admin.PasswordHash, request.Password) {
		// Same message either way: this console does not tell a caller
		// whether the username exists.
		writeError(w, http.StatusUnauthorized, errBadLogin)
		return
	}
	s.issueSession(w, admin.Username)
	writeJSON(w, http.StatusOK, map[string]string{"username": admin.Username})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, _ string) {
	s.clearSession(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleWhoAmI(w http.ResponseWriter, r *http.Request, username string) {
	writeJSON(w, http.StatusOK, map[string]string{"username": username})
}

// --- accounts --------------------------------------------------------------

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request, _ string) {
	var request struct{ ID, Password string }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	account, err := s.provisioning.CreateAccount(r.Context(), request.ID, request.Password)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusCreated, account)
}

func (s *Server) handleLookupAccount(w http.ResponseWriter, r *http.Request, _ string) {
	account, err := s.provisioning.LookupAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (s *Server) handleSetAccountDisabled(w http.ResponseWriter, r *http.Request, _ string) {
	var request struct{ Disabled bool }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	if err := s.provisioning.SetDisabled(r.Context(), r.PathValue("id"), request.Disabled); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// --- characters / grants ----------------------------------------------------

func (s *Server) handleLookupCharacter(w http.ResponseWriter, r *http.Request, _ string) {
	data, err := s.operator.LookupCharacter(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// handleSearchItems backs the "Grant item" picker: a name/codename
// substring search over OpenSRO's own item catalog (internal/itemcatalog),
// so granting an item means searching for it, not remembering its exact
// codename.
func (s *Server) handleSearchItems(w http.ResponseWriter, r *http.Request, _ string) {
	query := r.URL.Query().Get("q")
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	var filter itemcatalog.SearchFilter
	filter.Category = r.URL.Query().Get("category")
	if raw := r.URL.Query().Get("minLevel"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			filter.MinLevel = parsed
		}
	}
	if raw := r.URL.Query().Get("maxLevel"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			filter.MaxLevel = parsed
		}
	}
	matches, total, err := s.items.Search(r.Context(), query, limit, filter)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": matches,
		"total": total,
	})
}

// handleItemCategories backs the picker's category dropdown - the fixed
// list every item's Category field is drawn from (internal/itemcatalog),
// not something that needs its own catalog load.
func (s *Server) handleItemCategories(w http.ResponseWriter, r *http.Request, _ string) {
	writeJSON(w, http.StatusOK, map[string]any{"categories": itemcatalog.Categories})
}

// handleItemIcon serves one item's real icon as a PNG, decoded on first
// request from OpenSRO's own already-running Vite dev server
// (internal/iconproxy) and cached after that. Many items share one icon
// value, so the cache is keyed by that value, not by item.
func (s *Server) handleItemIcon(w http.ResponseWriter, r *http.Request, _ string) {
	iconValue := r.URL.Query().Get("icon")
	if iconValue == "" {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	png, err := s.icons.PNGFor(r.Context(), iconValue)
	if err != nil {
		// A 404 here (icon not found/not decodable) is routine enough -
		// a handful of items use placeholder or unusual icon values -
		// that the UI should just fall back quietly, not show an error.
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(png)
}

func (s *Server) handleGrantItems(w http.ResponseWriter, r *http.Request, username string) {
	var request struct {
		Character string
		Reason    string
		Items     []struct {
			Codename string
			Count    uint32
		}
	}
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	grants := make([]opensroapi.ItemGrant, 0, len(request.Items))
	for _, item := range request.Items {
		grants = append(grants, opensroapi.ItemGrant{Codename: item.Codename, Count: item.Count})
	}
	result, err := s.operator.GrantItems(r.Context(), request.Character, auditReason(username, request.Reason), grants)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(result)
}

func (s *Server) handleGrantSilk(w http.ResponseWriter, r *http.Request, username string) {
	var request struct {
		Character string
		Reason    string
		Amount    uint32
	}
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	result, err := s.operator.GrantSilk(r.Context(), request.Character, auditReason(username, request.Reason), request.Amount)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(result)
}

func (s *Server) handleKick(w http.ResponseWriter, r *http.Request, username string) {
	var request struct{ Reason, Clause string }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	result, err := s.operator.Kick(r.Context(), r.PathValue("name"), auditReason(username, request.Reason), request.Clause)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(result)
}

// --- settings ----------------------------------------------------------

func (s *Server) handleListSettings(w http.ResponseWriter, r *http.Request, _ string) {
	settings, err := s.settings.List(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleSetSetting(w http.ResponseWriter, r *http.Request, username string) {
	var request struct{ To, Reason string }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	s.settings.Staff = username
	result, err := s.settings.Set(r.Context(), r.PathValue("key"), request.To, request.Reason)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"result": result})
}

// handleListBootSettings backs a second, separate table in the Seasonal
// & mall tab: settings GameWorld only reads once at boot
// (internal/bootsettings), not the live ones s.settings.List already
// covers. Each row's current value comes from local.env directly, not
// from a running GameWorld, since there is no live API for these at
// all - they can be "set" here while the stack is up, but won't take
// effect until it's restarted (the UI says so; this handler doesn't
// restart anything itself).
func (s *Server) handleListBootSettings(w http.ResponseWriter, r *http.Request, _ string) {
	values, err := bootsettings.Current(s.cfg.OpenSROServerDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	type row struct {
		bootsettings.Setting
		Value string `json:"value"`
	}
	rows := make([]row, 0, len(bootsettings.Registry))
	for _, setting := range bootsettings.Registry {
		rows = append(rows, row{Setting: setting, Value: values[setting.Env]})
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) handleSetBootSetting(w http.ResponseWriter, r *http.Request, _ string) {
	var request struct{ To string }
	if !decodeBody(r, &request) {
		writeError(w, http.StatusBadRequest, errBadRequest)
		return
	}
	if err := bootsettings.Set(s.cfg.OpenSROServerDir, r.PathValue("key"), request.To); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- server controls -----------------------------------------------------

func (s *Server) handleServerStatus(w http.ResponseWriter, r *http.Request, _ string) {
	writeJSON(w, http.StatusOK, s.processes.Status(r.Context()))
}

func (s *Server) handleServerStart(w http.ResponseWriter, r *http.Request, _ string) {
	if err := s.processes.Start(r.Context()); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleServerStop(w http.ResponseWriter, r *http.Request, _ string) {
	if err := s.processes.Stop(r.Context()); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- updates ---------------------------------------------------------------

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request, _ string) {
	status, err := s.updater.Check(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request, _ string) {
	start := time.Now()
	var logLines []string
	err := s.updater.Apply(r.Context(), func(line string) { logLines = append(logLines, line) })
	response := map[string]any{"log": logLines, "elapsed": time.Since(start).String()}
	if err != nil {
		response["error"] = err.Error()
		writeJSON(w, http.StatusBadGateway, response)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

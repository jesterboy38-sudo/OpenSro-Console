/*
===========================================================================

server.go - the console agent's HTTP surface

Serves the bundled web console (web/) and a small JSON API under /api/,
all behind the login session from session.go. Every /api/ handler that
calls into OpenSRO itself (opensroapi) runs as the signed-in console
admin, named in audit fields the server already keeps - so OpenSRO's own
operator/settings audit logs show which console user actually did what,
not just "the console".

===========================================================================
*/
package webui

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/jesterboy38-sudo/OpenSro-Console/internal/agentconfig"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/iconproxy"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/itemcatalog"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/opensroapi"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/procmanager"
	"github.com/jesterboy38-sudo/OpenSro-Console/internal/updater"
)

// Server holds everything one running console agent needs to answer
// requests: its own config/secrets, and clients for the three OpenSRO
// admin surfaces it fronts.
type Server struct {
	cfg          *agentconfig.Config
	configPath   string
	cookieSecure bool

	provisioning *opensroapi.ProvisioningClient
	operator     *opensroapi.OperatorClient
	settings     *opensroapi.SettingsClient
	processes    *procmanager.Manager
	updater      *updater.Updater
	items        *itemcatalog.Catalog
	icons        *iconproxy.Proxy
}

// New builds a Server from a loaded config. repoRoot is the OpenSRO
// checkout's top-level (pnpm workspace) directory; cfg.OpenSROServerDir
// is its apps/server subdirectory.
func New(cfg *agentconfig.Config, configPath, repoRoot string) *Server {
	gameWorldControl := "http://" + cfg.GameWorldControlAddr
	provisioningBase := "http://" + cfg.ProvisioningAddr
	items := itemcatalog.New(cfg.OpenSROServerDir)
	// Kick off the first load in the background so startup isn't blocked
	// on a `go run` compile; the first search still waits on it if it
	// hasn't finished yet (Catalog.Search loads lazily on demand too).
	go items.Refresh(context.Background())
	return &Server{
		cfg:        cfg,
		configPath: configPath,
		provisioning: &opensroapi.ProvisioningClient{
			BaseURL: provisioningBase,
			Token:   cfg.ProvisioningToken,
		},
		operator: &opensroapi.OperatorClient{
			BaseURL:      gameWorldControl,
			Token:        cfg.OperatorToken,
			OperatorName: "opensro-console",
		},
		settings: &opensroapi.SettingsClient{
			BaseURL: gameWorldControl,
			Token:   cfg.OperatorToken,
		},
		processes: procmanager.New(repoRoot, cfg.OpenSROServerDir, repoRoot+"/.state/console"),
		updater:   &updater.Updater{RepoRoot: repoRoot, Branch: "main"},
		items:     items,
		icons:     iconproxy.New(cfg.ViteAddr),
	}
}

// Handler builds the full mux: static web console + JSON API.
func (s *Server) Handler(webFS fs.FS) http.Handler {
	mux := http.NewServeMux()

	staticFS, err := fs.Sub(webFS, "web")
	if err == nil {
		mux.Handle("/", http.FileServer(http.FS(staticFS)))
	}

	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.requireLogin(s.handleLogout))
	mux.HandleFunc("GET /api/whoami", s.requireLogin(s.handleWhoAmI))

	mux.HandleFunc("POST /api/accounts", s.requireLogin(s.handleCreateAccount))
	mux.HandleFunc("GET /api/accounts/{id}", s.requireLogin(s.handleLookupAccount))
	mux.HandleFunc("PUT /api/accounts/{id}/disabled", s.requireLogin(s.handleSetAccountDisabled))

	mux.HandleFunc("GET /api/characters/{name}", s.requireLogin(s.handleLookupCharacter))
	mux.HandleFunc("GET /api/items", s.requireLogin(s.handleSearchItems))
	mux.HandleFunc("GET /api/items/categories", s.requireLogin(s.handleItemCategories))
	mux.HandleFunc("GET /api/items/icon", s.requireLogin(s.handleItemIcon))
	mux.HandleFunc("POST /api/grants/items", s.requireLogin(s.handleGrantItems))
	mux.HandleFunc("POST /api/grants/silk", s.requireLogin(s.handleGrantSilk))
	mux.HandleFunc("POST /api/characters/{name}/kick", s.requireLogin(s.handleKick))

	mux.HandleFunc("GET /api/settings", s.requireLogin(s.handleListSettings))
	mux.HandleFunc("POST /api/settings/{key}", s.requireLogin(s.handleSetSetting))
	mux.HandleFunc("GET /api/settings/boot", s.requireLogin(s.handleListBootSettings))
	mux.HandleFunc("POST /api/settings/boot/{key}", s.requireLogin(s.handleSetBootSetting))

	mux.HandleFunc("GET /api/server/status", s.requireLogin(s.handleServerStatus))
	mux.HandleFunc("POST /api/server/start", s.requireLogin(s.handleServerStart))
	mux.HandleFunc("POST /api/server/stop", s.requireLogin(s.handleServerStop))

	mux.HandleFunc("GET /api/update/check", s.requireLogin(s.handleUpdateCheck))
	mux.HandleFunc("POST /api/update/apply", s.requireLogin(s.handleUpdateApply))

	return mux
}

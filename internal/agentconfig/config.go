/*
===========================================================================

config.go - the control-agent's own configuration and first-run setup

The control-agent is a small, separately open-sourced binary that runs on
the same machine as an OpenSRO deployment. It never holds game credentials;
it holds exactly two kinds of secret:

  - a console login (one or more admin accounts for people using the
    OpenSRO Console app against this server)
  - the OpenSRO "operator token" the server's own operator/settings/history
    APIs already expect (apps/server/.state/shards/<shard>/authority/
    operator-token), plus the Agent's provisioning token
    (apps/server/.state/agent/provisioning-token, read via a file path the
    Agent is told at startup)

Nothing here is specific to Matt's own deployment: every path is discovered
or asked for at first run, so the same binary works unmodified against
anyone's own OpenSRO checkout. That is the point of shipping this as open
source separately from any one person's server - the code anyone runs is
exactly the code anyone else can read first.

===========================================================================
*/
package agentconfig

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Config is everything the control-agent needs after first-run setup.
// It is stored as plain JSON on disk (0600) next to the binary unless
// OPENSRO_CONSOLE_CONFIG points elsewhere. The operator and provisioning
// tokens are secrets; the file's permissions are the only thing guarding
// them, same as OpenSRO's own token files.
type Config struct {
	// ListenAddr is where the control-agent itself serves the console API
	// and the bundled web UI, e.g. "0.0.0.0:7890". It is deliberately not
	// loopback-only like OpenSRO's own admin APIs: this process is the
	// thing meant to be reached remotely, over a connection the operator
	// secures themselves (a reverse proxy with TLS, a VPN, Tailscale, port
	// forwarding - whatever they already use for everything else on the
	// box, the same way the original SRO Console was reached).
	ListenAddr string `json:"listenAddr"`

	// OpenSROServerDir is the OpenSRO checkout's apps/server directory
	// (the Go module root the Agent/GameWorld processes run from). Every
	// other path below is resolved relative to it unless overridden.
	OpenSROServerDir string `json:"openSROServerDir"`

	// ShardID is the shard this console administers (e.g.
	// "global-official"), used to find that shard's operator-token file
	// under .state/shards/<ShardID>/authority/operator-token.
	ShardID string `json:"shardID"`

	// OperatorToken authenticates to GameWorld's operator, settings,
	// history and census APIs (all read the same file). The agent writes
	// this file into the shard's authority directory itself at setup time
	// if it is not already there, and reads the existing one if it is -
	// it never overwrites a token the server is already trusting.
	OperatorToken string `json:"operatorToken"`

	// GameWorldControlAddr is GameWorld's loopback-only control listener
	// (SRO_GAMEWORLD_CONTROL_ADDR; default 127.0.0.1:8791) carrying the
	// operator/settings/history/census APIs the agent proxies.
	GameWorldControlAddr string `json:"gameWorldControlAddr"`

	// ProvisioningToken authenticates to the Agent's account-provisioning
	// API (SRO_AGENT_PROVISIONING_TOKEN_PATH). Same handling as above:
	// written once at setup, never silently replaced after.
	ProvisioningToken string `json:"provisioningToken"`

	// ProvisioningAddr is the Agent's loopback provisioning listener
	// (SRO_AGENT_PROVISIONING_ADDR; default 127.0.0.1:8789).
	ProvisioningAddr string `json:"provisioningAddr"`

	// ViteAddr is the OpenSRO client-next dev server's loopback listener
	// (default 127.0.0.1:5180), which already serves every published
	// game-archive image as a static file at
	// /assets/images/<Archive>_extracted/<inner>.texture. The console
	// fetches an item's icon from there to convert it to a PNG for the
	// web UI (internal/icondecode) - it does not read Media.pk2 or talk
	// to OpenSRO's own server process for this at all. Empty means the
	// default (a config written before this field existed).
	ViteAddr string `json:"viteAddr,omitempty"`

	// Admins are the console's own login accounts (bcrypt-hashed
	// passwords; never the game's own accounts). The setup wizard creates
	// the first one interactively.
	Admins []AdminAccount `json:"admins"`

	// SessionSecret signs the console's own login session cookies.
	SessionSecret string `json:"sessionSecret"`
}

// AdminAccount is one person allowed to sign in to this console instance.
type AdminAccount struct {
	Username     string `json:"username"`
	PasswordHash string `json:"passwordHash"`
}

// Path resolves where the config file lives: OPENSRO_CONSOLE_CONFIG if
// set, else opensro-console.json next to the running binary's working
// directory.
func Path() string {
	if override := os.Getenv("OPENSRO_CONSOLE_CONFIG"); override != "" {
		return override
	}
	return "opensro-console.json"
}

// Load reads the config file. ErrNotConfigured means first-run setup
// (see setup.go) has not happened yet; every other error is a real fault.
var ErrNotConfigured = errors.New("agentconfig: not configured yet")

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &cfg, nil
}

// Save writes the config file with owner-only permissions (it holds
// secrets: the operator token, the provisioning token, admin password
// hashes, the session-signing secret).
func (cfg *Config) Save(path string) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absOrDot(path)), 0o700); err != nil {
		return fmt.Errorf("prepare config directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func absOrDot(path string) string {
	dir := filepath.Dir(path)
	if dir == "" {
		return "."
	}
	return dir
}

// RandomToken returns a URL-safe random secret of n raw bytes, used for
// the operator token (when this agent is the one creating it), the
// provisioning token, and the session-signing secret.
func RandomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashPassword turns a console admin's password into a string safe to
// store on disk. See password.go for the scheme and why it's hand-rolled
// from the standard library instead of golang.org/x/crypto/bcrypt: this
// project aims to build with the Go toolchain alone, no module proxy
// reachable, so every dependency is either stdlib or vendored in-repo.
func HashPassword(password string) (string, error) {
	return hashPassword(password)
}

// VerifyPassword checks a login attempt against a stored hash.
func VerifyPassword(encoded, password string) bool {
	return verifyPassword(encoded, password)
}

// FindAdmin looks up a console admin by username (case-sensitive: console
// logins are a small, operator-managed list, not a public signup system).
func (cfg *Config) FindAdmin(username string) (AdminAccount, bool) {
	for _, admin := range cfg.Admins {
		if admin.Username == username {
			return admin, true
		}
	}
	return AdminAccount{}, false
}

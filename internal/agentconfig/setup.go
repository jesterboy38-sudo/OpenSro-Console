/*
===========================================================================

setup.go - the one-time, local-only setup wizard

Run once, by hand, on the machine hosting OpenSRO (see "can the console
create the admin token and server-side plugin?" in the project's own
notes: yes for the token, but something has to run locally first to stand
the agent up at all - this is that something). Everything after this is
remote: the console app in web/ talks to the agent's HTTP API from
anywhere once it is pointed at this machine's address and given the
operator-only login created here.

===========================================================================
*/
package agentconfig

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultListenAddr           = "0.0.0.0:7890"
	defaultShardID              = "global-official"
	defaultGameWorldControlAddr = "127.0.0.1:8791"
	defaultProvisioningAddr     = "127.0.0.1:8789"
	defaultViteAddr             = "127.0.0.1:5180"
	operatorTokenBytes          = 32
	provisioningTokenBytes      = 32
	sessionSecretBytes          = 32
)

// RunInteractiveSetup walks through first-run configuration on stdin/stdout
// and writes the result to path. It refuses to run if a config already
// exists there, to avoid silently replacing a live operator token or
// admin list - re-running setup on an already-configured install is a
// mistake the wizard should stop, not fix.
func RunInteractiveSetup(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists - delete it yourself first if you really want to start over (this would invalidate the current console logins and, if you also delete the OpenSRO-side token file, the operator token)", path)
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Println("OpenSRO Console - first-run setup")
	fmt.Println("This only needs to happen once per server. Run it on the machine OpenSRO itself runs on.")
	fmt.Println()

	serverDir := askPath(reader, "Path to your OpenSRO checkout's apps/server directory", "")
	shardID := askDefault(reader, "Shard ID to administer", defaultShardID)
	listenAddr := askDefault(reader, "Address for the console agent to listen on (reach this from wherever you'll run the console)", defaultListenAddr)

	operatorToken, operatorTokenPath, err := ensureOperatorToken(serverDir, shardID)
	if err != nil {
		return err
	}
	fmt.Printf("Operator token ready at %s\n", operatorTokenPath)

	provisioningToken, provisioningTokenPath, err := ensureProvisioningToken(serverDir)
	if err != nil {
		return err
	}
	fmt.Printf("Provisioning token ready at %s\n", provisioningTokenPath)
	fmt.Println()
	fmt.Println("IMPORTANT - one manual step this wizard cannot do for you:")
	fmt.Println("Your OpenSRO launch script must set these two environment variables before")
	fmt.Println("starting the Agent, or account creation from the console will not work:")
	fmt.Printf("  SRO_AGENT_PROVISIONING_TOKEN_PATH=%s\n", provisioningTokenPath)
	fmt.Printf("  SRO_AGENT_PROVISIONING_ADDR=%s   (only if you want a non-default address)\n", defaultProvisioningAddr)
	fmt.Println("Add those to your run script (run-local.ps1 or equivalent) and restart the stack once.")
	fmt.Println()

	fmt.Println("Now create the first console login (you can add more later from the console itself):")
	username := askDefault(reader, "Admin username", "")
	password := askPassword(reader, "Admin password")
	passwordHash, err := HashPassword(password)
	if err != nil {
		return err
	}

	sessionSecret, err := RandomToken(sessionSecretBytes)
	if err != nil {
		return err
	}

	cfg := &Config{
		ListenAddr:           listenAddr,
		OpenSROServerDir:     serverDir,
		ShardID:              shardID,
		OperatorToken:        operatorToken,
		GameWorldControlAddr: defaultGameWorldControlAddr,
		ProvisioningToken:    provisioningToken,
		ProvisioningAddr:     defaultProvisioningAddr,
		ViteAddr:             defaultViteAddr,
		Admins:               []AdminAccount{{Username: username, PasswordHash: passwordHash}},
		SessionSecret:        sessionSecret,
	}
	if err := cfg.Save(path); err != nil {
		return err
	}

	fmt.Println()
	fmt.Printf("Setup complete. Config written to %s.\n", path)
	fmt.Println("Restart your OpenSRO stack once (for the provisioning env vars above), then run")
	fmt.Println("this binary again without -setup to start serving the console API.")
	return nil
}

// ensureOperatorToken reads the shard's existing operator-token file if
// GameWorld (or a prior setup run) already created one, and never
// overwrites it - GameWorld is already trusting whatever is there the
// moment it starts. Only creates a new one when the file is genuinely
// missing.
func ensureOperatorToken(serverDir, shardID string) (token, path string, err error) {
	path = filepath.Join(serverDir, ".state", "shards", shardID, "authority", "operator-token")
	if existing, readErr := os.ReadFile(path); readErr == nil {
		return strings.TrimSpace(string(existing)), path, nil
	}
	token, err = RandomToken(operatorTokenBytes)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", fmt.Errorf("create authority directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		return "", "", fmt.Errorf("write operator token: %w", err)
	}
	return token, path, nil
}

// ensureProvisioningToken is the same idea for the Agent's own
// provisioning secret, which has no fixed default location upstream (it
// is named by SRO_AGENT_PROVISIONING_TOKEN_PATH), so this picks the
// conventional .state/agent/provisioning-token path and tells the
// operator to point their launch script at it.
func ensureProvisioningToken(serverDir string) (token, path string, err error) {
	path = filepath.Join(serverDir, ".state", "agent", "provisioning-token")
	if existing, readErr := os.ReadFile(path); readErr == nil {
		return strings.TrimSpace(string(existing)), path, nil
	}
	token, err = RandomToken(provisioningTokenBytes)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", fmt.Errorf("create agent state directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		return "", "", fmt.Errorf("write provisioning token: %w", err)
	}
	return token, path, nil
}

func askPath(reader *bufio.Reader, prompt, fallback string) string {
	for {
		value := askDefault(reader, prompt, fallback)
		if value == "" {
			fmt.Println("  this one is required")
			continue
		}
		if info, err := os.Stat(value); err != nil || !info.IsDir() {
			fmt.Printf("  %q does not look like a directory - try again\n", value)
			continue
		}
		return value
	}
}

func askDefault(reader *bufio.Reader, prompt, fallback string) string {
	if fallback != "" {
		fmt.Printf("%s [%s]: ", prompt, fallback)
	} else {
		fmt.Printf("%s: ", prompt)
	}
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return fallback
	}
	return line
}

func askPassword(reader *bufio.Reader, prompt string) string {
	// This project builds against nothing but stdlib (see password.go),
	// which rules out golang.org/x/term's raw-mode hidden input too - so
	// the password is visible as you type it here. Run this somewhere
	// private, the same care you'd take typing any other admin password.
	fmt.Printf("%s (visible as you type): ", prompt)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

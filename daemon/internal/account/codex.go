package account

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const (
	envCodexHome = "CODEX_HOME"
	// Where Codex keeps its list of conversations, when that is not in its
	// home.
	envCodexState = "CODEX_SQLITE_HOME"
)

var (
	// The directories that are the same for every account.
	codexShared = []string{"agents", "archived_sessions", "hooks", "plugins", "prompts", "rules", "sessions", "skills"}

	// Settings that say how to sign in, or where the models are.
	codexLogin = []string{
		"chatgpt_base_url", "forced_chatgpt_workspace_id", "forced_login_method", "model_provider", "openai_base_url",
		"preferred_auth_method",
	}
)

// codexPrivate tells the variables that sign Codex in before it looks at the
// login in its home.
func codexPrivate(name string) bool {
	switch strings.ToUpper(name) {
	case "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", envCodexHome, envCodexState:
		return true
	}
	return false
}

func codexOwn() (string, error) {
	if home := os.Getenv(envCodexHome); home != "" {
		return home, nil
	}
	user, err := os.UserHomeDir()
	return filepath.Join(user, ".codex"), err
}

// codexState returns where the user's own Codex keeps its list of
// conversations. The accounts use the same.
func codexState() string {
	if dir := os.Getenv(envCodexState); dir != "" {
		return dir
	}
	own, _ := codexOwn()
	return own
}

func prepareCodex(home string) error {
	own, err := codexOwn()
	if err != nil {
		return err
	}
	if err := shareAll(own, home, codexShared); err != nil {
		return err
	}
	// The user's settings, and those of their profiles.
	names := map[string]bool{"config.toml": true}
	for _, dir := range []string{own, filepath.Join(home, copies)} {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".config.toml") {
				names[entry.Name()] = true
			}
		}
	}
	for name := range names {
		if err := follow(filepath.Join(own, name), home, name, asTOML, withoutProvider); err != nil {
			if name == "config.toml" && !copied(home, name) {
				return err
			}
			slog.Warn("an account goes without a change to the user's settings", "err", err)
		}
	}
	if err := follow(filepath.Join(own, "hooks.json"), home, "hooks.json", asJSON, nil); err != nil {
		slog.Warn("an account does without the user's hooks", "err", err)
	}
	instructions, err := os.ReadFile(filepath.Join(own, "AGENTS.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return followText(instructions, home, "AGENTS.md")
}

func withoutProvider(config map[string]any) map[string]any {
	for _, key := range codexLogin {
		delete(config, key)
	}
	return config
}

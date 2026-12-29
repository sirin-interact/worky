package account

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const envClaudeHome = "CLAUDE_CONFIG_DIR"

var (
	// The directories that are the same for every account: conversations and
	// what belongs to them, and what the user has set up. Skills are shared one
	// by one.
	claudeShared = []string{
		"agent-memory", "agents", "commands", "file-history", "hooks", "output-styles", "paste-cache", "plans",
		"plugins", "projects", "rules", "session-env", "tasks", "themes", "todos", "workflows",
	}

	// The parts of .claude.json that the user has decided on. The rest is
	// Claude's, and some of it is about the login.
	claudeState = []string{
		"autoUpdates", "autoUpdatesProtectedForNative", "editorMode", "hasCompletedOnboarding", "installMethod",
		"lastOnboardingVersion", "mcpServers", "theme",
	}
	claudeProject = []string{
		"allowedTools", "disabledMcpjsonServers", "enabledMcpjsonServers", "hasClaudeMdExternalIncludesApproved",
		"hasTrustDialogAccepted", "mcpContextUris", "mcpServers",
	}

	// Settings that say how to sign in.
	claudeLogin = []string{
		"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "gcpAuthRefresh", "forceLoginMethod", "forceLoginOrgUUID",
	}
)

// claudePrivate tells the variables that sign Claude in, or send it elsewhere,
// before it looks at the login in its directory.
func claudePrivate(name string) bool {
	name = strings.ToUpper(name)
	switch name {
	case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_CUSTOM_HEADERS",
		"ANTHROPIC_PROFILE", "ANTHROPIC_CONFIG_DIR", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID",
		"ANTHROPIC_WORKSPACE_ID", "CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_SESSION_ACCESS_TOKEN",
		envClaudeHome:
		return true
	}
	return strings.HasPrefix(name, "CLAUDE_CODE_OAUTH_") || strings.HasPrefix(name, "CLAUDE_CODE_USE_") &&
		!strings.HasPrefix(name, "CLAUDE_CODE_USE_POWERSHELL")
}

// claudeOwn returns the user's own directory of Claude, and the file that is
// beside it unless the user has moved the directory.
func claudeOwn() (home, state string, err error) {
	if home = os.Getenv(envClaudeHome); home != "" {
		return home, filepath.Join(home, ".claude.json"), nil
	}
	user, err := os.UserHomeDir()
	return filepath.Join(user, ".claude"), filepath.Join(user, ".claude.json"), err
}

// prepareClaude brings the directory of an account up to date.
func prepareClaude(home string) error {
	own, state, err := claudeOwn()
	if err != nil {
		return err
	}
	if err := shareAll(own, home, claudeShared); err != nil {
		return err
	}
	if err := shareSkills(filepath.Join(own, "skills"), filepath.Join(home, "skills")); err != nil {
		return err
	}
	// Claude follows this to the user's own, so it is always the current one.
	line := "@" + strings.ReplaceAll(filepath.ToSlash(filepath.Join(own, "CLAUDE.md")), " ", `\ `) + "\n"
	if err := followText([]byte(line), home, "CLAUDE.md"); err != nil {
		return err
	}
	// Without the user's settings Claude would do what they forbid, and clear
	// away conversations that they keep.
	if err := follow(filepath.Join(own, "settings.json"), home, "settings.json", asJSON, withoutLogin); err != nil {
		if !copied(home, "settings.json") {
			return err
		}
		slog.Warn("an account keeps the settings it has", "err", err)
	}
	if err := follow(filepath.Join(own, "keybindings.json"), home, "keybindings.json", asJSON, nil); err != nil {
		slog.Warn("an account does without the user's keys", "err", err)
	}
	if err := followState(state, home); err != nil {
		slog.Warn("an account does without some of what the user has set up", "err", err)
	}
	return nil
}

// How long a lock of Claude's counts. Its own rule is 10 seconds.
const claudeLockLimit = 10 * time.Second

// followState brings .claude.json up to date. Claude writes that one all the
// time, so it is left for the next session when a Claude is at it just now.
func followState(own, home string) error {
	lock := filepath.Join(home, ".claude.json.lock")
	if info, err := os.Stat(lock); err == nil && time.Since(info.ModTime()) > claudeLockLimit {
		_ = os.Remove(lock)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	defer os.Remove(lock)
	return follow(own, home, ".claude.json", asJSON, decisions)
}

// withoutLogin takes out of the user's settings what says how to sign in.
func withoutLogin(settings map[string]any) map[string]any {
	for _, key := range claudeLogin {
		delete(settings, key)
	}
	if env, ok := settings["env"].(map[string]any); ok {
		for name := range env {
			if claudePrivate(name) {
				delete(env, name)
			}
		}
	}
	return settings
}

// decisions picks what the user has decided on out of .claude.json.
func decisions(state map[string]any) map[string]any {
	out := only(state, claudeState)
	projects := make(map[string]any)
	known, _ := state["projects"].(map[string]any)
	for path, project := range known {
		if project, ok := project.(map[string]any); ok {
			if project = only(project, claudeProject); len(project) > 0 {
				projects[path] = project
			}
		}
	}
	if len(projects) > 0 {
		out["projects"] = projects
	}
	return out
}

func only(from map[string]any, keys []string) map[string]any {
	out := make(map[string]any)
	for _, key := range keys {
		if value, ok := from[key]; ok {
			out[key] = value
		}
	}
	return out
}

// notTheUsers tells the entries among the skills that Claude keeps there for
// the account.
func notTheUsers(skill string) bool { return skill == "synced" || strings.HasPrefix(skill, ".") }

// shareSkills links the user's skills one by one, because Claude keeps those of
// an account in the same directory. One that was made in the account becomes
// one of the user's.
func shareSkills(own, home string) error {
	for _, dir := range []string{own, home} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	here, err := os.ReadDir(home)
	if err != nil {
		return err
	}
	for _, entry := range here {
		name := entry.Name()
		path, theirs := filepath.Join(home, name), filepath.Join(own, name)
		if notTheUsers(name) {
			continue
		}
		if target, err := os.Readlink(path); err == nil {
			// Installers put links there as well, which lead elsewhere.
			if _, err := os.Stat(theirs); errors.Is(err, fs.ErrNotExist) && sameDir(filepath.Dir(target), own) {
				if err := os.Remove(path); err != nil {
					return err
				}
			}
			continue
		}
		if _, err := os.Lstat(theirs); entry.IsDir() && errors.Is(err, fs.ErrNotExist) {
			if err := statefile.Rename(path, theirs); err != nil {
				slog.Info("a skill stays with its account for now", "skill", path, "err", err)
			}
		}
	}
	theirs, err := os.ReadDir(own)
	if err != nil {
		return err
	}
	for _, entry := range theirs {
		path := filepath.Join(own, entry.Name())
		if info, err := os.Stat(path); notTheUsers(entry.Name()) || err != nil || !info.IsDir() {
			continue
		}
		// The account may have another skill by this name.
		here := filepath.Join(home, entry.Name())
		if target, err := os.Readlink(here); err == nil && !sameDir(filepath.Dir(target), own) {
			continue
		}
		if err := share(path, here); err != nil && !errors.Is(err, errOccupied) {
			return err
		}
	}
	return nil
}

func sameDir(a, b string) bool {
	one, err := os.Stat(a)
	if err != nil {
		return false
	}
	other, err := os.Stat(b)
	return err == nil && os.SameFile(one, other)
}

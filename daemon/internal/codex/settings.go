package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// settings are what holds for a conversation. The answer to thread/resume has
// other names for some than the news of a change.
type settings struct {
	Model    string          `json:"model"`
	Effort   string          `json:"effort"`
	Effort2  string          `json:"reasoningEffort"`
	Approval json.RawMessage `json:"approvalPolicy"`
	Reviewer string          `json:"approvalsReviewer"`
	Sandbox  json.RawMessage `json:"sandboxPolicy"`
	Sandbox2 json.RawMessage `json:"sandbox"`
	Way      *struct {
		Mode string `json:"mode"`
	} `json:"collaborationMode"`
}

func (s settings) plans() bool { return s.Way != nil && s.Way.Mode == "plan" }

// modes are the ones that SetMode takes. Codex can also do without asking
// anything, which its user has to choose in the terminal.
var modes = []protocol.AgentMode{protocol.ModeAsk, protocol.ModeSandbox, protocol.ModeAuto, protocol.ModePlan}

// mode puts the settings in one word, or returns nil when none is right.
func (s settings) mode() *protocol.AgentMode {
	if s.plans() {
		return new(protocol.ModePlan)
	}
	var approval string
	_ = json.Unmarshal(s.Approval, &approval)
	var sandbox struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(s.Sandbox, &sandbox)
	switch {
	case approval == "" || sandbox.Type == "":
		return nil
	case sandbox.Type == "dangerFullAccess":
		return new(protocol.ModeAll)
	case approval == "never":
		return new(protocol.ModeDeny)
	case approval == "untrusted" || sandbox.Type == "readOnly":
		return new(protocol.ModeAsk)
	case sandbox.Type == "workspaceWrite" && s.Reviewer != "" && s.Reviewer != "user":
		return new(protocol.ModeAuto)
	case sandbox.Type == "workspaceWrite":
		return new(protocol.ModeSandbox)
	}
	return nil
}

// setSettings takes the settings of the session's conversation.
func (c *Source) setSettings(s settings) {
	s.Effort = cmp.Or(s.Effort, s.Effort2)
	if len(s.Sandbox) == 0 {
		s.Sandbox = s.Sandbox2
	}
	if s.Way == nil {
		s.Way = c.is.Way
	}
	c.is = s
	c.show()
}

var errMode = errors.New("Codex has no such mode")

// way is what has Codex plan, or work as ever.
func (s settings) way(name string) object {
	return object{"mode": name, "settings": object{"model": s.Model, "reasoning_effort": orNull(s.Effort), "developer_instructions": nil}}
}

// carryOut has Codex work again after a plan. What it may do without asking
// stays as its user has set it, also where Worky has no word for that.
func (c *Source) carryOut(ctx context.Context) error {
	c.mu.Lock()
	is, t := c.is, c.main
	s, err := c.connected()
	c.mu.Unlock()
	if err != nil || t == nil {
		return cmp.Or(err, errNoConnection)
	}
	return c.update(ctx, s, t, object{"threadId": t.id, "collaborationMode": is.way("default")})
}

// SetMode changes what Codex may do without asking, from the next turn on. The
// user's settings stay as they are.
func (c *Source) SetMode(ctx context.Context, mode protocol.AgentMode) error {
	c.mu.Lock()
	is, t := c.is, c.main
	s, err := c.connected()
	c.mu.Unlock()
	if err != nil || t == nil {
		return cmp.Or(err, errNoConnection)
	}
	params := object{"threadId": t.id}
	if mode == protocol.ModePlan {
		params["collaborationMode"] = is.way("plan")
	} else {
		if is.plans() {
			params["collaborationMode"] = is.way("default")
		}
		params["approvalPolicy"], params["approvalsReviewer"] = "on-request", "user"
		switch mode {
		case protocol.ModeAsk:
			params["sandboxPolicy"] = object{"type": "readOnly", "networkAccess": false}
		case protocol.ModeAuto:
			params["approvalsReviewer"] = "auto_review"
			fallthrough
		case protocol.ModeSandbox:
			if params["sandboxPolicy"], err = c.workspace(ctx, s, is); err != nil {
				return err
			}
		default:
			return errMode
		}
	}
	return c.update(ctx, s, t, params)
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// workspace returns the sandbox in which Codex can write in its folder, with
// what the user has allowed besides.
func (c *Source) workspace(ctx context.Context, s *conn, is settings) (any, error) {
	var now struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(is.Sandbox, &now); now.Type == "workspaceWrite" {
		return is.Sandbox, nil
	}
	var set struct {
		Config struct {
			Workspace struct {
				Roots   []string `json:"writable_roots"`
				Network bool     `json:"network_access"`
				NoTmp   bool     `json:"exclude_slash_tmp"`
				NoTemp  bool     `json:"exclude_tmpdir_env_var"`
			} `json:"sandbox_workspace_write"`
		} `json:"config"`
	}
	if err := s.ask(ctx, "config/read", object{"cwd": c.cwd, "includeLayers": false}, &set); err != nil {
		return nil, err
	}
	w := set.Config.Workspace
	return object{
		"type": "workspaceWrite", "writableRoots": append([]string{}, w.Roots...), "networkAccess": w.Network,
		"excludeSlashTmp": w.NoTmp, "excludeTmpdirEnvVar": w.NoTemp,
	}, nil
}

// update changes settings. Before the first message the server does not say
// that it has, so they are noted here as well.
func (c *Source) update(ctx context.Context, s *conn, t *thread, params object) error {
	return s.call(ctx, "thread/settings/update", params, func(json.RawMessage) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if t != c.main || t.follows {
			return
		}
		data, _ := json.Marshal(params)
		next := c.is
		_ = json.Unmarshal(data, &next)
		c.setSettings(next)
	})
}

// model is one that Codex offers.
type model struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Efforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

var errModel = errors.New("Codex does not offer this model with this effort")

// SetModel changes the model of the conversation. The server takes any name,
// so it is looked up before.
func (c *Source) SetModel(ctx context.Context, name, effort string) error {
	c.mu.Lock()
	t, list := c.main, c.models
	s, err := c.connected()
	c.mu.Unlock()
	if err != nil || t == nil {
		return cmp.Or(err, errNoConnection)
	}
	if list == nil {
		var is struct {
			Data []model `json:"data"`
		}
		if err := s.ask(ctx, "model/list", object{"includeHidden": true}, &is); err != nil {
			return err
		}
		c.mu.Lock()
		list, c.models = is.Data, is.Data
		c.mu.Unlock()
	}
	i := slices.IndexFunc(list, func(m model) bool { return m.ID == name || m.Model == name })
	if i < 0 {
		return errModel
	}
	params := object{"threadId": t.id, "model": list[i].Model}
	if effort != "" {
		if len(list[i].Efforts) > 0 && !slices.ContainsFunc(list[i].Efforts, func(e struct {
			Effort string `json:"reasoningEffort"`
		}) bool {
			return e.Effort == effort
		}) {
			return errModel
		}
		params["effort"] = effort
	}
	return c.update(ctx, s, t, params)
}

// answerLimit is how long the server gets for something that it only looks up.
const answerLimit = 10 * time.Second

// Command contract writes down what the protocol's JSON messages look like,
// from the Go types: packages/protocol/testdata/contract.json. A test in
// packages/protocol compares that with the TypeScript types.
//
// Run it with go generate after a change to the messages.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	p "github.com/sirin-interact/worky/daemon/internal/protocol"
)

type none struct{}

// methods has the params and the result of every method.
var methods = map[string][2]any{
	p.MethodHello:                 {p.HelloParams{}, p.HelloResult{}},
	p.MethodDaemonStop:            {none{}, none{}},
	p.MethodSessionList:           {none{}, p.SessionListResult{}},
	p.MethodSessionCreate:         {p.SessionCreateParams{}, p.SessionResult{}},
	p.MethodSessionAnswer:         {p.SessionAnswerParams{}, none{}},
	p.MethodSessionRename:         {p.SessionRenameParams{}, none{}},
	p.MethodSessionRestart:        {p.SessionRestartParams{}, p.SessionResult{}},
	p.MethodSessionClose:          {p.SessionIDParams{}, none{}},
	p.MethodSessionSleep:          {p.SessionSleepParams{}, none{}},
	p.MethodTerminalAttach:        {p.TerminalAttachParams{}, p.TerminalAttachResult{}},
	p.MethodTerminalDetach:        {p.TerminalDetachParams{}, none{}},
	p.MethodTerminalResize:        {p.TerminalResizeParams{}, none{}},
	p.MethodProjectList:           {none{}, p.ProjectListResult{}},
	p.MethodProjectAdd:            {p.ProjectAddParams{}, p.ProjectResult{}},
	p.MethodProjectRename:         {p.ProjectRenameParams{}, none{}},
	p.MethodProjectRemove:         {p.ProjectIDParams{}, none{}},
	p.MethodWorktreeCreate:        {p.WorktreeCreateParams{}, p.WorktreeResult{}},
	p.MethodWorktreeRename:        {p.WorktreeRenameParams{}, none{}},
	p.MethodWorktreeKeep:          {p.WorktreeKeepParams{}, none{}},
	p.MethodWorktreeRemove:        {p.WorktreeRemoveParams{}, none{}},
	p.MethodFsRoots:               {none{}, p.FsRootsResult{}},
	p.MethodFsList:                {p.FsPathParams{}, p.FsListResult{}},
	p.MethodFsStat:                {p.FsPathParams{}, p.FsStatResult{}},
	p.MethodFsRead:                {p.FsReadParams{}, p.FsReadResult{}},
	p.MethodFsWrite:               {p.FsWriteParams{}, p.FsWriteResult{}},
	p.MethodFsMkdir:               {p.FsPathParams{}, none{}},
	p.MethodFsRename:              {p.FsRenameParams{}, none{}},
	p.MethodFsRemove:              {p.FsRemoveParams{}, none{}},
	p.MethodFsWatch:               {p.FsPathParams{}, p.FsWatchResult{}},
	p.MethodFsUnwatch:             {p.FsUnwatchParams{}, none{}},
	p.MethodFsSearch:              {p.FsSearchParams{}, p.FsSearchResult{}},
	p.MethodGitStatus:             {p.GitPathParams{}, p.GitStatusResult{}},
	p.MethodGitStage:              {p.GitFilesParams{}, none{}},
	p.MethodGitUnstage:            {p.GitFilesParams{}, none{}},
	p.MethodGitCommit:             {p.GitCommitParams{}, p.GitCommitResult{}},
	p.MethodGitDiff:               {p.GitDiffParams{}, p.GitDiffResult{}},
	p.MethodGitDiscard:            {p.GitFilesParams{}, none{}},
	p.MethodGitBranches:           {p.GitPathParams{}, p.GitBranchesResult{}},
	p.MethodGitFetch:              {p.GitPathParams{}, none{}},
	p.MethodGitPull:               {p.GitPathParams{}, none{}},
	p.MethodGitPush:               {p.GitPathParams{}, none{}},
	p.MethodGitWatch:              {p.GitPathParams{}, p.GitWatchParams{}},
	p.MethodGitUnwatch:            {p.GitWatchParams{}, none{}},
	p.MethodRunCreate:             {command("plan"), p.RunReceipt{}},
	p.MethodRunExtend:             {command("runId expectedSeq tasks joinInto?"), p.RunReceipt{}},
	p.MethodRunStart:              {command("runId expectedSeq"), p.RunReceipt{}},
	p.MethodRunCancel:             {command("runId expectedSeq"), p.RunReceipt{}},
	p.MethodRunRelease:            {command("runId expectedSeq"), p.RunReceipt{}},
	p.MethodTaskRetry:             {command(attempt), p.RunReceipt{}},
	p.MethodAttemptReport:         {command(attempt + " message?"), p.RunReceipt{}},
	p.MethodAttemptAsk:            {command(attempt + " message"), p.RunReceipt{}},
	p.MethodAttemptResolveUnknown: {command(attempt + " message"), p.RunReceipt{}},
	p.MethodDecisionResolve:       {command(attempt + " decisionId artifactId? choice"), p.RunReceipt{}},
	p.MethodRunSubscribe:          {none{}, none{}},
	p.MethodRunGet:                {query("runId"), p.Run{}},
	p.MethodRunList:               {query("projectId? before? openOnly?"), p.RunListResult{}},
	p.MethodRunEvents:             {query("runId afterSeq"), p.RunEventsResult{}},
	p.MethodCommandGet:            {query("commandId"), p.RunReceipt{}},
	p.MethodAttemptGet:            {query("runId attemptId"), p.Attempt{}},
	p.MethodFsSave:                {p.FsSaveParams{}, p.FsWriteResult{}},
	p.MethodHostInfo:              {none{}, p.HostInfo{}},
	p.MethodProjectInspect:        {p.ProjectAddParams{}, p.Repository{}},
	p.MethodProjectInit:           {p.ProjectInitParams{}, p.ProjectResult{}},
	p.MethodProjectClone:          {p.ProjectCloneParams{}, p.ProjectResult{}},
	p.MethodGitRemote:             {p.GitRemoteParams{}, p.GitRemote{}},
	p.MethodGitRemoteAdd:          {p.GitRemoteAddParams{}, none{}},
	p.MethodGitSync:               {p.GitSyncParams{}, p.GitSyncResult{}},
	p.MethodUsageCodex:            {none{}, p.RateLimits{}},
	p.MethodUsageAgy:              {none{}, p.RateLimits{}},
	p.MethodAccountList:           {p.AccountListParams{}, p.AccountListResult{}},
	p.MethodAccountAdd:            {p.AccountAddParams{}, p.AccountResult{}},
	p.MethodAccountRename:         {p.AccountRenameParams{}, none{}},
	p.MethodAccountRemove:         {p.AccountRemoveParams{}, none{}},
	p.MethodAccountSetDefault:     {p.AccountSetDefaultParams{}, none{}},
	p.MethodAccountUsage:          {p.AccountIDParams{}, p.AccountUsage{}},
	p.MethodSessionMove:           {p.SessionMoveParams{}, p.SessionResult{}},
	p.MethodAgentSubscribe:        {none{}, none{}},
	p.MethodAgentOpen:             {p.AgentOpenParams{}, p.AgentOpenResult{}},
	p.MethodAgentMore:             {p.AgentMoreParams{}, p.AgentMoreResult{}},
	p.MethodAgentClose:            {p.AgentViewParams{}, none{}},
	p.MethodAgentRead:             {p.AgentReadParams{}, p.AgentReadResult{}},
	p.MethodAgentFollow:           {p.AgentFollowParams{}, p.AgentOutput{}},
	p.MethodAgentUnfollow:         {p.AgentFollowParams{}, none{}},
	p.MethodAgentAnswer:           {p.AgentAnswerParams{}, none{}},
	p.MethodAgentHandBack:         {p.AgentHandBackParams{}, none{}},
	p.MethodAgentSend:             {p.AgentSendParams{}, p.AgentSendResult{}},
	p.MethodAgentTakeBack:         {p.AgentTakeBackParams{}, p.AgentTakeBackResult{}},
	p.MethodAgentInterrupt:        {p.AgentInterruptParams{}, none{}},
	p.MethodAgentSetMode:          {p.AgentSetModeParams{}, none{}},
	p.MethodAgentSetModel:         {p.AgentSetModelParams{}, none{}},
	p.MethodAgentCommands:         {p.AgentCommandsParams{}, p.AgentCommandsResult{}},
	p.MethodAgentContext:          {p.AgentContextParams{}, p.AgentContextResult{}},
	p.MethodAgentPicture:          {p.AgentPictureParams{}, p.AgentPictureResult{}},
	p.MethodTeamList:              {p.TeamListParams{}, p.TeamListResult{}},
	p.MethodTeamGet:               {p.TeamGetParams{}, p.TeamDelta{}},
	p.MethodTeamCreate:            {p.TeamCreateParams{}, p.TeamResult{}},
	p.MethodTeamInvite:            {p.TeamInviteParams{}, p.TeamInviteResult{}},
	p.MethodTeamJoin:              {p.TeamJoinParams{}, p.TeamResult{}},
	p.MethodTeamLeave:             {p.TeamIDParams{}, none{}},
	p.MethodTeamRemoveMember:      {p.TeamMemberParams{}, none{}},
	p.MethodTeamLink:              {p.TeamLinkParams{}, none{}},
	p.MethodTeamDo:                {p.TeamDoParams{}, p.TeamDoResult{}},
	p.MethodTeamDiscard:           {p.TeamDiscardParams{}, none{}},
	p.MethodTeamHost:              {p.TeamIDParams{}, p.TeamResult{}},
	p.MethodDeviceList:            {none{}, p.DeviceListResult{}},
	p.MethodDeviceLink:            {none{}, p.DeviceLinkResult{}},
	p.MethodDeviceUnlink:          {p.DeviceLinkParams{}, none{}},
	p.MethodDeviceConnect:         {p.DeviceLinkParams{}, p.DeviceResult{}},
	p.MethodDeviceRename:          {p.DeviceRenameParams{}, none{}},
	p.MethodDeviceRemove:          {p.DeviceRemoveParams{}, none{}},
	p.MethodDeviceRelays:          {p.DeviceRelaysParams{}, none{}},
	p.MethodFolderRecent:          {p.FolderRecentParams{}, p.FolderListResult{}},
	p.MethodFolderFind:            {p.FolderFindParams{}, p.FolderListResult{}},
	p.MethodFolderScan:            {p.FolderScanParams{}, p.FolderListResult{}},
	p.MethodFolderStop:            {none{}, none{}},
}

// Each run method accepts a subset of the shared command or query envelope.
// Pick the fields by their JSON names, preserving their actual Go wire types.
type selection struct {
	envelope any
	fields   string
}

const attempt = "runId taskId attemptId generation"

func command(fields string) selection {
	return selection{p.RunCommand{}, "storeId commandId " + fields}
}
func query(fields string) selection { return selection{p.RunQuery{}, fields} }

func (d describer) params(v any) any {
	s, ok := v.(selection)
	if !ok {
		return d.shape(reflect.TypeOf(v))
	}
	all := d.shape(reflect.TypeOf(s.envelope)).(map[string]any)
	out := map[string]any{}
	for _, field := range strings.Fields(s.fields) {
		name := strings.TrimSuffix(field, "?")
		value, ok := all[name]
		if !ok {
			value, ok = all[name+"?"]
		}
		if !ok {
			panic("unknown parameter " + name)
		}
		out[field] = value
	}
	return out
}

// events has the data of every event.
var events = map[string]any{
	p.EventSessionCreated: p.SessionResult{},
	p.EventSessionUpdated: p.SessionResult{},
	p.EventSessionClosed:  p.SessionIDParams{},
	p.EventProjectAdded:   p.ProjectResult{},
	p.EventProjectUpdated: p.ProjectResult{},
	p.EventProjectRemoved: p.ProjectIDParams{},
	p.EventFsChanged:      p.FsChanged{},
	p.EventGitChanged:     p.GitWatchParams{},
	p.EventRunChanged:     p.RunReceipt{},
	p.EventAccountChanged: p.AccountListResult{},
	p.EventAgentChanged:   p.AgentChanged{},
	p.EventAgentOutput:    p.AgentOutput{},
	p.EventTeamChanged:    p.TeamResult{},
	p.EventTeamRemoved:    p.TeamIDParams{},
	p.EventDeviceChanged:  p.DeviceListResult{},
	p.EventDeviceJoined:   p.DeviceResult{},
	p.EventFolderFound:    p.FolderFound{},
}

// types are the messages that are neither, by their names in TypeScript.
var types = map[string]any{
	"Health":        p.Health{},
	"ProtocolError": p.Error{},
	"Report":        p.Report{},
}

// numbers are the constants both sides have, by their names in TypeScript.
var numbers = map[string]int{
	"MIN_PROTOCOL_VERSION": p.MinVersion,
	"PROTOCOL_VERSION":     p.MaxVersion,
	"MAX_FILE_CHUNK":       p.MaxFileChunk,
	"MAX_FRAME_PAYLOAD":    p.MaxFramePayload,
	"MAX_AGENT_MESSAGE":    p.MaxAgentMessage,
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "contract:", err)
		os.Exit(1)
	}
}

// run is started by go generate in the directory of package protocol.
func run() error {
	consts, err := constants(".")
	if err != nil {
		return err
	}
	d := describer{values: map[string][]string{}}
	for _, c := range consts {
		if c.typ != "" {
			d.values[c.typ] = append(d.values[c.typ], c.value)
		}
		// A method nobody wrote down here would go unchecked.
		if _, ok := methods[c.value]; !ok && strings.HasPrefix(c.name, "Method") {
			return fmt.Errorf("%s is not in the list of methods", c.name)
		}
		if _, ok := events[c.value]; !ok && strings.HasPrefix(c.name, "Event") {
			return fmt.Errorf("%s is not in the list of events", c.name)
		}
	}
	statuses := slices.Concat(d.values["RunStatus"], d.values["TaskStatus"])
	slices.Sort(statuses)
	d.values["EventStatus"] = slices.Compact(statuses)

	out := struct {
		Comment string         `json:"comment"`
		Methods map[string]any `json:"methods"`
		Events  map[string]any `json:"events"`
		Types   map[string]any `json:"types"`
		Numbers map[string]int `json:"numbers"`
	}{
		Comment: "Written by go generate in daemon/internal/protocol. Do not edit.",
		Methods: map[string]any{}, Events: map[string]any{}, Types: map[string]any{}, Numbers: numbers,
	}
	for name, sides := range methods {
		out.Methods[name] = map[string]any{"params": d.params(sides[0]), "result": d.shape(reflect.TypeOf(sides[1]))}
	}
	for name, data := range events {
		out.Events[name] = d.shape(reflect.TypeOf(data))
	}
	for name, message := range types {
		out.Types[name] = d.shape(reflect.TypeOf(message))
	}

	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.FromSlash("../../../packages/protocol/testdata/contract.json"), append(data, '\n'), 0o644)
}

type describer struct {
	values map[string][]string // of the string types with a fixed set, by the type's name
}

// shape describes a type the way it looks in JSON: "string", "number",
// "boolean" or "unknown", {"oneOf": values} for one of some strings, [shape]
// for a list, {"map": shape} for a map with any names, {"nullable": shape},
// or an object of its fields, where a name that ends in "?" may be missing.
// It panics on what it does not know, so that nothing is described wrongly.
func (d describer) shape(t reflect.Type) any {
	switch t {
	case reflect.TypeFor[json.RawMessage]():
		return "unknown"
	case reflect.TypeFor[[]byte]():
		return "string" // base64
	}
	switch t.Kind() {
	case reflect.String:
		if t == reflect.TypeFor[string]() {
			return "string"
		}
		values := slices.Sorted(slices.Values(d.values[t.Name()]))
		if len(values) == 0 {
			panic("no constants of the type " + t.String())
		}
		return map[string]any{"oneOf": values}
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Uint32, reflect.Uint64, reflect.Float64:
		return "number"
	case reflect.Pointer:
		return map[string]any{"nullable": d.shape(t.Elem())}
	case reflect.Slice:
		return []any{d.shape(t.Elem())}
	case reflect.Map:
		return map[string]any{"map": d.shape(t.Elem())}
	case reflect.Struct:
		if t != reflect.TypeFor[p.Report]() {
			// Only a report takes a state back. No session has it.
			d.values = maps.Clone(d.values)
			d.values["State"] = slices.DeleteFunc(slices.Clone(d.values["State"]), func(v string) bool { return v == string(p.StateNone) })
		}
		fields := map[string]any{}
		for i := range t.NumField() {
			f := t.Field(i)
			name, option, _ := strings.Cut(f.Tag.Get("json"), ",")
			typ := f.Type
			if f.Anonymous && name == "" && typ.Kind() == reflect.Struct {
				maps.Copy(fields, d.shape(typ).(map[string]any))
				continue
			}
			switch option {
			case "":
			case "omitempty":
				name += "?"
				if typ.Kind() == reflect.Pointer {
					typ = typ.Elem() // nil is left out, never null
				}
			default:
				panic(t.String() + "." + f.Name + " has a tag this does not know")
			}
			fields[name] = d.shape(typ)
		}
		return fields
	}
	panic("no message should have a " + t.String())
}

type constant struct{ name, typ, value string }

// constants returns the string constants of the package in dir.
func constants(dir string) ([]constant, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	found := map[string]constant{}
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, s := range group.Specs {
				spec := s.(*ast.ValueSpec)
				for i, value := range spec.Values {
					lit, ok := value.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					text, err := strconv.Unquote(lit.Value)
					if err != nil {
						return nil, err
					}
					c := constant{name: spec.Names[i].Name, value: text}
					if typ, ok := spec.Type.(*ast.Ident); ok {
						c.typ = typ.Name
					}
					found[c.name] = c
				}
			}
		}
	}
	return slices.SortedFunc(maps.Values(found), func(a, b constant) int { return strings.Compare(a.name, b.name) }), nil
}

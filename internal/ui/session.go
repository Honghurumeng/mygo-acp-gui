package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
	"github.com/reed/acp-gui/internal/updatecheck"
)

// discover resolves the login shell environment, builds the builtin launch
// specs and probes each one with initialize. One missing agent must not hide
// the other.
func (a *App) startDiscovery() {
	if a.closed.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.discoverMu.Lock()
	if a.discoverCancel != nil {
		a.discoverCancel()
	}
	a.discoverCancel = cancel
	a.discoverMu.Unlock()
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		a.discover(ctx)
	}()
}

// installPiExtensions writes the bundled pi extensions into pi's user
// extensions directory, so the pi processes the vendored adapter starts expose
// the delegate tool and report the live token rate. Both files stay inert
// outside ACP (they check PI_ACP), and a failure only costs that feature:
// discovery still runs every agent.
func (a *App) installPiExtensions(ctx context.Context, env agent.Environment) {
	if env.PiPath == "" || ctx.Err() != nil {
		return
	}
	for _, ext := range []struct {
		name    string
		install func(agent.Environment) (string, bool, error)
	}{
		{"subagent", agent.InstallPiSubagentExtension},
		{"tps", agent.InstallPiTPSExtension},
	} {
		path, changed, err := ext.install(env)
		if err != nil {
			a.appendAgentLog(agent.PiID, []byte("["+ext.name+"] "+err.Error()+"\n"))
			continue
		}
		if changed {
			a.appendAgentLog(agent.PiID, []byte("["+ext.name+"] installed "+path+"\n"))
		}
	}
}

func (a *App) cancelDiscovery() {
	a.discoverMu.Lock()
	cancel := a.discoverCancel
	a.discoverCancel = nil
	a.discoverMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) discover(ctx context.Context) {
	env := agent.ResolveEnvironment(ctx, a.resolveOpts)
	a.installPiExtensions(ctx, env)
	results := agent.BuiltinLaunchResults(a.Resources, env, a.agyProvider())
	statuses := make([]AgentStatus, len(results))

	var wg sync.WaitGroup
	for i, result := range results {
		statuses[i] = AgentStatus{
			ID:          result.ID,
			Name:        result.Name,
			Version:     result.Spec.Version,
			InstallHint: result.InstallHint,
			Status:      AgentProbing,
		}
		if result.Err != nil {
			statuses[i].Status = AgentMissing
			statuses[i].Detail = result.Err.Error()
			continue
		}
		wg.Add(1)
		go func(i int, result agent.LaunchResult) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			err := a.probeAgent(probeCtx, result.Spec)
			switch {
			case err == nil:
				statuses[i].Status = AgentReady
			case errors.Is(err, context.DeadlineExceeded):
				statuses[i].Status = AgentError
				statuses[i].Detail = T("initialize probe timed out after 5s")
				a.appendAgentLog(result.ID, []byte("[probe] timeout after 5s\n"))
			default:
				statuses[i].Status = AgentNotACP
				statuses[i].Detail = truncate(err.Error(), 600)
				a.appendAgentLog(result.ID, []byte("[probe] "+err.Error()+"\n"))
			}
		}(i, result)
	}
	wg.Wait()

	a.Post(func() {
		if a.closed.Load() {
			return
		}
		selected := a.preferredAgentID
		if selected == "" && a.AgentIndex >= 0 && a.AgentIndex < len(a.Agents) {
			selected = a.Agents[a.AgentIndex].ID
		}
		a.Resolving = false
		a.Env = env
		a.AgentStatuses = statuses
		a.Agents = nil
		a.ResolveError = ""
		var details []string
		for i, result := range results {
			if statuses[i].Status == AgentReady {
				a.Agents = append(a.Agents, result.Spec)
			} else {
				details = append(details, Tf("%s: %s (%s)", result.Name, statuses[i].Status, statuses[i].Detail))
			}
		}
		a.AgentIndex = 0
		for i, spec := range a.Agents {
			if spec.ID == selected {
				a.AgentIndex = i
				break
			}
		}
		if len(a.Agents) == 0 {
			a.ResolveError = strings.Join(details, "\n")
			if a.ResolveError == "" {
				a.ResolveError = T("No builtin ACP agent is available.")
			}
		}
		// Drafts created before discovery finished can now pick the default
		// builtin agent.
		for _, chat := range a.chatsSnapshot() {
			if chat.Session == nil && chat.Agent.ID == "" && len(a.Agents) > 0 {
				chat.Agent = a.Agents[a.AgentIndex]
				a.restoreSelection(chat)
			}
		}
		// Second pass: read each ready agent's config options and modes so the
		// composer can offer provider, model, thinking and mode without a
		// connect.
		a.probeAgentConfigs()
		// Import every ready agent's saved sessions in the background. The
		// sidebar draws from the archive, so a workspace added later in this
		// run still shows history from agents that were never connected.
		for _, spec := range a.Agents {
			a.syncSavedSessionsOnce(spec.ID)
		}
	})

	// The update check is advisory and runs after the statuses are published,
	// so an offline or slow registry never delays startup or changes a status.
	a.checkAgentUpdates(ctx, results)
}

// updateCheckTimeout bounds the whole update lookup. Individual HTTP requests
// have their own shorter timeout, and the lookups run concurrently.
const updateCheckTimeout = 8 * time.Second

// checkAgentUpdates asks each launchable builtin's version source for its
// latest version and adds a notice to its status row. It only compares
// versions: nothing is downloaded, installed or run. npm failures stay silent;
// a failed agent-owned manifest is shown because that source is undocumented.
func (a *App) checkAgentUpdates(ctx context.Context, results []agent.LaunchResult) {
	if a.checkUpdates == nil || a.closed.Load() {
		return
	}
	targets := make([]updatecheck.Target, 0, len(results))
	// manifestIDs are the agents whose latest version comes from their own
	// undocumented plain-text endpoint. Unlike npm failures, a failure there
	// is shown in the sidebar so a changed manifest does not look like "no
	// update" (see agy.md).
	manifestIDs := make(map[string]bool, 1)
	for _, result := range results {
		if result.Err != nil || result.ID == "" {
			continue
		}
		pkg := result.UpdatePackage()
		manifest := strings.TrimSpace(result.LatestVersionURL)
		if pkg == "" && manifest == "" {
			continue
		}
		current := strings.TrimSpace(result.Spec.Version)
		if current == "" {
			continue
		}
		targets = append(targets, updatecheck.Target{
			ID:               result.ID,
			Package:          pkg,
			LatestVersionURL: manifest,
			Current:          current,
		})
		if manifest != "" {
			manifestIDs[result.ID] = true
		}
	}
	if len(targets) == 0 {
		return
	}

	checkCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	found := a.checkUpdates(checkCtx, targets)
	if len(found) == 0 {
		return
	}
	a.Post(func() {
		if a.closed.Load() {
			return
		}
		for i := range a.AgentStatuses {
			status := &a.AgentStatuses[i]
			result, ok := found[status.ID]
			if !ok || status.Status == AgentProbing || status.Status == AgentMissing {
				continue
			}
			// A retry can replace the status while the lookup is in flight;
			// only apply an answer for the same installed version.
			if strings.TrimSpace(status.Version) != strings.TrimSpace(result.Current) {
				continue
			}
			if result.Err != nil {
				if manifestIDs[status.ID] {
					status.UpdateError = result.Err.Error()
				}
				continue
			}
			status.UpdateError = ""
			if updatecheck.CompareVersions(status.Version, result.Latest) < 0 {
				status.LatestVersion = strings.TrimSpace(result.Latest)
			}
		}
	})
}

// probeAgentConfigs starts one throwaway session per ready agent to cache its
// config options and modes. The model sweep rides on the same process: models
// already in model-config.json are skipped, so a later startup only pays for
// the new ones. It runs after the status check has already been published, so
// it never delays startup and cannot change an agent's status.
func (a *App) probeAgentConfigs() {
	for _, spec := range a.Agents {
		a.probeAgentConfig(spec, true)
	}
}

const (
	// The probe budget covers session/new plus the model sweep. Each phase
	// has its own, shorter deadline inside session.ProbeConfigModels, so a
	// single slow model cannot consume the whole budget.
	agentConfigProbeTimeout = 30 * time.Second
	// A draft panel re-reads the agent's model list when it opens, but not
	// more often than this; each read spawns an agent + session/new.
	agentConfigRefreshAfter = 30 * time.Second
	// With an empty cache (for example after login was still missing during
	// discovery), retry sooner so the panel can populate without a restart.
	agentConfigRetryAfter = 5 * time.Second
)

// probeAgentConfig refreshes one agent's cached config options and modes in
// the background. ACP has no separate provider-readiness method: the model
// select in session/new is the agent's own list of usable models, so
// re-reading it is how stale or unauthenticated providers disappear. The same
// session/new also carries the session modes, so the mode chip can be drawn
// before the first connect. A failed read keeps the previous cache instead of
// showing an empty panel. All map access is on the UI thread; the goroutine
// only posts its result.
func (a *App) probeAgentConfig(spec agent.LaunchSpec, force bool) {
	if a.closed.Load() || spec.ID == "" || (a.probeConfig == nil && a.probeModels == nil) {
		return
	}
	if a.agentConfigBusy == nil {
		a.agentConfigBusy = make(map[string]bool)
	}
	if a.agentConfigAt == nil {
		a.agentConfigAt = make(map[string]time.Time)
	}
	if a.agentConfigBusy[spec.ID] {
		return
	}
	if !force {
		wait := agentConfigRefreshAfter
		if len(a.AgentConfigs[spec.ID]) == 0 {
			wait = agentConfigRetryAfter
		}
		if at, ok := a.agentConfigAt[spec.ID]; ok && time.Since(at) < wait {
			return
		}
	}
	a.agentConfigBusy[spec.ID] = true
	started := time.Now()
	ctx, cancel := context.WithTimeout(a.lifeCtx, agentConfigProbeTimeout)
	// A connect can publish fresher options while this probe runs; its
	// cacheAgentConfigs call stamps agentConfigAt, and the probe then leaves
	// the newer snapshot alone instead of overwriting it.
	stale := func() bool {
		return a.agentConfigAt[spec.ID].After(started)
	}
	// Missing models are read in the same throwaway session. Each answer is
	// posted as it arrives, so a sweep that runs out of budget still keeps
	// the models it reached and the next startup continues from there.
	probeModel := session.ModelProbe{
		Known: a.knownModels(spec.ID),
		// session/new already carries the model list and the current
		// model's levels; publish that before walking the other models so
		// the draft panel does not stay empty during the sweep.
		Ready: func(info session.Info) {
			options := copyConfigOptions(info.ConfigOptions)
			modes := copyAgentModeState(info.Modes, info.CurrentModeID)
			a.Post(func() {
				if a.closed.Load() || stale() {
					return
				}
				a.AgentConfigs[spec.ID] = options
				a.AgentModes[spec.ID] = modes
				a.rememberModelConfig(spec.ID, "", options)
			})
		},
		Report: func(model string, options []acp.ConfigOption) {
			options = copyConfigOptions(options)
			a.Post(func() {
				if a.closed.Load() {
					return
				}
				a.rememberModelConfig(spec.ID, model, options)
			})
		},
	}
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		info, err := a.readAgentConfig(ctx, spec, probeModel)
		// ProbeConfig ignores a failed session/new; an empty SessionID means
		// the agent did not actually return a session, so keep old options.
		fresh := err == nil && info.SessionID != ""
		options := copyConfigOptions(info.ConfigOptions)
		modes := copyAgentModeState(info.Modes, info.CurrentModeID)
		a.Post(func() {
			delete(a.agentConfigBusy, spec.ID)
			if a.closed.Load() {
				return
			}
			if !fresh {
				// Throttle failed attempts too, so a broken agent is not
				// spawned every time the panel opens.
				a.agentConfigAt[spec.ID] = time.Now()
				return
			}
			if stale() {
				return
			}
			a.agentConfigAt[spec.ID] = time.Now()
			a.AgentConfigs[spec.ID] = options
			a.AgentModes[spec.ID] = modes
			a.rememberModelConfig(spec.ID, "", options)
		})
	}()
}

// readAgentConfig runs the config probe, with the model sweep when the app
// supports it. Tests inject ProbeConfig without ProbeModels; that keeps their
// single fake probe authoritative and avoids spawning a real agent.
func (a *App) readAgentConfig(ctx context.Context, spec agent.LaunchSpec, probeModel session.ModelProbe) (session.Info, error) {
	if a.probeModels != nil {
		return a.probeModels(ctx, spec, probeModel)
	}
	return a.probeConfig(ctx, spec)
}

// refreshAgentConfig re-reads the provider/model and mode lists behind a
// draft. A connected chat reads its live session instead.
func (a *App) refreshAgentConfig(chat *Chat) {
	if chat == nil || chat.Session != nil || chat.Connecting {
		return
	}
	spec := chat.Agent
	if spec.ID == "" {
		var ok bool
		spec, ok = a.preferredAgent()
		if !ok {
			return
		}
	}
	a.probeAgentConfig(spec, false)
}

// cacheAgentConfigs keeps the draft cache in step with a live session, whose
// configOptions came from a real session/new and therefore already reflect
// the agent's current model availability.
func (a *App) cacheAgentConfigs(agentID string, options []acp.ConfigOption) {
	if agentID == "" || a.closed.Load() {
		return
	}
	if a.AgentConfigs == nil {
		a.AgentConfigs = make(map[string][]acp.ConfigOption)
	}
	if a.agentConfigAt == nil {
		a.agentConfigAt = make(map[string]time.Time)
	}
	a.AgentConfigs[agentID] = copyConfigOptions(options)
	a.agentConfigAt[agentID] = time.Now()
	// The live session just told us the levels for its current model, which
	// is also a cache entry for later drafts and for new-model comparisons.
	a.rememberModelConfig(agentID, "", options)
}

// cacheAgentModes keeps the draft mode cache in step with a live session.
func (a *App) cacheAgentModes(agentID string, modes []acp.Mode, current string) {
	if agentID == "" || a.closed.Load() {
		return
	}
	if a.AgentModes == nil {
		a.AgentModes = make(map[string]AgentModeState)
	}
	a.AgentModes[agentID] = copyAgentModeState(modes, current)
}

func copyAgentModeState(modes []acp.Mode, current string) AgentModeState {
	return AgentModeState{
		Modes:         append([]acp.Mode(nil), modes...),
		CurrentModeID: current,
	}
}

func copyConfigOptions(options []acp.ConfigOption) []acp.ConfigOption {
	if len(options) == 0 {
		return nil
	}
	out := make([]acp.ConfigOption, len(options))
	for i, option := range options {
		out[i] = option
		out[i].Options = append([]acp.ConfigOptionValue(nil), option.Options...)
	}
	return out
}

func (a *App) retryDiscovery() {
	if a.Resolving || a.injectedAgents || a.closed.Load() {
		return
	}
	a.Resolving = true
	a.ResolveError = ""
	a.AgentConfigs = make(map[string][]acp.ConfigOption)
	a.AgentModes = make(map[string]AgentModeState)
	// A refresh may follow an agent upgrade: drop shared processes that no
	// conversation is using, so the next connect starts the new CLI without
	// disconnecting open chats.
	a.closeIdleSharedProcesses()
	for i := range a.AgentStatuses {
		a.AgentStatuses[i].Status = AgentProbing
		a.AgentStatuses[i].Detail = ""
		a.AgentStatuses[i].LatestVersion = ""
	}
	a.startDiscovery()
}

// Connect validates the active chat's workspace and starts initialize plus
// session/new or session/load in a goroutine. Other chats keep running.
func (a *App) Connect() {
	chat := a.activeChat()
	if chat == nil {
		chat = a.ensureChat()
	}
	a.connectChat(chat)
}

// connectChat is Connect for one specific chat, so a background conversation
// can connect without changing the active tab.
func (a *App) connectChat(chat *Chat) {
	if a.closed.Load() || chat == nil {
		return
	}
	if chat.Connecting || chat.Session != nil {
		return
	}
	spec := chat.Agent
	if spec.ID == "" {
		selected, ok := a.preferredAgent()
		if !ok {
			chat.ConnectError = T("No agent selected.")
			chat.clearPendingSession()
			chat.pendingSend = false
			return
		}
		spec = selected
		chat.Agent = selected
	}
	// Use the current catalog entry, not a copy made when the draft was
	// created, so discovery refreshes and test-injected paths apply.
	for _, current := range a.Agents {
		if current.ID == spec.ID {
			spec = current
			chat.Agent = current
			break
		}
	}
	workspace, err := agent.ValidateWorkspace(chat.Workspace)
	if err != nil {
		chat.WorkspaceError = err.Error()
		chat.clearPendingSession()
		chat.pendingSend = false
		return
	}
	chat.Workspace = workspace
	// The pi delegate extension reads the composer's child model from a file
	// this process is started with, so one conversation's pick never reaches
	// another's agent. The copy keeps the catalog's Env slice untouched.
	if entry, ok := a.bindPiSubagentState(chat); ok {
		spec.Env = append(append([]string(nil), spec.Env...), entry)
	}
	chat.WorkspaceError = ""
	chat.ConnectError = ""
	chat.gitWorkspace = ""
	chat.BranchPicker.close()
	chat.Connecting = true
	chat.Busy = "connect"
	chat.Unread = false
	a.ensureWorkspace(workspace)
	a.WorkspaceCollapsed[workspace] = false
	a.persistSettings()

	action := chat.pendingSessionAction
	sessionID := chat.pendingSessionID
	title := chat.pendingSessionTitle
	wake := chat.pendingSessionWake
	// A fork asked for while the chat slept rides the same load: it is
	// re-installed on success and started by finishReplay.
	fork := chat.pendingFork
	pendingConfig := chat.draftConfig()
	pendingMode := chat.draftMode()
	chat.clearPendingSession()
	cfg := session.Config{
		Launch:    spec,
		Workspace: workspace,
		ClientInfo: acp.Implementation{
			Name:    "acp-gui",
			Title:   "ACP GUI",
			Version: a.Version,
		},
		DeferUpdates: true,
	}
	if action == "load" {
		cfg.LoadSessionID = sessionID
	}
	a.logSessionStart(spec, workspace, action, sessionID)

	ctx, gen, cancel := chat.beginConnect()
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()

		cfg.OnUpdate = func(ev session.Event) {
			a.Post(func() {
				if a.connectIsCurrent(chat, gen) {
					a.applyUpdate(chat, ev)
				}
			})
		}
		cfg.OnPermission = func(ctx context.Context, req session.PermissionRequest) (acp.RequestPermissionResult, error) {
			return a.askPermission(chat, ctx, req)
		}
		cfg.OnElicitation = func(ctx context.Context, req session.ElicitationRequest) (acp.ElicitationResult, error) {
			return a.askElicitation(chat, ctx, req)
		}
		cfg.OnStderr = func(chunk string) {
			a.appendAgentLog(spec.ID, []byte(chunk))
		}
		cfg.OnProtocolError = func(err error) {
			a.appendAgentLog(spec.ID, []byte("[protocol] "+err.Error()+"\n"))
		}
		cfg.OnExit = func(exit session.Exit) {
			// The process is already gone and its descendants have been
			// signalled; it no longer needs shutdown tracking.
			a.appendAgentLog(spec.ID, []byte(fmt.Sprintf("[exit] expected=%t err=%v\n\n", exit.Expected, exit.Err)))
			a.untrackSession(exit.Session)
			a.Post(func() {
				a.applyExit(chat, exit)
			})
		}
		var s *session.Session
		if usesSharedProcess(spec) {
			s, err = a.attachSharedSession(ctx, spec, cfg)
		} else {
			s, err = session.Start(ctx, cfg)
		}
		if err != nil {
			a.appendAgentLog(spec.ID, []byte("connect failed: "+err.Error()+"\n"))
			a.Post(func() {
				if a.closed.Load() || !a.connectIsCurrent(chat, gen) {
					return
				}
				chat.Connecting = false
				chat.Busy = ""
				chat.ConnectError = connectError(err, spec)
				chat.pendingSend = false
				a.markAgentAuth(spec.ID, err)
				chat.clearConnect(gen)
			})
			return
		}
		if !a.trackSession(s) {
			return
		}
		if action != "load" || wake {
			// A loaded session keeps the config it was saved with; draft picks
			// belong to new conversations. A sleeping chat is the exception:
			// configuration changed while it slept is re-applied on wake.
			a.applyDraftConfig(ctx, s, spec.ID, pendingConfig)
			a.applyDraftMode(ctx, s, spec.ID, pendingMode)
		}
		a.Post(func() {
			if a.closed.Load() || !a.connectIsCurrent(chat, gen) {
				a.untrackSession(s)
				go func() { _ = s.Close() }()
				return
			}
			select {
			case <-s.Done():
				// The agent exited in the small window between the session
				// handshake returning and this update running.
				chat.Connecting = false
				chat.Busy = ""
				chat.ConnectError = T("The agent exited immediately after creating the session.")
				chat.clearConnect(gen)
				return
			default:
			}
			chat.Session = s
			chat.Info = s.Info()
			a.cacheAgentConfigs(spec.ID, chat.Info.ConfigOptions)
			a.cacheAgentModes(spec.ID, chat.Info.Modes, chat.Info.CurrentModeID)
			chat.PendingConfig = nil
			chat.PendingMode = ""
			a.rememberSelection(chat)
			chat.Connecting = false
			chat.Connected = true
			chat.ConnectError = ""
			chat.Busy = ""
			chat.Unread = false
			pendingSend := chat.pendingSend
			queuedAttachments := append([]Attachment(nil), chat.Attachments...)
			queuedFiles := append([]FileRef(nil), chat.FileRefs...)
			a.resetConversation(chat)
			if pendingSend {
				chat.Attachments = queuedAttachments
				chat.FileRefs = queuedFiles
			}
			chat.pendingSend = pendingSend
			chat.pendingFork = fork
			chat.replaying = action == "load"
			if chat.replaying {
				chat.replayCwd = chat.Workspace
				// Show the last reported context while the agent replays history;
				// a fresh usage_update overrides it. The token total has no replay
				// either, so it comes from the archive as well.
				chat.Usage = a.archivedUsage(chat.Agent.ID, chat.Info.SessionID)
				chat.Tokens = a.archivedTokens(chat.Agent.ID, chat.Info.SessionID)
			}
			if title != "" {
				chat.Title = title
			}
			a.rememberArchivedSession(chat)
			if name := a.archivedShowName(chat.Agent.ID, chat.Info.SessionID); name != "" {
				chat.Title = name
			}
			a.markAgentReady(spec.ID)
			chat.clearConnect(gen)

			// Flush history and available_commands_update buffered during
			// initialize/session setup after the UI state is installed.
			s.Activate()
			a.syncSavedSessionsOnce(spec.ID)
			if chat.replaying {
				a.Post(func() { a.finishReplay(chat) })
			}
			if pendingSend {
				if chat.replaying {
					// The prompt must not interleave with the replayed history;
					// finishReplay sends it once the transcript is complete.
					chat.pendingSend = true
				} else {
					chat.pendingSend = false
					a.sendChat(chat)
				}
			}
		})
	}()
}

func (a *App) connectIsCurrent(chat *Chat, gen int) bool {
	return chat != nil && !chat.Closed && a.chatIndex(chat) >= 0 && chat.connectCurrent(gen) && !a.closed.Load()
}

// applyDraftConfig pushes the choices made in a draft (model, thinking, …)
// onto the freshly created session, before the first prompt is sent, so the
// turn uses what the composer showed. It runs on the connect goroutine.
func (a *App) applyDraftConfig(ctx context.Context, s *session.Session, agentID string, pending map[string]string) {
	if len(pending) == 0 {
		return
	}
	info := s.Info()
	ids := make([]string, 0, len(pending))
	for id := range pending {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		// The model decides which thinking values exist.
		if (ids[i] == "model") != (ids[j] == "model") {
			return ids[i] == "model"
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		value := pending[id]
		option := info.ConfigOption(id)
		if option == nil || option.CurrentValue == value || !configHasChoice(*option, value) {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, err := s.SetConfigOption(callCtx, id, value)
		cancel()
		if err != nil {
			a.appendAgentLog(agentID, []byte("[config] "+id+"="+value+": "+err.Error()+"\n"))
			continue
		}
		info = s.Info()
	}
}

// applyDraftMode pushes a mode picked in a draft onto the freshly created
// session, before the first prompt is sent. A mode the agent no longer
// advertises is skipped, just like a stale draft config choice.
func (a *App) applyDraftMode(ctx context.Context, s *session.Session, agentID, modeID string) {
	if modeID == "" {
		return
	}
	info := s.Info()
	if info.CurrentModeID == modeID {
		return
	}
	found := false
	for _, mode := range info.Modes {
		if mode.ID == modeID {
			found = true
			break
		}
	}
	if !found {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.SetMode(callCtx, modeID); err != nil {
		a.appendAgentLog(agentID, []byte("[mode] "+modeID+": "+err.Error()+"\n"))
	}
}

func (a *App) markAgentAuth(id string, err error) {
	if session.IsAuthRequired(err) {
		a.setAgentStatus(id, AgentNeedsAuth, err.Error())
	} else {
		a.setAgentStatus(id, AgentError, err.Error())
	}
}

func (a *App) markAgentReady(id string) {
	a.setAgentStatus(id, AgentReady, "")
}

func (a *App) setAgentStatus(id, status, detail string) {
	for i := range a.AgentStatuses {
		if a.AgentStatuses[i].ID == id {
			a.AgentStatuses[i].Status = status
			a.AgentStatuses[i].Detail = detail
			return
		}
	}
}

// Disconnect closes the active chat's process and keeps its tab as a fresh
// draft. The header uses it to cancel a connect; a running conversation is
// stopped through the Force stop dialog, which keeps its transcript.
func (a *App) Disconnect() {
	a.disconnectChat(a.activeChat())
}

// disconnectChat closes one chat's process and resets the tab to a fresh
// draft. It backs Cancel while connecting; a running process goes through
// Force stop instead.
func (a *App) disconnectChat(chat *Chat) {
	if chat == nil || chat.Closed {
		return
	}
	chat.cancelConnect()
	chat.Connecting = false
	chat.Busy = ""
	if s := chat.Session; s != nil {
		chat.Session = nil
		chat.Connected = false
		a.closeInBackground(chat, s)
	}
	chat.Connected = false
	if chat.Info.SessionID != "" {
		a.cacheAgentConfigs(chat.Agent.ID, chat.Info.ConfigOptions)
		a.cacheAgentModes(chat.Agent.ID, chat.Info.Modes, chat.Info.CurrentModeID)
	}
	chat.seedDraftConfig()
	chat.seedDraftMode()
	a.rememberSelection(chat)
	chat.Info = session.Info{}
	chat.pendingSend = false
	chat.clearPendingSession()
	a.resetConversation(chat)
	// The tab is now an ordinary draft conversation. A draft sorts by its
	// creation time, so take the current clock instead of keeping the old
	// tab's timestamp: closing a process must put the new draft at the top
	// of its workspace exactly like a freshly created conversation.
	chat.createdAt = time.Now()
}

func (a *App) closeInBackground(chat *Chat, s *session.Session) {
	go func() {
		if err := s.Close(); err != nil {
			a.Post(func() {
				if !a.closed.Load() && chat != nil && !chat.Closed {
					a.addError(chat, err)
				}
			})
		}
		a.untrackSession(s)
	}()
}

// resetConversation clears one chat's transcript and ACP view state.
func (a *App) resetConversation(chat *Chat) {
	if chat == nil {
		return
	}
	a.cancelPermissionsFor(chat)
	chat.turn.finishAssistants()
	chat.Messages = nil
	chat.Subagents = nil
	chat.turn = nil
	chat.deferredTurn = nil
	chat.deferredSettleAt = time.Time{}
	chat.deferredStopReason = ""
	chat.deferredErr = nil
	chat.Streaming = false
	chat.Cancelling = false
	chat.ConfigBusy = ""
	chat.LastStop = ""
	chat.Commands = nil
	chat.Attachments = nil
	chat.FileRefs = nil
	chat.MentionOpen = false
	chat.MentionQuery = ""
	chat.MentionIndex = 0
	chat.Plan = nil
	chat.PlanOpen = false
	chat.AgentsOpen = false
	chat.agentStarts = nil
	chat.Usage = nil
	chat.Tokens = nil
	chat.Title = ""
	chat.Unread = false
	chat.replaying = false
	chat.replayCwd = ""
	chat.replayKey = ""
	chat.ModelOpen = false
	chat.ModeOpen = false
	chat.SubagentOpen = false
	chat.MenuOpen = false
	chat.JumpOpen = false
	chat.QuickMessagesOpen = false
	chat.BranchPicker.close()
	chat.ModelProvider = ""
	a.updateDockBadge()
}

func (a *App) send() bool {
	return a.sendChat(a.activeChat())
}

// sendChat sends one chat's composer directly so a tab switch cannot redirect
// a queued prompt to another conversation.
func (a *App) sendChat(chat *Chat) bool {
	if chat == nil {
		return false
	}
	chat.markActive()
	if !chat.canSend() {
		return false
	}
	text := strings.TrimSpace(chat.Input)
	attachments := append([]Attachment(nil), chat.Attachments...)
	files := fileRefsInText(chat.FileRefs, text)
	if text == "" && len(attachments) == 0 {
		return false
	}
	if chat.Session == nil {
		// The first message connects the draft and is then sent by the
		// successful connect callback. A sleeping conversation resumes its
		// saved ACP session instead of creating a new one.
		if !chat.Connecting {
			if chat.sleeping() {
				chat.pendingSessionID = chat.Info.SessionID
				chat.pendingSessionAction = "load"
				chat.pendingSessionTitle = chat.Title
				chat.pendingSessionWake = true
			}
			chat.pendingSend = true
			a.connectChat(chat)
		}
		if !chat.Connecting {
			chat.pendingSend = false
		}
		return false
	}
	s := chat.Session
	if s == nil {
		return false
	}
	if len(attachments) > 0 && !chat.Info.AgentCapabilities.PromptCapabilities.Image {
		a.addError(chat, attachmentError("This agent does not support image attachments."))
		return false
	}
	chat.Input = ""
	chat.Attachments = nil
	chat.FileRefs = nil
	chat.MentionOpen = false
	chat.ConnectError = ""
	// A deferred Took row belongs above the new prompt, not in the middle of
	// the next turn.
	a.flushDeferredTurn(chat)

	sentAt := time.Now()
	turnStart := len(chat.Messages)
	a.addMessage(chat, &Message{
		ID:          a.nextID(),
		Role:        RoleUser,
		Text:        text,
		SentAt:      sentAt,
		Done:        true,
		Attachments: attachments,
		FileRefs:    files,
	})
	number := chat.userMessageCount()
	a.recordUserTurnSent(chat, number, sentAt)
	// Sending counts as activity: the row moves to the top of its workspace
	// while the turn runs, not only after it finishes.
	a.touchArchivedSession(chat)
	assistant := a.addMessage(chat, &Message{
		ID:   a.nextID(),
		Role: RoleAssistant,
	})
	turn := &turnState{
		assistant:    assistant,
		tools:        make(map[string]*Message),
		number:       number,
		startedAt:    sentAt,
		startMessage: turnStart,
		model:        chatUsageModel(chat),
	}
	chat.turn = turn
	chat.Streaming = true
	chat.Cancelling = false
	chat.LastStop = ""

	blocks := make([]acp.ContentBlock, 0, len(attachments)+1)
	if text != "" {
		blocks = append(blocks, acp.ContentBlock{Type: "text", Text: text})
	}
	for _, attachment := range attachments {
		blocks = append(blocks, acp.ContentBlock{
			Type:     "image",
			MimeType: attachment.MimeType,
			Data:     attachment.Data,
		})
	}
	// @ mentions already sit in the text as @workspace/path. The agent reads
	// those files itself, so no resource or resource_link blocks are sent.

	go func() {
		res, err := s.PromptContent(context.Background(), blocks)
		a.Post(func() {
			a.applyPromptResult(chat, turn, res, err)
		})
	}()
	return true
}

func (a *App) stop() {
	chat := a.activeChat()
	if chat == nil || chat.Session == nil || !chat.Streaming || chat.Cancelling {
		return
	}
	s := chat.Session
	chat.Cancelling = true
	go func() {
		err := s.Cancel()
		a.Post(func() {
			if chat.Session != s {
				return
			}
			if err != nil {
				chat.Cancelling = false
				a.addError(chat, err)
			}
		})
	}()
}

func (a *App) setConfigOption(id, value string) {
	chat := a.activeChat()
	if chat == nil || chat.ConfigBusy != "" || chat.Connecting || chat.Streaming || chat.Busy != "" {
		return
	}
	if chat.Session == nil {
		// Draft: there is no session yet, so remember the choice and let
		// Connect push it after session/new.
		if chat.PendingConfig == nil {
			chat.PendingConfig = make(map[string]string)
		}
		options := a.chatConfigOptions(chat)
		thinkingID := ""
		if model := modelOptionOf(options); model != nil && model.ID == id {
			if thinking := thinkingOptionOf(options); thinking != nil {
				thinkingID = thinking.ID
			}
		}
		chat.PendingConfig[id] = value
		if thinkingID != "" {
			// Thinking levels belong to the selected model. Keep a draft pick
			// only when the new model is known to offer it; an unswept model
			// drops it instead of carrying a level the agent may reject.
			picked := chat.PendingConfig[thinkingID]
			thinking := thinkingOptionOf(a.chatConfigOptions(chat))
			if picked != "" && (thinking == nil || !configHasChoice(*thinking, picked)) {
				delete(chat.PendingConfig, thinkingID)
			}
		}
		a.rememberSelection(chat)
		return
	}
	s := chat.Session
	chat.ConfigBusy = id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		options, err := s.SetConfigOption(ctx, id, value)
		a.Post(func() {
			if chat.Session != s {
				return
			}
			chat.ConfigBusy = ""
			if len(options) > 0 {
				chat.Info.ConfigOptions = options
			}
			chat.Info = s.Info()
			a.cacheAgentConfigs(chat.Agent.ID, chat.Info.ConfigOptions)
			a.rememberSelection(chat)
			if err != nil {
				a.addError(chat, err)
			}
		})
	}()
}

func (a *App) setMode(modeID string) {
	chat := a.activeChat()
	if chat == nil || chat.ConfigBusy != "" || chat.Connecting || chat.Streaming || chat.Busy != "" {
		return
	}
	if chat.Session == nil {
		// Draft: the mode is applied by set_mode right after Connect's
		// session/new, before the first prompt.
		chat.PendingMode = modeID
		a.rememberSelection(chat)
		return
	}
	s := chat.Session
	chat.ConfigBusy = "mode"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := s.SetMode(ctx, modeID)
		a.Post(func() {
			if chat.Session != s {
				return
			}
			chat.ConfigBusy = ""
			chat.Info = s.Info()
			if err == nil {
				chat.Info.CurrentModeID = modeID
			}
			a.cacheAgentModes(chat.Agent.ID, chat.Info.Modes, chat.Info.CurrentModeID)
			if err != nil {
				a.addError(chat, err)
			}
		})
	}()
}

// newSession creates a new ACP session in the active chat's agent process,
// leaving other chats untouched.
func (a *App) newSession() {
	chat := a.activeChat()
	if chat == nil || chat.Session == nil || chat.Busy != "" || chat.Streaming {
		return
	}
	s := chat.Session
	oldID := s.Info().SessionID
	snapshot := chat.snapshot()
	a.resetConversation(chat)
	chat.Busy = "new"
	workspace := chat.Workspace
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		info, err := s.NewSession(ctx, workspace, nil)
		if err == nil && oldID != "" && oldID != info.SessionID {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.CloseSessionID(closeCtx, oldID)
			closeCancel()
		}
		a.Post(func() {
			chat.Busy = ""
			if chat.Session != s {
				return
			}
			if err != nil {
				chat.restore(snapshot)
				a.addError(chat, err)
				return
			}
			chat.Info = info
			if title := cleanSessionTitle(info.Title); title != "" {
				chat.Title = title
			}
			a.cacheAgentConfigs(chat.Agent.ID, info.ConfigOptions)
			a.cacheAgentModes(chat.Agent.ID, info.Modes, info.CurrentModeID)
			a.rememberSelection(chat)
			a.rememberArchivedSession(chat)
		})
	}()
}

func (a *App) closeActiveSession() {
	chat := a.activeChat()
	if chat == nil || chat.Session == nil || chat.Busy != "" || chat.Info.SessionID == "" {
		return
	}
	s := chat.Session
	chat.Busy = "close"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := s.CloseSession(ctx)
		a.Post(func() {
			chat.Busy = ""
			if chat.Session != s {
				return
			}
			if err != nil {
				a.addError(chat, err)
				return
			}
			chat.Info = s.Info()
			a.resetConversation(chat)
		})
	}()
}

// loadHistory opens a saved session in the active chat, replaying history.
func (a *App) loadHistory(sessionID, title, cwd string) {
	chat := a.activeChat()
	if chat == nil || chat.Session == nil || chat.Busy != "" || chat.Streaming {
		return
	}
	s := chat.Session
	if cwd != "" {
		validated, err := agent.ValidateWorkspace(cwd)
		if err != nil {
			a.addError(chat, err)
			return
		}
		cwd = validated
	}
	info := s.Info()
	oldID := info.SessionID
	snapshot := chat.snapshot()
	a.resetConversation(chat)
	chat.Info.SessionID = sessionID
	chat.Usage = a.archivedUsage(chat.Agent.ID, sessionID)
	chat.Tokens = a.archivedTokens(chat.Agent.ID, sessionID)
	if title != "" {
		chat.Title = title
	}
	chat.replaying = true
	chat.replayCwd = cwd
	if chat.replayCwd == "" {
		chat.replayCwd = chat.Workspace
	}
	chat.Busy = "load"

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		newInfo, err := s.LoadSessionAt(ctx, sessionID, cwd)
		if err == nil && oldID != "" && oldID != sessionID {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.CloseSessionID(closeCtx, oldID)
			closeCancel()
		}
		a.Post(func() {
			chat.Busy = ""
			if chat.Session != s {
				return
			}
			if err != nil {
				chat.restore(snapshot)
				a.addError(chat, err)
				return
			}
			chat.Info = newInfo
			a.cacheAgentConfigs(chat.Agent.ID, newInfo.ConfigOptions)
			a.cacheAgentModes(chat.Agent.ID, newInfo.Modes, newInfo.CurrentModeID)
			if cwd != "" {
				workspace := a.workspacePath(cwd)
				chat.Workspace = workspace
				a.Workspace = workspace
				a.ensureWorkspace(workspace)
				a.WorkspaceCollapsed[workspace] = false
			}
			if loadedTitle := cleanSessionTitle(newInfo.Title); loadedTitle != "" {
				chat.Title = loadedTitle
			} else if title != "" {
				chat.Title = title
			}
			a.rememberArchivedSession(chat)
			if name := a.archivedShowName(chat.Agent.ID, chat.Info.SessionID); name != "" {
				chat.Title = name
			}
			if chat.replaying {
				a.finishReplay(chat)
			}
		})
	}()
}

func (a *App) finishReplay(chat *Chat) {
	if chat == nil || !chat.replaying {
		return
	}
	runtimes := a.applyReplayTimes(chat)
	a.applyReplayDurations(chat, runtimes)
	for _, message := range chat.Messages {
		message.Done = true
	}
	for _, sub := range chat.Subagents {
		// Replay is history: a child cannot still be running, and a tool
		// whose completion was never persisted must not stay pending.
		if sub != nil && !subagentStateTerminal(sub.State) {
			sub.State = "completed"
			a.refreshSubagent(chat, sub)
		}
		a.finishSubagentMessages(sub)
	}
	chat.turn = nil
	chat.replaying = false
	chat.replayCwd = ""
	chat.replayKey = ""
	// A fork asked for while the chat slept waits for the replay: the switch
	// needs a live process, and the cut needs the rebuilt transcript.
	if fork := chat.pendingFork; fork != nil {
		chat.pendingFork = nil
		a.resumeFork(chat, fork)
	}
	// A prompt typed while the chat was asleep wakes it: finishReplay sends
	// it now, after session/load has replayed the old transcript.
	if chat.pendingSend && chat.Session != nil {
		chat.pendingSend = false
		a.sendChat(chat)
	}
}

func (a *App) applyUpdate(chat *Chat, ev session.Event) {
	if chat == nil || chat.Closed || chat.Session != ev.Session {
		return
	}
	if chat.Info.SessionID == "" && chat.Busy == "" {
		return
	}
	chat.markActive()
	if chat != a.activeChat() {
		chat.Unread = true
		a.updateDockBadge()
	}
	// A subagent_update is delivered on its parent session's envelope. The
	// payload names the child session that subsequent updates use.
	if ev.Subagent != nil {
		a.applySubagentUpdate(chat, ev)
		return
	}
	if ev.Kind == session.UpdateSessionMessage {
		a.applySessionMessage(chat, ev)
		return
	}
	if ev.Status != nil {
		a.applyPiStatus(chat, ev.Status)
	}
	// OpenCode multiplexes a child session's tool calls onto the parent
	// envelope and identifies the child only in _meta. Route them into that
	// child's transcript instead of letting a child tool close the parent's
	// streaming assistant row. A child envelope with its own session id keeps
	// using the path below.
	if ev.ChildSession != nil && (ev.SessionID == "" || chat.Info.SessionID == "" ||
		ev.SessionID == chat.Info.SessionID) {
		if parent := ev.ChildSession.ParentID; parent != "" && chat.Info.SessionID != "" &&
			parent != chat.Info.SessionID {
			return
		}
		parentID := ev.ChildSession.ParentID
		if parentID == "" {
			parentID = chat.Info.SessionID
		}
		sub := chat.subagent(ev.ChildSession.ID)
		if sub == nil && (chat.Streaming || chat.replaying || ev.ChildSession.Live) {
			sub = a.ensureSubagent(chat, ev.ChildSession.ID, parentID)
		}
		if sub == nil {
			return
		}
		if ev.ChildSession.Live {
			sub.Live = true
			markSubagentListed(chat, sub)
			if sub.spawnTurn == nil {
				sub.spawnTurn = chat.turn
			}
		}
		if sub.Title == "" && ev.ChildSession.Title != "" {
			sub.Title = ev.ChildSession.Title
		}
		if sub.State == "" || sub.State == "starting" {
			sub.State = "running"
		}
		a.refreshSubagent(chat, sub)
		a.applySubagentEvent(chat, ev)
		return
	}
	// Root-session events keep the existing path. Child-session events share
	// the ACP connection but need their own streaming and tool-call state.
	// Anything else is a late update from a session this chat no longer owns.
	if ev.SessionID != "" && chat.Info.SessionID != "" && ev.SessionID != chat.Info.SessionID {
		live := ev.ChildSession != nil && ev.ChildSession.Live
		sub := chat.subagent(ev.SessionID)
		if sub == nil && (chat.Streaming || chat.replaying || live) {
			// The standard protocol announces a child before its first update,
			// but accepting a child-first stream keeps replay, the private
			// child channel and future adapters from losing the first chunk.
			parentID := chat.Info.SessionID
			if ev.ChildSession != nil && ev.ChildSession.ParentID != "" {
				parentID = ev.ChildSession.ParentID
			}
			sub = a.ensureSubagent(chat, ev.SessionID, parentID)
		}
		if sub != nil {
			if live {
				sub.Live = true
				markSubagentListed(chat, sub)
				if sub.spawnTurn == nil {
					sub.spawnTurn = chat.turn
				}
				if sub.State == "" || sub.State == "starting" {
					sub.State = "running"
					a.refreshSubagent(chat, sub)
				}
			}
			a.applySubagentEvent(chat, ev)
		}
		return
	}
	switch ev.Kind {
	case session.UpdateMessageChunk, session.UpdateUserChunk, session.UpdateThoughtChunk,
		session.UpdateToolCall, session.UpdateToolCallDone:
		a.noteDeferredParentActivity(chat)
	}
	if ev.Kind == session.UpdateMessageChunk {
		if ev.StartupInfo {
			// pi-acp's prelude (pi version, extensions, skills, ...) is not
			// part of the model's answer. The status bar already shows what
			// matters; never append it to the assistant message.
			return
		}
		if ev.Notice != nil {
			a.addNotice(chat, ev.Text, ev.Notice)
			return
		}
	}
	switch ev.Kind {
	case session.UpdateCommands:
		chat.Commands = append([]acp.AvailableCommand(nil), ev.Commands...)
		return
	case session.UpdateConfigOption:
		if len(ev.ConfigOptions) > 0 {
			// The session may have dropped a legacy thinking block from
			// modes at the same time; take its normalized view.
			info := ev.Session.Info()
			chat.Info.ConfigOptions = info.ConfigOptions
			chat.Info.Modes = info.Modes
			chat.Info.CurrentModeID = info.CurrentModeID
			a.cacheAgentConfigs(chat.Agent.ID, chat.Info.ConfigOptions)
			a.cacheAgentModes(chat.Agent.ID, chat.Info.Modes, chat.Info.CurrentModeID)
			a.rememberSelection(chat)
		}
		chat.ConfigBusy = ""
		return
	case session.UpdateCurrentMode:
		if ev.CurrentModeID != "" {
			info := ev.Session.Info()
			chat.Info.Modes = info.Modes
			chat.Info.CurrentModeID = info.CurrentModeID
			a.cacheAgentModes(chat.Agent.ID, chat.Info.Modes, chat.Info.CurrentModeID)
			a.rememberSelection(chat)
		}
		chat.ConfigBusy = ""
		return
	case session.UpdateSessionInfo:
		if ev.Rekey != nil {
			a.applySessionRekey(chat, *ev.Rekey)
		}
		if title := cleanSessionTitle(ev.Title); title != "" {
			chat.Info.Title = title
			a.setArchivedTitle(chat, title)
			if name := a.archivedShowName(chat.Agent.ID, chat.Info.SessionID); name != "" {
				chat.Title = name
			} else {
				chat.Title = title
			}
		}
		return
	case session.UpdateUsage:
		chat.Usage = ev.Usage
		if tokens, ok := ev.Usage.SessionTokens(); ok {
			// The agent reported the whole session, not this turn. Replace the
			// local sum and mark the turn so its prompt usage is not added too.
			chat.Tokens = tokens
			if chat.turn != nil {
				chat.turn.tokensAuthoritative = true
			}
		}
		a.setArchivedUsage(chat)
		return
	case session.UpdatePlan:
		hadPlan, hadAgents := splitPlan(chat.Plan)
		hadAnyAgents := len(hadAgents) > 0 || len(chat.listedSubagentEntries()) > 0
		chat.Plan = append([]session.PlanEntry(nil), ev.Plan...)
		// Book the finished workers before the stamps are cleared: the start
		// time of a row is the fallback date for a child whose parent turn has
		// no local send time, and trackAgentStarts forgets it for any row that
		// left in_progress.
		a.recordSubagentUsages(chat)
		// Stamp the rows that just started so their clocks can count up; a
		// plan update carries no start time of its own.
		trackAgentStarts(chat, time.Now())
		plan, agents := splitPlan(chat.Plan)
		if len(plan) == 0 {
			chat.PlanOpen = false
		} else if len(hadPlan) == 0 {
			chat.PlanOpen = true
		}
		hasAnyAgents := len(agents) > 0 || len(chat.listedSubagentEntries()) > 0
		if !hasAnyAgents {
			chat.AgentsOpen = false
		} else if !hadAnyAgents {
			chat.AgentsOpen = true
		}
		return
	}

	if ev.Kind == session.UpdateMessageChunk || ev.Kind == session.UpdateUserChunk || ev.Kind == session.UpdateThoughtChunk {
		hasImages := hasImageContent(ev.Content)
		if ev.Text == "" && !hasImages {
			// An empty user chunk still marks a persisted turn, so a new replay
			// key must create its row instead of being dropped.
			newUserMessage := chat.replaying && ev.Kind == session.UpdateUserChunk &&
				ev.Replay != nil && ev.Replay.Key != "" && ev.Replay.Key != chat.replayKey
			if !newUserMessage {
				return
			}
		}
		if chat.replaying {
			role := RoleAssistant
			if ev.Kind == session.UpdateUserChunk {
				role = RoleUser
			}
			newRow := false
			if ev.Replay != nil && ev.Replay.Key != "" && ev.Replay.Key != chat.replayKey {
				// An empty assistant message (a failed turn) produces no chunk
				// between two user prompts. The persisted-message key keeps
				// those prompts from merging into one row.
				newRow = true
				chat.replayKey = ev.Replay.Key
			}
			msg := a.replayMessage(chat, role, newRow)
			if role == RoleUser && msg.SentAt.IsZero() && ev.Replay != nil && !ev.Replay.Timestamp.IsZero() {
				msg.SentAt = ev.Replay.Timestamp
			}
			if role == RoleUser && ev.EntryID != "" {
				// pi's own id for this prompt: the fork action names a turn by it
				// instead of counting rows.
				msg.EntryID = ev.EntryID
			}
			if ev.Kind == session.UpdateThoughtChunk {
				msg.Thought += ev.Text
			} else {
				msg.Text += ev.Text
				a.addMessageImages(chat, msg, ev.Content)
			}
			return
		}
	}

	var turn *turnState
	switch ev.Kind {
	case session.UpdateMessageChunk:
		turn = a.ensureTurn(chat)
		message := a.assistantChunk(chat, turn, ev.MessageID)
		message.Done = !chat.Streaming
		message.Text += ev.Text
		a.addMessageImages(chat, message, ev.Content)
	case session.UpdateUserChunk:
		msg := a.replayMessage(chat, RoleUser, false)
		msg.Text += ev.Text
		a.addMessageImages(chat, msg, ev.Content)
	case session.UpdateThoughtChunk:
		turn = a.ensureTurn(chat)
		message := a.assistantChunk(chat, turn, ev.MessageID)
		message.Thought += ev.Text
	case session.UpdateToolCall, session.UpdateToolCallDone:
		turn = a.ensureTurn(chat)
		if ev.ToolCall == nil {
			return
		}
		call := *ev.ToolCall
		msg := turn.tools[call.ToolCallID]
		if call.ToolCallID == "" {
			msg = nil
		}
		created := false
		if msg == nil {
			created = true
			msg = &Message{
				ID:         a.nextID(),
				Role:       RoleTool,
				Done:       true,
				ToolCallID: call.ToolCallID,
			}
			turn.tools[call.ToolCallID] = msg
			a.addMessage(chat, msg)
		}
		applyToolPresentation(msg, call)
		if msg.ToolQuestionAnswer == nil && len(msg.ToolQuestions) > 0 && call.ToolCallID != "" {
			// session/load replays ask_question's rawInput questions but not
			// the user's answer; restore it from the local archive.
			msg.ToolQuestionAnswer = a.archivedAskQuestionReply(chat.Agent.ID, chat.Info.SessionID, call.ToolCallID)
		}
		if msg.Title == "" {
			msg.Title = T("Tool call")
		}
		if call.Status != "" {
			msg.Status = call.Status
		}
		a.trackOpenCodeSubagentToolCall(chat, msg, call)
		// Text that follows a new tool call belongs to a new assistant row,
		// after the tool card, not back above it.
		if created {
			if turn.assistant != nil {
				turn.assistant.Done = true
			}
			turn.assistant = nil
		}
	}
}

// addNotice inserts adapter status text (retry, compaction, queue, failures,
// ...) as a centered system row. Every notice keeps its own row in arrival
// order; the UI folds them later instead of overwriting the previous line.
// The current assistant row is closed so continuation text after the notice
// starts a new row instead of appending above it.
func (a *App) addNotice(chat *Chat, text string, notice *session.Notice) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	kind, level := notice.Kind, notice.Level
	if level == "" {
		level = "info"
	}
	a.closeAssistantForNotice(chat)
	a.addMessage(chat, &Message{
		ID:          a.nextID(),
		Role:        RoleSystem,
		Text:        text,
		Done:        true,
		NoticeKind:  kind,
		NoticeLevel: level,
	})
}

// closeAssistantForNotice ends the current assistant row. An eager empty row
// (created when the prompt was sent) is removed instead of leaving a blank
// bubble above the status text.
func (a *App) closeAssistantForNotice(chat *Chat) {
	if chat.turn == nil || chat.turn.assistant == nil {
		return
	}
	message := chat.turn.assistant
	chat.turn.assistant = nil
	if message.Text != "" || message.Thought != "" || len(message.Attachments) > 0 {
		message.Done = true
		return
	}
	for i, candidate := range chat.Messages {
		if candidate == message {
			chat.Messages = append(chat.Messages[:i], chat.Messages[i+1:]...)
			return
		}
	}
}

// ensureSubagent creates the persistent transcript state for one child
// session. The announcement normally arrives first; a child update can also
// arrive first, so the lazy fallback keeps the stream usable.
func (a *App) ensureSubagent(chat *Chat, sessionID, parentID string) *Subagent {
	sessionID = strings.TrimSpace(sessionID)
	if chat == nil || sessionID == "" {
		return nil
	}
	if chat.Subagents == nil {
		chat.Subagents = make(map[string]*Subagent)
	}
	if sub := chat.Subagents[sessionID]; sub != nil {
		if parentID != "" && parentID != sessionID {
			sub.ParentID = parentID
		}
		return sub
	}
	trayOnly := chat.Agent.ID == agent.OpenCodeID
	hadAgents := trayOnly && len(chat.agentEntries()) > 0
	sub := &Subagent{
		ID:        sessionID,
		ParentID:  parentID,
		State:     "starting",
		spawnTurn: chat.turn,
		order:     len(chat.Subagents),
	}
	if turn := chat.userMessageCount(); turn > 0 {
		sub.ParentTurn = int64(turn)
	}
	if !chat.replaying {
		sub.StartedAt = time.Now()
	}
	if trayOnly {
		// OpenCode children belong to the Agents tray and are represented in
		// the conversation flow by the parent's native `subagent` tool call.
		// They get no RoleSubagent card in the message list.
		sub.Listed = true
		sub.TrayOnly = true
		applySubagentConfigOptions(sub, chat.Info.ConfigOptions)
		chat.Subagents[sessionID] = sub
		if !hadAgents {
			chat.AgentsOpen = true
		}
		return sub
	}
	sub.Card = &Message{
		ID:         a.nextID(),
		Role:       RoleSubagent,
		Title:      "Subagent · " + subagentName(sub),
		Text:       sub.Description,
		Status:     "starting",
		SubagentID: sub.ID,
		DetailOpen: false,
		Done:       true,
	}
	chat.Subagents[sessionID] = sub
	a.addMessage(chat, sub.Card)
	return sub
}

func (a *App) applySubagentUpdate(chat *Chat, ev session.Event) {
	update := ev.Subagent
	if update == nil || update.SessionID == "" {
		return
	}
	sub := a.ensureSubagent(chat, update.SessionID, ev.SessionID)
	if sub == nil {
		return
	}
	wasTerminal := subagentStateTerminal(sub.State)
	if update.Live {
		sub.Live = true
		markSubagentListed(chat, sub)
		if sub.spawnTurn == nil {
			sub.spawnTurn = chat.turn
		}
	}
	if update.Title != nil {
		sub.Title = strings.TrimSpace(*update.Title)
	}
	if update.Description != nil {
		sub.Description = strings.TrimSpace(*update.Description)
	}
	if update.StateKnown {
		sub.State = update.State
		sub.StopReason = update.StopReason
	}
	if update.Live && update.StateKnown {
		a.noteSubagentRun(chat, sub, wasTerminal)
	}
	if update.CWDKnown {
		sub.CWD = update.CWD
	}
	if update.CancelKnown {
		sub.CanCancel = update.CanCancel
	}
	if update.Error != "" {
		sub.Error = update.Error
	}
	if chat.Agent.ID == agent.OpenCodeID && sub.Listed && !subagentStateTerminal(sub.State) {
		sub.usageLoaded = false
	}
	a.refreshSubagent(chat, sub)
	if subagentStateTerminal(sub.State) {
		a.finishSubagentMessages(sub)
		a.armDeferredSettle(chat)
		a.fetchOpenCodeSubagentUsage(chat, sub)
	}
}

func (a *App) applySubagentEvent(chat *Chat, ev session.Event) {
	sub := chat.subagent(ev.SessionID)
	if sub == nil && ev.ChildSession != nil {
		sub = chat.subagent(ev.ChildSession.ID)
	}
	if sub == nil {
		return
	}
	switch ev.Kind {
	case session.UpdateSessionInfo:
		if title := strings.TrimSpace(ev.Title); title != "" {
			sub.Title = title
			a.refreshSubagent(chat, sub)
		}
	case session.UpdateMessageChunk:
		if ev.StartupInfo {
			return
		}
		if ev.Notice != nil {
			// Child notices are informational. Prefix the label rather than
			// closing the root assistant row with a global notice.
			text := strings.TrimSpace(ev.Text)
			if text != "" {
				a.addMessage(chat, &Message{
					ID:           a.nextID(),
					Role:         RoleSystem,
					Text:         subagentName(sub) + ": " + text,
					Done:         true,
					NoticeKind:   ev.Notice.Kind,
					NoticeLevel:  ev.Notice.Level,
					SubagentID:   sub.ID,
					SubagentName: subagentName(sub),
				})
			}
			return
		}
		message := a.subagentChunkAssistant(chat, sub, ev.MessageID)
		message.Text += ev.Text
		a.addMessageImages(chat, message, ev.Content)
	case session.UpdateUserChunk:
		message := a.subagentInbound(chat, sub)
		message.Text += ev.Text
		a.addMessageImages(chat, message, ev.Content)
	case session.UpdateThoughtChunk:
		message := a.subagentChunkAssistant(chat, sub, ev.MessageID)
		message.Thought += ev.Text
	case session.UpdateToolCall, session.UpdateToolCallDone:
		a.applySubagentToolCall(chat, sub, ev.ToolCall)
	}
}

// applySessionMessage renders the recipient view of an inter-session message.
// codex-acp emits the same task for both parent and child envelopes; only the
// recipient envelope is needed, and it avoids duplicating the task row.
func (a *App) applySessionMessage(chat *Chat, ev session.Event) {
	message := ev.SessionMessage
	if chat == nil || message == nil || message.RecipientSessionID == "" ||
		ev.SessionID != message.RecipientSessionID ||
		(ev.Text == "" && !hasImageContent(ev.Content)) {
		return
	}
	rootID := chat.Info.SessionID
	if message.RecipientSessionID == rootID {
		senderID := message.SenderSessionID
		if senderID == "" || senderID == rootID {
			return
		}
		sub := chat.subagent(senderID)
		if sub == nil && (chat.Streaming || chat.replaying) {
			sub = a.ensureSubagent(chat, senderID, rootID)
		}
		a.closeAssistantForNotice(chat)
		row := &Message{
			ID:           a.nextID(),
			Role:         RoleInbound,
			Text:         ev.Text,
			Done:         true,
			SubagentID:   senderID,
			SubagentName: subagentName(sub),
		}
		a.addMessage(chat, row)
		a.addMessageImages(chat, row, ev.Content)
		a.noteDeferredParentActivity(chat)
		return
	}

	sub := chat.subagent(message.RecipientSessionID)
	if sub == nil && (chat.Streaming || chat.replaying) {
		sub = a.ensureSubagent(chat, message.RecipientSessionID, rootID)
	}
	if sub != nil {
		a.addSubagentSessionMessage(chat, sub, ev.Text, ev.Content)
	}
}

func (a *App) addSubagentSessionMessage(chat *Chat, sub *Subagent, text string, content []acp.ContentBlock) {
	if sub == nil {
		return
	}
	if sub.incoming != nil {
		sub.incoming.Done = true
		sub.incoming = nil
	}
	turn := a.ensureSubagentTurn(sub)
	if turn.assistant != nil {
		turn.assistant.Done = true
		turn.assistant = nil
	}
	row := &Message{
		ID:           a.nextID(),
		Role:         RoleInbound,
		Text:         text,
		Done:         true,
		SubagentID:   sub.ID,
		SubagentName: subagentName(sub),
	}
	a.addMessage(chat, row)
	a.addMessageImages(chat, row, content)
}

func (a *App) refreshSubagent(chat *Chat, sub *Subagent) {
	if sub == nil {
		return
	}
	if chat != nil && !chat.replaying {
		terminal := subagentStateTerminal(sub.State)
		if sub.StartedAt.IsZero() && !terminal {
			sub.StartedAt = time.Now()
		}
		if !sub.StartedAt.IsZero() {
			if terminal {
				if sub.EndedAt.IsZero() {
					sub.EndedAt = time.Now()
				}
				delete(chat.agentStarts, sub.ID)
			} else {
				if chat.agentStarts == nil {
					chat.agentStarts = make(map[string]time.Time)
				}
				if _, ok := chat.agentStarts[sub.ID]; !ok {
					chat.agentStarts[sub.ID] = sub.StartedAt
				}
			}
		}
	}
	name := subagentName(sub)
	if sub.Card != nil {
		sub.Card.Title = "Subagent · " + name
		sub.Card.Status = subagentStatus(sub)
		sub.Card.Text = sub.Description
		parts := make([]string, 0, 1)
		if sub.CWD != "" {
			parts = append(parts, Tf("Workspace: %s", sub.CWD))
		}
		sub.Card.Detail = strings.Join(parts, "\n")
	}
	if chat == nil {
		return
	}
	for _, message := range chat.Messages {
		if message != nil && message != sub.Card && message.SubagentID == sub.ID {
			message.SubagentName = name
		}
	}
}

func subagentName(sub *Subagent) string {
	if sub == nil {
		return T("Agent")
	}
	if title := strings.TrimSpace(sub.Title); title != "" {
		return title
	}
	id := strings.TrimSpace(sub.ID)
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	if id == "" {
		return T("Agent")
	}
	return Tf("Agent %s", id)
}

func subagentStatus(sub *Subagent) string {
	if sub == nil {
		return "starting"
	}
	state := strings.ToLower(strings.TrimSpace(sub.State))
	switch state {
	case "running", "in_progress":
		return "in_progress"
	case "requires_action", "waiting":
		return "pending"
	case "idle":
		return "idle"
	case "completed", "complete":
		return "completed"
	case "cancelled", "canceled":
		return "cancelled"
	case "failed", "error":
		return "failed"
	case "disconnected":
		return "disconnected"
	case "unknown":
		return "unknown"
	default:
		if state == "" {
			return "starting"
		}
		return state
	}
}

func subagentStatusLabel(status string) string {
	normalized := strings.TrimSpace(status)
	switch strings.ToLower(normalized) {
	case "", "starting":
		return T("Starting")
	case "in_progress", "running":
		return T("Running")
	case "pending", "requires_action", "waiting":
		return T("Waiting")
	case "idle", "completed", "complete":
		return T("Completed")
	case "cancelled", "canceled":
		return T("Cancelled")
	case "failed", "error":
		return T("Failed")
	case "disconnected":
		return T("Disconnected")
	case "unknown":
		return T("Unknown")
	default:
		return strings.ToUpper(normalized[:1]) + normalized[1:]
	}
}

func subagentStateTerminal(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "idle", "completed", "complete", "cancelled", "canceled", "interrupted", "failed", "error", "disconnected", "unknown":
		return true
	default:
		return false
	}
}

func (a *App) ensureSubagentTurn(sub *Subagent) *turnState {
	if sub.turn == nil {
		sub.turn = &turnState{tools: make(map[string]*Message)}
	}
	return sub.turn
}

func (a *App) subagentAssistant(chat *Chat, sub *Subagent) *Message {
	if sub == nil {
		return &Message{}
	}
	a.closeSubagentIncoming(sub)
	turn := a.ensureSubagentTurn(sub)
	if turn.assistant == nil || turn.assistant.Done {
		turn.assistant = a.newSubagentAssistant(chat, sub)
	}
	return turn.assistant
}

func (a *App) newSubagentAssistant(chat *Chat, sub *Subagent) *Message {
	return a.addMessage(chat, &Message{
		ID:           a.nextID(),
		Role:         RoleAssistant,
		SubagentID:   sub.ID,
		SubagentName: subagentName(sub),
	})
}

// subagentChunkAssistant is the child-session counterpart of assistantChunk.
// Child updates usually omit messageId, so the fallback keeps the existing
// one-row streaming behavior.
func (a *App) subagentChunkAssistant(chat *Chat, sub *Subagent, messageID string) *Message {
	if sub == nil {
		return &Message{}
	}
	key := chunkMessageKey(messageID)
	if key == "" {
		return a.subagentAssistant(chat, sub)
	}
	a.closeSubagentIncoming(sub)
	turn := a.ensureSubagentTurn(sub)
	if turn.assistants == nil {
		turn.assistants = make(map[string]*Message)
	}
	if message := turn.assistants[key]; message != nil {
		return message
	}
	message := a.newSubagentAssistant(chat, sub)
	turn.assistants[key] = message
	turn.assistant = message
	return message
}

func (a *App) closeSubagentIncoming(sub *Subagent) {
	if sub != nil && sub.incoming != nil {
		sub.incoming.Done = true
		sub.incoming = nil
	}
}

func (a *App) subagentInbound(chat *Chat, sub *Subagent) *Message {
	if sub == nil {
		return &Message{}
	}
	turn := a.ensureSubagentTurn(sub)
	if turn.assistant != nil {
		turn.assistant.Done = true
		turn.assistant = nil
	}
	if sub.incoming == nil || sub.incoming.Done {
		sub.incoming = &Message{
			ID:           a.nextID(),
			Role:         RoleInbound,
			SubagentID:   sub.ID,
			SubagentName: subagentName(sub),
		}
		a.addMessage(chat, sub.incoming)
	}
	return sub.incoming
}

func (a *App) applySubagentToolCall(chat *Chat, sub *Subagent, call *session.ToolCall) {
	if sub == nil || call == nil {
		return
	}
	if sub.incoming != nil {
		sub.incoming.Done = true
		sub.incoming = nil
	}
	turn := a.ensureSubagentTurn(sub)
	msg := turn.tools[call.ToolCallID]
	if call.ToolCallID == "" {
		msg = nil
	}
	created := false
	if msg == nil {
		created = true
		msg = &Message{
			ID:           a.nextID(),
			Role:         RoleTool,
			Done:         true,
			ToolCallID:   call.ToolCallID,
			SubagentID:   sub.ID,
			SubagentName: subagentName(sub),
		}
		turn.tools[call.ToolCallID] = msg
		a.addMessage(chat, msg)
	}
	applyToolPresentation(msg, *call)
	if msg.Title == "" {
		msg.Title = T("Tool call")
	}
	if call.Status != "" {
		msg.Status = call.Status
	}
	if created && turn.assistant != nil {
		turn.assistant.Done = true
		turn.assistant = nil
	}
}

func (a *App) finishSubagentMessages(sub *Subagent) {
	if sub == nil {
		return
	}
	if sub.incoming != nil {
		sub.incoming.Done = true
		sub.incoming = nil
	}
	if sub.turn != nil {
		sub.turn.finishAssistants()
		// A terminal child cannot leave a tool waiting forever. Agents on the
		// private child channel normally send the final tool_call_update, but
		// the fallback path (and an interrupted agent) can lose it.
		if subagentStateTerminal(sub.State) {
			status := subagentToolStatus(sub.State)
			for _, message := range sub.turn.tools {
				settleToolStatus(message, status)
			}
		}
		sub.turn.assistant = nil
	}
}

// subagentToolStatus is the tool status a child's terminal state implies.
func subagentToolStatus(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "failed", "error":
		return "failed"
	case "cancelled", "canceled", "interrupted", "disconnected", "unknown":
		return "cancelled"
	default:
		return "completed"
	}
}

// settleToolStatus closes a tool card that is still pending or running when
// its owner (a child session) has already finished.
func settleToolStatus(message *Message, status string) {
	if message == nil || status == "" || toolStatusTerminal(message.Status) {
		return
	}
	message.Status = status
	if message.ToolEnd.IsZero() {
		message.ToolEnd = time.Now()
	}
}

func (a *App) finishSubagents(chat *Chat, stopReason string) {
	if chat == nil {
		return
	}
	normalEnd := stopReason == "" || strings.EqualFold(strings.TrimSpace(stopReason), "end_turn")
	for _, sub := range chat.Subagents {
		// A live child outlives the parent prompt: OpenCode keeps background
		// subagents running and reports their own terminal status later.
		if sub.Live && !subagentStateTerminal(sub.State) && normalEnd {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(sub.State), "idle") || !subagentStateTerminal(sub.State) {
			switch stopReason {
			case "cancelled":
				sub.State = "cancelled"
			case "refusal", "error":
				sub.State = "failed"
			default:
				sub.State = "completed"
			}
			sub.StopReason = stopReason
			a.refreshSubagent(chat, sub)
		}
		a.finishSubagentMessages(sub)
	}
}

// noteSubagentRun binds an active child run to the parent turn that launched
// it. OpenCode reuses a child session for follow-ups, turning a previously
// finished child back into a running one inside a new parent turn. The old
// spawnTurn would make that turn's prompt result look finished while the
// follow-up child is still running and write the Took row before the parent
// reacts. A terminal child that starts again also restarts its row clock and
// clears the previous run's result fields.
func (a *App) noteSubagentRun(chat *Chat, sub *Subagent, wasTerminal bool) {
	if chat == nil || sub == nil || chat.replaying || subagentStateTerminal(sub.State) {
		return
	}
	if chat.turn != nil {
		sub.spawnTurn = chat.turn
	}
	if wasTerminal {
		sub.EndedAt = time.Time{}
		sub.Error = ""
		sub.StopReason = ""
		sub.StartedAt = time.Now()
	}
	if chat.Agent.ID == agent.OpenCodeID && sub.Listed {
		sub.usageLoaded = false
	}
}

// hasLiveSubagents reports whether any child on the private channel is still
// running, whichever turn spawned it.
func (c *Chat) hasLiveSubagents() bool {
	return c.hasLiveSubagentsFor(nil)
}

// hasLiveSubagentsFor reports whether a live child belongs to turn. A nil turn
// matches every child.
func (c *Chat) hasLiveSubagentsFor(turn *turnState) bool {
	if c == nil {
		return false
	}
	for _, sub := range c.Subagents {
		if sub == nil || !sub.Live || subagentStateTerminal(sub.State) {
			continue
		}
		if turn == nil || sub.spawnTurn == turn {
			return true
		}
	}
	return false
}

// The runtime of a turn whose parent prompt already returned stays open until
// the parent's auto-resumed reaction goes quiet. OpenCode does not mark the
// start or end of that server-initiated turn (anomalyco/opencode#63855), so
// two windows are the only observable boundary:
var (
	// deferredReactionGrace is how long the parent may take to start its
	// reaction after the last live child reports. A parent that never resumes
	// still closes the turn after this window instead of leaving the timer on.
	deferredReactionGrace = 5 * time.Second
	// deferredReactionIdle is how quiet the parent's reaction must be before
	// the runtime is frozen. Each root-session update restarts it, so a long
	// summary or another round of tools keeps the Took row pending.
	deferredReactionIdle = 2 * time.Second
	// deferredSettleCheck is how often the sleeper looks for a due quiet
	// window. It only runs while the app is alive and is cheap when no turn is
	// deferred.
	deferredSettleCheck = 200 * time.Millisecond
)

// armDeferredSettle starts the grace window when the last live child of a
// deferred turn settles. The parent's own reaction then shortens it through
// noteDeferredParentActivity.
func (a *App) armDeferredSettle(chat *Chat) {
	if chat == nil || chat.deferredTurn == nil {
		return
	}
	if chat.hasLiveSubagentsFor(chat.deferredTurn) {
		chat.deferredSettleAt = time.Time{}
		return
	}
	chat.deferredSettleAt = time.Now().Add(deferredReactionGrace)
}

// noteDeferredParentActivity keeps a deferred turn open while its parent
// session produces the reaction that a background child report wakes. The
// first root update after the children settled turns the grace window into the
// shorter quiet window; later updates push that window forward.
func (a *App) noteDeferredParentActivity(chat *Chat) {
	if chat == nil || chat.deferredTurn == nil {
		return
	}
	if chat.hasLiveSubagentsFor(chat.deferredTurn) {
		chat.deferredSettleAt = time.Time{}
		return
	}
	chat.deferredSettleAt = time.Now().Add(deferredReactionIdle)
}

// hasRunningTools reports whether a tool call of this turn is still pending or
// in progress. A resumed parent turn can run a command for a long time without
// other updates, so its quiet window must not close the turn early.
func (t *turnState) hasRunningTools() bool {
	if t == nil {
		return false
	}
	for _, message := range t.tools {
		if message != nil && !toolStatusTerminal(message.Status) {
			return true
		}
	}
	return false
}

// settleDeferredTurns flushes every deferred turn whose quiet window expired.
// A live child or a running root tool keeps the turn open; the next terminal
// update arms a new window.
func (a *App) settleDeferredTurns(now time.Time) {
	deferred := false
	for _, chat := range a.chatsSnapshot() {
		if chat == nil || chat.Closed || chat.deferredTurn == nil {
			continue
		}
		if !chat.deferredSettleAt.IsZero() && !now.Before(chat.deferredSettleAt) {
			if chat.hasLiveSubagentsFor(chat.deferredTurn) || chat.deferredTurn.hasRunningTools() {
				chat.deferredSettleAt = time.Time{}
			} else {
				a.flushDeferredTurn(chat)
			}
		}
		if chat.deferredTurn != nil {
			deferred = true
		}
	}
	a.deferredActive.Store(deferred)
}

// flushDeferredTurn emits the Took row of a turn whose parent prompt already
// returned. The quiet-window sleeper, a new prompt, Force stop or process exit
// calls it, so the row stays above whatever comes next.
func (a *App) flushDeferredTurn(chat *Chat) {
	if chat == nil || chat.deferredTurn == nil {
		return
	}
	turn := chat.deferredTurn
	stopReason, turnErr := chat.deferredStopReason, chat.deferredErr
	chat.deferredTurn = nil
	chat.deferredSettleAt = time.Time{}
	chat.deferredStopReason = ""
	chat.deferredErr = nil
	elapsed := a.finishTurnRuntime(chat, turn)
	turn.finishAssistants()
	turn.summary = a.addTurnSummary(chat, elapsed, turn.tps)
	// Sending a new prompt flushes early; do not announce completion while a
	// child of that turn is still running.
	if !chat.hasLiveSubagentsFor(turn) {
		a.notifyTurnFinished(chat, elapsed, stopReason, turnErr)
	}
}

// chunkMessageKey normalizes a chunk's messageId. OpenCode streams a step's
// thinking as "<messageId>:reasoning:<n>" and its reply text as
// "<messageId>"; both belong to one assistant row.
func chunkMessageKey(messageID string) string {
	key := strings.TrimSpace(messageID)
	if at := strings.Index(key, ":reasoning:"); at > 0 {
		key = key[:at]
	}
	return key
}

// assistantChunk returns the assistant row a content chunk continues. Chunks
// of one messageId stay in the same row even when a tool call or another
// message arrives between them. Agents that omit messageId keep the existing
// single current-row behavior.
func (a *App) assistantChunk(chat *Chat, turn *turnState, messageID string) *Message {
	key := chunkMessageKey(messageID)
	if key == "" {
		if turn.assistant == nil {
			turn.assistant = a.newAssistant(chat)
		}
		return turn.assistant
	}
	if turn.assistants == nil {
		turn.assistants = make(map[string]*Message)
	}
	if message := turn.assistants[key]; message != nil {
		return message
	}
	// The first message may adopt the eager row sendChat created. Later
	// messages always get their own row, even if the eager one is still empty.
	message := turn.assistant
	if len(turn.assistants) > 0 || message == nil || message.Done || message.Text != "" ||
		message.Thought != "" || len(message.Attachments) > 0 {
		message = a.newAssistant(chat)
	}
	turn.assistants[key] = message
	turn.assistant = message
	return message
}

func (a *App) newAssistant(chat *Chat) *Message {
	return a.addMessage(chat, &Message{
		ID:   a.nextID(),
		Role: RoleAssistant,
		Done: !chat.Streaming,
	})
}

// finishAssistants marks every assistant row of the turn done, not only the
// current one.
func (t *turnState) finishAssistants() {
	if t == nil {
		return
	}
	if t.assistant != nil {
		t.assistant.Done = true
	}
	for _, message := range t.assistants {
		if message != nil {
			message.Done = true
		}
	}
}

func (a *App) ensureTurn(chat *Chat) *turnState {
	if chat.turn == nil {
		chat.turn = &turnState{tools: make(map[string]*Message)}
	}
	return chat.turn
}

// replayMessage appends to the current row of role, or starts a new row.
// forceNew starts a row even when the previous row has the same role; replay
// uses it when the agent reports a new persisted message.
func (a *App) replayMessage(chat *Chat, role MessageRole, forceNew bool) *Message {
	if n := len(chat.Messages); n > 0 {
		last := chat.Messages[n-1]
		if !forceNew && last.Role == role && !last.Done {
			return last
		}
		last.Done = true
	}
	message := &Message{ID: a.nextID(), Role: role}
	a.addMessage(chat, message)
	return message
}

// turnHasOutput checks only this turn, not replayed history or adapter notices.
// Thinking, images, tools and child activity all count even without reply text.
func turnHasOutput(chat *Chat, turn *turnState) bool {
	if chat == nil || turn == nil {
		return false
	}
	for i := turn.startMessage; i < len(chat.Messages); i++ {
		message := chat.Messages[i]
		if message == nil {
			continue
		}
		switch message.Role {
		case RoleAssistant:
			if strings.TrimSpace(message.Text) != "" || strings.TrimSpace(message.Thought) != "" || len(message.Attachments) > 0 {
				return true
			}
		case RoleTool, RoleSubagent, RoleError:
			// An existing error already explains the failure; do not duplicate it.
			return true
		case RoleSystem:
			if message.NoticeLevel == "error" {
				return true
			}
		}
	}
	return false
}

func (a *App) applyPromptResult(chat *Chat, turn *turnState, res acp.PromptResult, err error) {
	if chat == nil || chat.Session == nil || chat.turn != turn {
		return
	}
	// pi-acp reports the agent-side id of the user message this prompt added.
	// The row keeps it so a later fork can name this turn without guessing
	// which displayed rows the agent actually recorded.
	if entryID := res.UserEntryID(); entryID != "" && turn.startMessage >= 0 && turn.startMessage < len(chat.Messages) {
		if message := chat.Messages[turn.startMessage]; message != nil && message.Role == RoleUser {
			message.EntryID = entryID
		}
	}
	// Some agents (agy 1.5.24 included) swallow provider failures and return
	// end_turn with no output. Treat that as a local failure for the chat and
	// notifications, without inventing an upstream cause.
	normalEnd := res.StopReason == "" || strings.EqualFold(strings.TrimSpace(res.StopReason), "end_turn")
	if err == nil && normalEnd && !chat.Cancelling && !chat.hasLiveSubagentsFor(turn) && !turnHasOutput(chat, turn) {
		err = errors.New(T("The agent ended the turn without any output. Please retry or check the model and provider settings."))
		a.appendAgentLog(chat.Agent.ID, []byte("[prompt] session="+chat.Info.SessionID+" ended without output\n"))
		// Remove empty eager/whitespace rows so the warning is the visible result.
		for i := len(chat.Messages) - 1; i >= turn.startMessage; i-- {
			if message := chat.Messages[i]; message != nil && message.Role == RoleAssistant {
				chat.Messages = append(chat.Messages[:i], chat.Messages[i+1:]...)
			}
		}
	}
	chat.markActive()
	turn.finishAssistants()
	subagentStop := res.StopReason
	if err != nil && subagentStop == "" {
		subagentStop = "error"
	}
	a.finishSubagents(chat, subagentStop)
	var elapsed time.Duration
	deferred := chat.hasLiveSubagentsFor(turn)
	if deferred {
		// The parent prompt returned but its background child is still
		// working: keep the runtime open so the pill keeps counting and the
		// Took row covers the wait instead of stopping at the parent reply.
		chat.deferredTurn = turn
		chat.deferredSettleAt = time.Time{}
		a.deferredActive.Store(true)
		chat.deferredStopReason = res.StopReason
		chat.deferredErr = err
		if !turn.startedAt.IsZero() {
			elapsed = time.Since(turn.startedAt)
		}
	} else {
		elapsed = a.finishTurnRuntime(chat, turn)
		turn.summary = a.addTurnSummary(chat, elapsed, turn.tps)
	}
	chat.Streaming = false
	chat.Cancelling = false
	// A turn may end while a permission request is still waiting (for
	// example after an agent-side cancel). Do not leave a dead dialog.
	a.cancelPermissionsFor(chat)
	a.refreshGitAfterTurn(chat)
	a.refreshFilesAfterTurn(chat)
	if res.StopReason != "" {
		chat.LastStop = res.StopReason
	}
	// Agents that report session totals in usage_update already include this
	// turn; only sum the prompt report when none arrived during the turn.
	usage, hasUsage := res.Tokens()
	addUsage := hasUsage && !turn.tokensAuthoritative
	if addUsage {
		if chat.Tokens == nil {
			chat.Tokens = &acp.SessionUsage{}
		}
		chat.Tokens.Add(usage)
	}
	a.touchArchivedSession(chat)
	if addUsage {
		a.addArchivedTokens(chat, usage)
	}
	if hasUsage {
		// The usage panel sums these per-turn rows later, so the model the
		// turn ran with is kept beside its numbers. This is the same report
		// the session total above uses: the prompt's usage is this turn only.
		a.recordUserTurnUsage(chat, turn.number, usage, turnModel(chat, turn))
	}
	if err != nil && !errors.Is(err, acp.ErrClosed) {
		a.addError(chat, err)
	}
	a.markChatUnread(chat)
	if !deferred {
		a.notifyTurnFinished(chat, elapsed, res.StopReason, err)
	}
}

// finishTurnRuntime records the runtime of a live turn once and clears its
// start time, so an agent exit after a completed turn cannot record it again.
func (a *App) finishTurnRuntime(chat *Chat, turn *turnState) time.Duration {
	if chat == nil || turn == nil || turn.startedAt.IsZero() {
		return 0
	}
	elapsed := time.Since(turn.startedAt)
	turn.startedAt = time.Time{}
	if elapsed <= 0 {
		return 0
	}
	a.recordUserTurnDuration(chat, turn.number, elapsed)
	if turn.tps > 0 {
		a.recordUserTurnTPS(chat, turn.number, turn.tps)
	}
	return elapsed
}

func (a *App) applyExit(chat *Chat, exit session.Exit) {
	if chat == nil || chat.Closed || chat.Session != exit.Session {
		return
	}
	turn := chat.turn
	elapsed := a.finishTurnRuntime(chat, turn)
	chat.deferredTurn = nil
	chat.deferredSettleAt = time.Time{}
	chat.deferredStopReason = ""
	chat.deferredErr = nil
	a.rememberSelection(chat)
	chat.Session = nil
	chat.Connected = false
	chat.Connecting = false
	chat.Busy = ""
	chat.Streaming = false
	chat.Cancelling = false
	chat.Info = session.Info{}
	chat.replaying = false
	chat.replayKey = ""
	for _, sub := range chat.Subagents {
		if !subagentStateTerminal(sub.State) {
			sub.State = "disconnected"
			a.refreshSubagent(chat, sub)
		}
		a.finishSubagentMessages(sub)
	}
	if turn != nil {
		turn.finishAssistants()
		if summary := a.addTurnSummary(chat, elapsed, turn.tps); summary != nil {
			turn.summary = summary
		}
	}
	chat.turn = nil
	a.cancelPermissionsFor(chat)
	if !exit.Expected {
		msg := T("Agent exited unexpectedly.")
		if exit.Err != nil {
			msg += " " + exit.Err.Error()
		}
		if tail := strings.TrimSpace(exit.Stderr); tail != "" {
			if len(tail) > 2000 {
				tail = tail[len(tail)-2000:]
			}
			msg += "\n" + tail
		}
		a.addError(chat, errors.New(msg))
	}
	a.markChatUnread(chat)
}

func connectError(err error, spec agent.LaunchSpec) string {
	var auth *session.AuthRequiredError
	if errors.As(err, &auth) {
		var b strings.Builder
		b.WriteString(T("Authentication required."))
		for _, method := range auth.Methods {
			b.WriteString("\n• ")
			if method.Name != "" {
				b.WriteString(method.Name)
			} else {
				b.WriteString(method.ID)
			}
			if method.Description != "" {
				b.WriteString(" — ")
				b.WriteString(method.Description)
			}
		}
		if spec.LoginHint != "" {
			b.WriteString(T("\nRun in a terminal, then reconnect:\n"))
			b.WriteString(spec.LoginHint)
		}
		return b.String()
	}
	return err.Error()
}

// truncate shortens text to at most max runes. It cuts on rune boundaries so
// that CJK text stays valid UTF-8; slicing bytes would leave a lone lead byte
// that renders as a replacement glyph.
func truncate(text string, max int) string {
	text = strings.TrimSpace(text)
	if max <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/reed/acp-gui/internal/acp"
)

// Shared is one agent process that hosts several ACP sessions.
//
// It exists for agents that support multiple concurrent sessions in one
// process (OpenCode). StartShared spawns the process and performs initialize
// only; Attach then creates or loads a session and returns a *Session view
// that shares the process but owns its own callbacks, streaming state and
// config. pi-acp (which closes older sessions on every new one) and Command
// Code (single cwd) keep using one process per conversation via Start.
type Shared struct {
	anchor *Session

	mu      sync.Mutex
	views   map[string]*Session
	orphans map[string][]pendingUpdate
	// loading counts in-flight session/load calls per session id. OpenCode
	// replays the whole history before answering session/load, so updates for
	// a loading id must be kept in full instead of the capped orphan buffer.
	loading map[string]int
	closed  bool
}

// pendingUpdate is one notification buffered while its view is still being
// attached. child marks OpenCode's private child-session channel so the
// buffered payload is replayed through the matching parser.
type pendingUpdate struct {
	child  bool
	params json.RawMessage
}

// maxOrphanUpdates bounds updates buffered for a session whose Attach has not
// returned yet. session/new and session/load can deliver commands or history
// before their response reaches the caller.
const maxOrphanUpdates = 256

// StartShared spawns the agent and performs initialize. No session is created;
// call Attach for each conversation. Closing the Shared closes every view.
func StartShared(ctx context.Context, cfg Config) (*Shared, error) {
	// The anchor is a process container, not a conversation: skip session/new
	// and the chat callbacks. Stderr and protocol errors stay process-wide.
	cfg.InitializeOnly = true
	cfg.DeferUpdates = false
	cfg.LoadSessionID = ""
	cfg.OnUpdate = nil
	cfg.OnPermission = nil
	cfg.OnElicitation = nil
	cfg.OnExit = nil
	anchor, err := Start(ctx, cfg)
	if err != nil {
		return nil, err
	}
	sh := &Shared{
		anchor:  anchor,
		views:   make(map[string]*Session),
		orphans: make(map[string][]pendingUpdate),
		loading: make(map[string]int),
	}
	anchor.shared = sh
	return sh, nil
}

// Attach creates a new ACP session (or loads LoadSessionID) in the shared
// process and returns its view. The view implements the same API as a
// standalone Session; its Close detaches the session without killing the
// process.
func (sh *Shared) Attach(ctx context.Context, cfg Config) (*Session, error) {
	if !filepath.IsAbs(cfg.Workspace) {
		return nil, fmt.Errorf("session: workspace must be absolute: %q", cfg.Workspace)
	}
	if cfg.LoadSessionID == "" && strings.TrimSpace(cfg.Workspace) == "" {
		return nil, errors.New("session: workspace is empty")
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = []any{}
	}

	callCtx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	var method string
	var params any
	loadingID := ""
	if cfg.LoadSessionID != "" {
		method = "session/load"
		params = acp.LoadSessionParams{
			SessionID:  cfg.LoadSessionID,
			Cwd:        cfg.Workspace,
			MCPServers: cfg.MCPServers,
		}
		loadingID = cfg.LoadSessionID
		sh.beginLoad(loadingID)
	} else {
		method = "session/new"
		params = acp.NewSessionParams{Cwd: cfg.Workspace, MCPServers: cfg.MCPServers}
	}
	registered := false
	defer func() {
		if loadingID != "" && !registered {
			sh.endLoad(loadingID, true)
		}
	}()
	anchor := sh.anchor
	raw, err := anchor.client.Call(callCtx, method, params)
	if err != nil {
		if len(anchor.Info().AuthMethods) > 0 && isAuthError(err) {
			return nil, &AuthRequiredError{Methods: anchor.Info().AuthMethods, Err: fmt.Errorf("%s: %w", method, err)}
		}
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	var state acp.SessionState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("%s: decode result: %w", method, err)
	}
	sessionID := state.SessionID
	if sessionID == "" {
		sessionID = cfg.LoadSessionID
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("%s: empty sessionId", method)
	}

	base := anchor.Info()
	view := &Session{
		cfg:          cfg,
		client:       anchor.client,
		shared:       sh,
		pid:          anchor.pid,
		stderrBuf:    anchor.stderrBuf,
		done:         make(chan struct{}),
		eventsActive: !cfg.DeferUpdates,
		info: Info{
			ProtocolVersion:   base.ProtocolVersion,
			AgentInfo:         base.AgentInfo,
			AuthMethods:       base.AuthMethods,
			AgentCapabilities: base.AgentCapabilities,
			SessionID:         sessionID,
		},
	}
	applySessionState(&view.info, state)
	if err := sh.register(view); err != nil {
		// The id is already open in another view: the session itself is fine
		// (it is the same ACP session), so leave it alone rather than closing
		// it out from under the view that owns it.
		return nil, err
	}
	registered = true
	if loadingID != "" {
		sh.endLoad(loadingID, false)
	}
	return view, nil
}

// beginLoad marks sessionID as having an in-flight session/load so its
// history replay is buffered without the orphan cap.
func (sh *Shared) beginLoad(sessionID string) {
	if sessionID == "" {
		return
	}
	sh.mu.Lock()
	if sh.loading == nil {
		sh.loading = make(map[string]int)
	}
	sh.loading[sessionID]++
	sh.mu.Unlock()
}

// endLoad clears one in-flight load. When discard is true and no load or view
// remains for the id, buffered replay is dropped.
func (sh *Shared) endLoad(sessionID string, discard bool) {
	if sessionID == "" {
		return
	}
	sh.mu.Lock()
	if sh.loading[sessionID] > 1 {
		sh.loading[sessionID]--
	} else {
		delete(sh.loading, sessionID)
	}
	if discard && sh.loading[sessionID] == 0 && sh.views[sessionID] == nil {
		delete(sh.orphans, sessionID)
	}
	sh.mu.Unlock()
}

// register adds a view under its session id and replays updates that arrived
// while Attach was still waiting for the agent.
func (sh *Shared) register(view *Session) error {
	sessionID := view.currentSessionID()
	sh.mu.Lock()
	if sh.closed {
		sh.mu.Unlock()
		return errors.New("session: agent process already closed")
	}
	if existing := sh.views[sessionID]; existing != nil && existing != view {
		sh.mu.Unlock()
		return fmt.Errorf("session: %s is already open in this agent process", sessionID)
	}
	sh.views[sessionID] = view
	orphans := sh.orphans[sessionID]
	delete(sh.orphans, sessionID)
	sh.mu.Unlock()

	for _, update := range orphans {
		view.replayUpdate(update)
	}
	return nil
}

// replayUpdate delivers one buffered notification through the parser it came
// from.
func (s *Session) replayUpdate(update pendingUpdate) {
	if update.child {
		s.deliverChildUpdate(update.params)
		return
	}
	s.deliver(update.params)
}

// rekey moves a view after session/load or session/new changed its id.
func (sh *Shared) rekey(view *Session, oldID string) {
	newID := view.currentSessionID()
	if oldID == newID || newID == "" {
		return
	}
	sh.mu.Lock()
	if oldID != "" && sh.views[oldID] == view {
		delete(sh.views, oldID)
	}
	sh.views[newID] = view
	orphans := sh.orphans[newID]
	delete(sh.orphans, newID)
	sh.mu.Unlock()

	for _, update := range orphans {
		view.replayUpdate(update)
	}
}

// unregister forgets one session id once it is closed or replaced.
func (sh *Shared) unregister(view *Session, sessionID string) {
	if sessionID == "" {
		return
	}
	sh.mu.Lock()
	if sh.views[sessionID] == view {
		delete(sh.views, sessionID)
	}
	sh.mu.Unlock()
}

// view returns the conversation that owns sessionID.
func (sh *Shared) view(sessionID string) *Session {
	if sessionID == "" {
		return nil
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.views[sessionID]
}

// dispatchNotification routes one session/update to its conversation. Updates
// for a session that is still being attached are buffered so commands and
// history replay are not lost, and updates for unknown ids (sub-agent
// bookkeeping from other clients) are ignored.
func (sh *Shared) dispatchNotification(params json.RawMessage) {
	sh.dispatch(updateSessionID(params), pendingUpdate{params: json.RawMessage(params)})
}

// dispatchChildUpdate routes one OpenCode child-session notification to the
// view that owns its root session. Child updates carry rootSessionId instead
// of the session/update envelope's sessionId.
func (sh *Shared) dispatchChildUpdate(params json.RawMessage) {
	sh.dispatch(childUpdateRootID(params), pendingUpdate{child: true, params: json.RawMessage(params)})
}

func (sh *Shared) dispatch(sessionID string, update pendingUpdate) {
	sh.mu.Lock()
	view := sh.views[sessionID]
	if view == nil {
		if sessionID != "" {
			queue := append(sh.orphans[sessionID], pendingUpdate{
				child:  update.child,
				params: append(json.RawMessage(nil), update.params...),
			})
			if sh.loading[sessionID] == 0 && len(queue) > maxOrphanUpdates {
				queue = queue[len(queue)-maxOrphanUpdates:]
			}
			sh.orphans[sessionID] = queue
		}
		sh.mu.Unlock()
		return
	}
	sh.mu.Unlock()
	view.replayUpdate(update)
}

// childUpdateRootID reads the parent session id of an OpenCode child update.
func childUpdateRootID(params json.RawMessage) string {
	var payload struct {
		RootSessionID string `json:"rootSessionId"`
	}
	if err := json.Unmarshal(params, &payload); err != nil {
		return ""
	}
	return payload.RootSessionID
}

// updateSessionID reads the envelope's sessionId without parsing the update.
func updateSessionID(params json.RawMessage) string {
	var envelope struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &envelope); err != nil {
		return ""
	}
	return envelope.SessionID
}

// detach closes one view's ACP session and forgets it, leaving the process and
// the other conversations running.
func (sh *Shared) detach(view *Session) error {
	sessionID := view.currentSessionID()
	view.closeRequested.Store(true)
	view.finishOnce.Do(func() {
		if sessionID != "" {
			ctx, cancel := context.WithTimeout(context.Background(), sessionCloseGrace)
			_, _ = sh.anchor.client.Call(ctx, "session/close", acp.CloseSessionParams{SessionID: sessionID})
			cancel()
		}
		sh.unregister(view, sessionID)
		view.ready.Store(false)
		close(view.done)
	})
	return nil
}

// onExit is called by the anchor when the process exits. Every view reports
// the exit so its UI disconnects instead of waiting for more updates.
func (sh *Shared) onExit(err error, expected bool) {
	sh.mu.Lock()
	sh.closed = true
	views := make([]*Session, 0, len(sh.views))
	for _, view := range sh.views {
		views = append(views, view)
	}
	sh.views = make(map[string]*Session)
	sh.orphans = make(map[string][]pendingUpdate)
	sh.mu.Unlock()

	stderr := sh.anchor.Stderr()
	for _, view := range views {
		view.closeRequested.Store(true)
		view.ready.Store(false)
		view.finishOnce.Do(func() { close(view.done) })
		if view.cfg.OnExit != nil {
			view.cfg.OnExit(Exit{Session: view, Err: err, Stderr: stderr, Expected: expected})
		}
	}
}

// Close kills the process group and all views. It is idempotent.
func (sh *Shared) Close() error { return sh.anchor.Close() }

// Done is closed once the process has exited and its pipes are cleaned up.
func (sh *Shared) Done() <-chan struct{} { return sh.anchor.Done() }

// PID is the shared process id.
func (sh *Shared) PID() int { return sh.anchor.PID() }

// Info returns the initialize metadata shared by every view.
func (sh *Shared) Info() Info { return sh.anchor.Info() }

// Views is the number of conversations currently attached. Refresh uses it to
// keep a process that still has open chats.
func (sh *Shared) Views() int {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return len(sh.views)
}

// LoadChildTranscript replays one child session on a temporary view of the
// same shared agent process and returns its parsed events. The temporary view
// is closed (session/close) once replay has been collected; the session s
// belongs to is left untouched. Only agents sharing one process support this
// (OpenCode).
func (s *Session) LoadChildTranscript(ctx context.Context, sessionID, cwd string) (Info, []Event, error) {
	if s == nil || s.shared == nil {
		return Info{}, nil, errors.New("session: transcript loading requires a shared process")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return Info{}, nil, errors.New("session/load: empty session id")
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = s.cfg.Workspace
	}
	if !filepath.IsAbs(cwd) {
		return Info{}, nil, fmt.Errorf("session/load: cwd must be absolute: %q", cwd)
	}
	var mu sync.Mutex
	var events []Event
	view, err := s.shared.Attach(ctx, Config{
		Launch:        s.cfg.Launch,
		Workspace:     cwd,
		LoadSessionID: sessionID,
		MCPServers:    s.cfg.MCPServers,
		DeferUpdates:  true,
		OnUpdate: func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		return Info{}, nil, err
	}
	info := view.Info()
	view.Activate()
	_ = view.Close()
	mu.Lock()
	out := append([]Event(nil), events...)
	mu.Unlock()
	return info, out, nil
}

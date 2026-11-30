package ui

import (
	"context"
	"sync"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// sharedProcess is one lazily started agent process that hosts several ACP
// sessions. Only agents whose builtin entry sets SharedProcess use it
// (OpenCode); every other agent keeps one process per conversation.
type sharedProcess struct {
	// mu serializes starting the process and attaching conversations to it.
	// It is per agent, so two chats of the same agent never spawn two
	// processes, while other agents start independently.
	mu sync.Mutex
	sh *session.Shared
}

// sharedAgentProcess returns the shared process for spec, starting it with
// cfg when needed. The returned process is never nil when err is nil.
func (a *App) sharedAgentProcess(ctx context.Context, spec agent.LaunchSpec, cfg session.Config) (*session.Shared, error) {
	a.sharedMu.Lock()
	if a.sharedProcesses == nil {
		a.sharedProcesses = make(map[string]*sharedProcess)
	}
	entry := a.sharedProcesses[spec.ID]
	if entry == nil {
		entry = &sharedProcess{}
		a.sharedProcesses[spec.ID] = entry
	}
	a.sharedMu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.sh != nil {
		select {
		case <-entry.sh.Done():
			// The process exited since the last conversation used it.
			entry.sh = nil
		default:
			return entry.sh, nil
		}
	}

	sh, err := session.StartShared(ctx, cfg)
	if err != nil {
		return nil, err
	}
	entry.sh = sh
	a.watchSharedProcess(spec.ID, entry, sh)
	return sh, nil
}

// watchSharedProcess drops the cached process after it exits and lets the
// event loop notice a dead agent without a live conversation.
func (a *App) watchSharedProcess(agentID string, entry *sharedProcess, sh *session.Shared) {
	go func() {
		<-sh.Done()
		a.sharedMu.Lock()
		if current := a.sharedProcesses[agentID]; current == entry {
			entry.mu.Lock()
			if entry.sh == sh {
				entry.sh = nil
			}
			entry.mu.Unlock()
		}
		a.sharedMu.Unlock()
	}()
}

// closeIdleSharedProcesses closes shared processes with no attached
// conversations, so a Refresh agents picks up a new CLI without disconnecting
// chats that are still open.
func (a *App) closeIdleSharedProcesses() {
	a.sharedMu.Lock()
	entries := make([]*sharedProcess, 0, len(a.sharedProcesses))
	for _, entry := range a.sharedProcesses {
		entries = append(entries, entry)
	}
	a.sharedMu.Unlock()

	for _, entry := range entries {
		entry.mu.Lock()
		sh := entry.sh
		if sh != nil && sh.Views() > 0 {
			entry.mu.Unlock()
			continue
		}
		entry.sh = nil
		entry.mu.Unlock()
		if sh != nil {
			go func() { _ = sh.Close() }()
		}
	}
}

// closeSharedProcesses closes every shared agent process and waits, so
// Shutdown returns after the process groups are gone.
func (a *App) closeSharedProcesses() {
	for _, sh := range a.takeSharedProcesses() {
		_ = sh.Close()
	}
}

// takeSharedProcesses removes and returns every cached shared process.
func (a *App) takeSharedProcesses() []*session.Shared {
	a.sharedMu.Lock()
	entries := make([]*sharedProcess, 0, len(a.sharedProcesses))
	for _, entry := range a.sharedProcesses {
		entries = append(entries, entry)
	}
	a.sharedMu.Unlock()

	out := make([]*session.Shared, 0, len(entries))
	for _, entry := range entries {
		entry.mu.Lock()
		if entry.sh != nil {
			out = append(out, entry.sh)
			entry.sh = nil
		}
		entry.mu.Unlock()
	}
	return out
}

// closeSharedProcess closes one agent's shared process, used by Refresh
// agents so a reinstalled CLI is picked up.
func (a *App) closeSharedProcess(agentID string) {
	a.sharedMu.Lock()
	entry := a.sharedProcesses[agentID]
	a.sharedMu.Unlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	sh := entry.sh
	entry.sh = nil
	entry.mu.Unlock()
	if sh != nil {
		_ = sh.Close()
	}
}

// attachSharedSession creates or loads one conversation's ACP session in the
// shared process. The returned session is a view: its Close detaches only that
// session.
func (a *App) attachSharedSession(ctx context.Context, spec agent.LaunchSpec, cfg session.Config) (*session.Session, error) {
	sh, err := a.sharedAgentProcess(ctx, spec, cfg)
	if err != nil {
		return nil, err
	}
	s, err := sh.Attach(ctx, cfg)
	if err == nil {
		return s, nil
	}
	// A process that died between StartShared and Attach must not be reused;
	// start over once with a fresh process.
	select {
	case <-sh.Done():
		a.closeSharedProcess(spec.ID)
		sh, startErr := a.sharedAgentProcess(ctx, spec, cfg)
		if startErr != nil {
			return nil, err
		}
		return sh.Attach(ctx, cfg)
	default:
		return nil, err
	}
}

// usesSharedProcess reports whether spec's chats share one agent process.
func usesSharedProcess(spec agent.LaunchSpec) bool {
	for _, builtin := range agent.Builtins {
		if builtin.ID == spec.ID {
			return builtin.SharedProcess
		}
	}
	return false
}

package daemon

import (
	"errors"
	"sync"
)

var errExitUnauthorized = errors.New("solnet exit: authorization missing or retired")

// exitPlatform is the isolated OS boundary, not a generic route installer.
// An implementation must keep its guard across process death. The guard
// allows existing private Solnet traffic, and exempts only authenticated
// recovery sockets (never a UID/app, resolver, subnet, or endpoint wildcard).
// Public IPv4, IPv6 and DNS must be blocked unless packets take the selected
// encrypted exit. Unsupported families must remain blocked.
type exitPlatform interface {
	// installExitGuard is atomic: on error it leaves prior routing unchanged.
	installExitGuard() error
	// stageExitCapture configures dual-family capture and DNS under the guard
	// without opening any path for direct public traffic.
	stageExitCapture() error
	// switchExit opens only the authenticated exit; the persistent guard
	// remains the default for all other public paths.
	switchExit() error
	// clearExitCapture blocks egress first, then undoes partial capture, DNS
	// and tunnel changes. It must be idempotent, and never remove the guard.
	clearExitCapture() error
	// removeExitGuard is atomic and is called only on explicit off, after
	// capture cleanup confirms it is safe to restore ordinary routing.
	removeExitGuard() error
}

// exitTransaction serializes mode changes. Admission and packet forwarding
// must independently enforce the live lease; this controller is not a grant.
type exitTransaction struct {
	mu       sync.Mutex
	platform exitPlatform
	guarded  bool
	active   bool
}

// newExitTransaction records the observed guard at startup. The adapter must
// read its durable guard state rather than inferring it from an app toggle.
func newExitTransaction(platform exitPlatform, persistedGuard bool) *exitTransaction {
	return &exitTransaction{platform: platform, guarded: persistedGuard}
}

func (t *exitTransaction) enable(authorized func() bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	allowed := func() bool { return authorized != nil && authorized() }
	if t.active || t.guarded {
		// Discard a prior (possibly partial or stale) capture before changing it.
		if err := t.block(); err != nil {
			return err
		}
	}
	if !allowed() {
		return errExitUnauthorized
	}
	if !t.guarded {
		if err := t.platform.installExitGuard(); err != nil {
			return err
		}
		t.guarded = true
	}
	return t.activate(allowed)
}

// resume attaches a fresh transport behind a guard that never opened.
// Unlike enable it must not tear down the newly prepared device.
func (t *exitTransaction) resume(allowed func() bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.guarded || t.active || allowed == nil || !allowed() {
		return errExitUnauthorized
	}
	return t.activate(allowed)
}

// Called with mu held and guard installed.
func (t *exitTransaction) activate(allowed func() bool) error {
	if err := t.platform.stageExitCapture(); err != nil {
		return errors.Join(err, t.block())
	}
	if !allowed() {
		return errors.Join(errExitUnauthorized, t.block())
	}
	if err := t.platform.switchExit(); err != nil {
		return errors.Join(err, t.block())
	}
	if !allowed() {
		return errors.Join(errExitUnauthorized, t.block())
	}
	t.active = true
	return nil
}

// block is called under mu; a failed cleanup must leave the durable guard
// installed and be surfaced to the caller, never silently restore defaults.
func (t *exitTransaction) block() error {
	t.active = false
	if !t.guarded {
		return nil
	}
	return t.platform.clearExitCapture()
}

func (t *exitTransaction) disconnected() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.block()
}

func (t *exitTransaction) disable() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.block(); err != nil {
		return err
	}
	if t.guarded {
		if err := t.platform.removeExitGuard(); err != nil {
			return err
		}
		t.guarded = false
	}
	return nil
}

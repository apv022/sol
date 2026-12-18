package daemon

import (
	"errors"
	"reflect"
	"testing"
)

type exitMock struct {
	steps       []string
	fail        string
	guard, live bool
}

func (m *exitMock) step(name string) error {
	m.steps = append(m.steps, name)
	if m.fail == name {
		return errors.New("injected " + name)
	}
	return nil
}
func (m *exitMock) installExitGuard() error {
	if err := m.step("guard"); err != nil {
		return err
	}
	m.guard = true
	return nil
}
func (m *exitMock) stageExitCapture() error {
	if !m.guard || m.live {
		panic("stage without a closed guard")
	}
	return m.step("capture")
}
func (m *exitMock) switchExit() error {
	if !m.guard {
		panic("switch without guard")
	}
	m.live = true // Simulate even a partial switch that reports failure.
	return m.step("switch")
}
func (m *exitMock) clearExitCapture() error {
	if !m.guard {
		panic("cleanup without guard")
	}
	m.live = false
	return m.step("block")
}
func (m *exitMock) removeExitGuard() error {
	if m.live {
		panic("removing guard while tunnel live")
	}
	if err := m.step("off"); err != nil {
		return err
	}
	m.guard = false
	return nil
}
func TestExitTransaction(t *testing.T) {
	for _, fail := range []string{"", "guard", "capture", "switch"} {
		t.Run(fail, func(t *testing.T) {
			m := &exitMock{fail: fail}
			tx := newExitTransaction(m, false)
			err := tx.enable(func() bool { return true })
			if (err != nil) != (fail != "") {
				t.Fatal(err)
			}
			if fail == "guard" {
				if m.guard || m.live {
					t.Fatal("failed atomic guard changed routing")
				}
				return
			}
			if !m.guard || m.live != (fail == "") {
				t.Fatalf("unexpected network state: %#v", m)
			}
			if err := tx.disconnected(); err != nil || !m.guard || m.live {
				t.Fatalf("disconnect: %#v, %v", m, err)
			}
			m.fail = "block"
			if err := tx.disable(); err == nil || !m.guard {
				t.Fatal("failed cleanup restored direct routing")
			}
			m.fail = ""
			if err := tx.disable(); err != nil || m.guard || m.live {
				t.Fatalf("off: %#v, %v", m, err)
			}
		})
	}
	m := &exitMock{}
	tx := newExitTransaction(m, false)
	calls := 0
	if err := tx.enable(func() bool { calls++; return calls == 1 }); !errors.Is(err, errExitUnauthorized) {
		t.Fatal(err)
	}
	if want := []string{"guard", "capture", "block"}; !reflect.DeepEqual(m.steps, want) {
		t.Fatalf("got %v want %v", m.steps, want)
	}
	if !m.guard || m.live {
		t.Fatal("revocation during stage exposed egress")
	}
	// A restarted process observes the existing guard and does not remove it.
	restarted := newExitTransaction(m, true)
	if err := restarted.disconnected(); err != nil || !m.guard {
		t.Fatal("restart removed guard", err)
	}
}

func TestExitResume(t *testing.T) {
	m := &exitMock{guard: true, fail: "switch"}
	tx := newExitTransaction(m, true)
	yes := func() bool { return true }
	if tx.resume(yes) == nil || !m.guard || m.live || tx.active {
		t.Fatal("partial switch escaped guard")
	}
	m.fail = ""
	if tx.resume(nil) == nil || !m.guard || m.live {
		t.Fatal("resumed without authorization")
	}
	if tx.resume(yes) != nil || !m.guard || !m.live {
		t.Fatal("guarded recovery failed")
	}
	if tx.disable() != nil || tx.resume(yes) == nil || m.guard || m.live {
		t.Fatal("resumed after Off")
	}
}

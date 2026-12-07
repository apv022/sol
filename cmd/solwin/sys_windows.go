//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// The Windows side, with the standard library's syscall package only. kernel32, user32 and
// advapi32 are KnownDLLs: Windows loads them from System32 whatever folder Sol.exe sits in,
// so a DLL planted next to a downloaded Sol.exe is never loaded instead.

const (
	createNoWindow      = 0x08000000
	errSharingViolation = syscall.Errno(32)
	errFileNotFound     = syscall.Errno(2)

	attachParentProcess = ^uint32(0)

	mbYesNo         = 0x4
	mbIconQuestion  = 0x20
	mbIconInfo      = 0x40
	mbSetForeground = 0x10000
	idYes           = 6

	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001

	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Sol"
	regSZ    = 1

	// PowerShell's own AppUserModelID: toasts under an unregistered id are dropped silently.
	toastAppID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procAttachConsole            = kernel32.NewProc("AttachConsole")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procRegSetValueExW           = advapi32.NewProc("RegSetValueExW")
	procRegCreateKeyExW          = advapi32.NewProc("RegCreateKeyExW")
	procRegDeleteValueW          = advapi32.NewProc("RegDeleteValueW")
)

type winSys struct {
	unattended bool // SOL_UNATTENDED=1 (CI): no dialogs, every question answered No

	jobOnce sync.Once
	job     syscall.Handle

	consoleOnce sync.Once
	console     bool
}

func newSys() sys { return &winSys{unattended: os.Getenv("SOL_UNATTENDED") == "1"} }

// Command hides the process and gives it no console: a console program started by Sol.exe
// (which has none) would otherwise get a new console window.
func (*winSys) Command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return c
}

// Contain puts the process in a job that is killed when Sol.exe's last handle to it closes,
// so ending Sol.exe (Task Manager included) ends the daemon's wsl.exe, and with it the daemon.
func (s *winSys) Contain(c *exec.Cmd) {
	s.jobOnce.Do(func() {
		h, _, _ := procCreateJobObjectW.Call(0, 0)
		if h == 0 {
			return
		}
		var info jobExtendedLimit
		info.Basic.LimitFlags = jobObjectLimitKillOnJobClose
		r, _, _ := procSetInformationJobObject.Call(h, jobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
		if r == 0 {
			syscall.CloseHandle(syscall.Handle(h))
			return
		}
		s.job = syscall.Handle(h)
	})
	if s.job == 0 || c.Process == nil {
		return
	}
	p, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(c.Process.Pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(p)
	procAssignProcessToJobObject.Call(uintptr(s.job), uintptr(p))
}

type jobBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
	ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
}

type jobExtendedLimit struct {
	Basic                 jobBasicLimit
	IO                    ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// Lock opens path with no sharing: a second opener gets a sharing violation until this
// process closes it or ends, so a crashed launcher never leaves a stale lock.
func (*winSys) Lock(path string) (func(), error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, errSharingViolation) {
		return nil, errLocked
	}
	if err != nil {
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { syscall.CloseHandle(h) }) }, nil
}

// Watch reports changes under dir with ReadDirectoryChangesW (the whole tree). The reading
// goroutine lives as long as the process: a blocked synchronous read cannot be cancelled
// portably, and Sol.exe watches only for its whole life.
func (*winSys) Watch(ctx context.Context, dir string) (<-chan string, error) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.FILE_LIST_DIRECTORY,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	const mask = syscall.FILE_NOTIFY_CHANGE_FILE_NAME | syscall.FILE_NOTIFY_CHANGE_DIR_NAME |
		syscall.FILE_NOTIFY_CHANGE_SIZE | syscall.FILE_NOTIFY_CHANGE_LAST_WRITE | syscall.FILE_NOTIFY_CHANGE_CREATION
	out := make(chan string, 256)
	go func() {
		defer syscall.CloseHandle(h)
		defer close(out)
		buf := make([]byte, 64<<10)
		send := func(s string) bool {
			select {
			case out <- s:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for {
			var n uint32
			if err := syscall.ReadDirectoryChanges(h, &buf[0], uint32(len(buf)), true, mask, &n, nil, 0); err != nil {
				return
			}
			if ctx.Err() != nil {
				return
			}
			if n == 0 { // the buffer overflowed: changes were lost
				if !send("") {
					return
				}
				continue
			}
			for off := 0; off+12 <= int(n); {
				next := *(*uint32)(unsafe.Pointer(&buf[off]))
				size := int(*(*uint32)(unsafe.Pointer(&buf[off+8])))
				if off+12+size > int(n) {
					break
				}
				name := utf16.Decode(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[off+12])), size/2))
				if !send(filepath.Join(dir, string(name))) {
					return
				}
				if next == 0 {
					break
				}
				off += int(next)
			}
		}
	}()
	return out, nil
}

func (s *winSys) Message(title, text string, yesNo bool) bool {
	if s.unattended {
		fmt.Fprintf(os.Stderr, "%s: %s\n", title, text)
		return false
	}
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	flags := uintptr(mbIconInfo | mbSetForeground)
	if yesNo {
		flags = mbYesNo | mbIconQuestion | mbSetForeground
	}
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
	return r == idYes
}

// OpenURL starts the default browser. Not through Command: rundll32 passes its own show state
// on, and a hidden rundll32 could start the browser hidden. It is a GUI program, so no console.
func (*winSys) OpenURL(u string) error {
	c := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

const toastScript = `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$n = $t.GetElementsByTagName('text')
$n.Item(0).AppendChild($t.CreateTextNode($env:SOL_N_TITLE)) | Out-Null
$n.Item(1).AppendChild($t.CreateTextNode($env:SOL_N_BODY)) | Out-Null
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:SOL_N_APP).Show([Windows.UI.Notifications.ToastNotification]::new($t))`

// Toast shows a notification through a hidden PowerShell. The text goes in through the
// environment, never into the script.
func (s *winSys) Toast(title, body string) error {
	c := s.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", toastScript)
	c.Env = append(os.Environ(), "SOL_N_TITLE="+title, "SOL_N_BODY="+body, "SOL_N_APP="+toastAppID)
	return c.Run()
}

const shortcutScript = `$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:SOL_LNK); $s.TargetPath = $env:SOL_TARGET; $s.Save()`

func (s *winSys) Shortcut(lnk, target string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	c := s.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", shortcutScript)
	c.Env = append(os.Environ(), "SOL_LNK="+lnk, "SOL_TARGET="+target)
	return c.Run()
}

// Autostart is the HKCU Run value "Sol". The Run key is created when missing (a fresh profile
// may not have it yet).
func (*winSys) Autostart(on *bool, command string) (bool, error) {
	kp, _ := syscall.UTF16PtrFromString(runKey)
	vp, _ := syscall.UTF16PtrFromString(runValue)
	var k syscall.Handle
	if r, _, _ := procRegCreateKeyExW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(kp)), 0, 0, 0,
		uintptr(syscall.KEY_QUERY_VALUE|syscall.KEY_SET_VALUE), 0, uintptr(unsafe.Pointer(&k)), 0); r != 0 {
		return false, fmt.Errorf("opening the Run key: %w", syscall.Errno(r))
	}
	defer syscall.RegCloseKey(k)
	if on != nil {
		if *on {
			data := utf16.Encode([]rune(command + "\x00"))
			if r, _, _ := procRegSetValueExW.Call(uintptr(k), uintptr(unsafe.Pointer(vp)), 0, regSZ,
				uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2)); r != 0 {
				return false, fmt.Errorf("writing the Run value: %w", syscall.Errno(r))
			}
		} else if r, _, _ := procRegDeleteValueW.Call(uintptr(k), uintptr(unsafe.Pointer(vp))); r != 0 && syscall.Errno(r) != errFileNotFound {
			return false, fmt.Errorf("removing the Run value: %w", syscall.Errno(r))
		}
	}
	var typ, n uint32
	err := syscall.RegQueryValueEx(k, vp, nil, &typ, nil, &n)
	if errors.Is(err, errFileNotFound) {
		return false, nil
	}
	return err == nil, err
}

// AttachConsole: output that is already redirected (a pipe, a file: agents and scripts) is
// used as is; otherwise Sol.exe, a GUI program, borrows the console it was started from.
func (s *winSys) AttachConsole() bool {
	s.consoleOnce.Do(func() {
		if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != syscall.InvalidHandle {
			s.console = true
			return
		}
		if r, _, _ := procAttachConsole.Call(uintptr(attachParentProcess)); r == 0 {
			return
		}
		if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			os.Stdout, os.Stderr = f, f
			s.console = true
		}
		if f, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
			os.Stdin = f
		}
	})
	return s.console
}

func (*winSys) LinuxPath(p string) (string, error) { return winToWSL(p) }
func (*winSys) Env(k string) string                { return os.Getenv(k) }

//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The test program also plays the programs it starts: PM_ROLE says which one.
func TestMain(m *testing.M) {
	self, _ := os.Executable()
	switch os.Getenv("PM_ROLE") {
	case "wrapper":
		os.Setenv("PM_ROLE", os.Getenv("PM_CHILD"))
		start(self, append([]string{"claude"}, os.Args[1:]...))
	case "echo":
		line := readLine(os.Stdin)
		fmt.Printf("%s|%s", strings.Join(os.Args[1:], ","), line)
		os.Exit(7)
	case "wait":
		os.WriteFile(os.Getenv("PM_PIDFILE"), []byte(strconv.Itoa(os.Getpid())), 0o644)
		time.Sleep(time.Minute)
	default:
		os.Exit(m.Run())
	}
}

func wrapper(child string, args ...string) *exec.Cmd {
	self, _ := os.Executable()
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), "PM_ROLE=wrapper", "PM_CHILD="+child)
	return cmd
}

func TestInputOutputAndExitCodePassThrough(t *testing.T) {
	cmd := wrapper("echo", "a b", `say "hi"`)
	cmd.Stdin = strings.NewReader("typed\n")
	out, _ := cmd.Output()
	if string(out) != `a b,say "hi"|typed` || cmd.ProcessState.ExitCode() != 7 {
		t.Fatalf("got %q, exit %d", out, cmd.ProcessState.ExitCode())
	}
}

func TestClosingATabEndsClaude(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := wrapper("wait")
	cmd.Env = append(cmd.Env, "PM_PIDFILE="+pidFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	for range 100 {
		data, _ := os.ReadFile(pidFile)
		if pid, _ = strconv.Atoi(string(data)); pid != 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if pid == 0 {
		cmd.Process.Kill()
		t.Fatal("the started program never ran")
	}
	child, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(child)
	cmd.Process.Kill() // what VS Code does
	cmd.Wait()
	if state, _ := syscall.WaitForSingleObject(child, 5000); state != syscall.WAIT_OBJECT_0 {
		t.Fatal("Claude would keep running after its tab closes")
	}
}

func TestSecretsAreSavedAndRead(t *testing.T) {
	account := fmt.Sprintf("selftest/%d", os.Getpid())
	defer advapi32.NewProc("CredDeleteW").Call(uintptr(unsafe.Pointer(secretTarget(account))), genericCredential, 0)
	if got := secretGet(account); got != "" {
		t.Fatalf("expected nothing saved, got %q", got)
	}
	secretSet(account, `to"k\en é`)
	if got := secretGet(account); got != `to"k\en é` {
		t.Fatalf("got %q", got)
	}
}

func TestFoldersMatchWhateverTheCase(t *testing.T) {
	rules := map[string]string{`C:\Code\Acme`: "work", `C:\Code`: "personal"}
	for path, want := range map[string]string{`c:\code\acme\app`: "work", `C:\CODE\acme-old`: "personal", `C:\Code\ACME`: "work"} {
		if got, _ := nearest(path, rules); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}

func TestBlockersAreFoundBeforeTheRealTool(t *testing.T) {
	shims, real := t.TempDir(), t.TempDir()
	for name, content := range shimFiles(`C:\pm.exe`, "railway") {
		os.WriteFile(filepath.Join(shims, name), []byte(content), 0o755)
	}
	os.WriteFile(filepath.Join(real, "railway.exe"), nil, 0o755)
	if got := which("railway", shims+";"+real); !strings.EqualFold(got, filepath.Join(shims, "railway.cmd")) {
		t.Errorf("got %s", got)
	}
	if got := which("railway", real); !strings.EqualFold(got, filepath.Join(real, "railway.exe")) {
		t.Errorf("got %s", got)
	}
}

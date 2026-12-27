package main

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	secretStore = "Windows Credential Manager"
	terminal    = "CONIN$"
)

var advapi32 = syscall.NewLazyDLL("advapi32.dll")

// CREDENTIALW
type credential struct {
	flags, kind     uint32
	target, comment *uint16
	lastWritten     syscall.Filetime
	size            uint32
	blob            *byte
	persist         uint32
	attributeCount  uint32
	attributes      uintptr
	alias, user     *uint16
}

const genericCredential = 1

func secretTarget(account string) *uint16 {
	target, err := syscall.UTF16PtrFromString("use-profile:" + account)
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	return target
}

func secretGet(account string) string {
	var cred *credential
	ok, _, _ := advapi32.NewProc("CredReadW").Call(uintptr(unsafe.Pointer(secretTarget(account))), genericCredential, 0,
		uintptr(unsafe.Pointer(&cred)))
	if ok == 0 {
		return ""
	}
	defer advapi32.NewProc("CredFree").Call(uintptr(unsafe.Pointer(cred)))
	if cred.size == 0 {
		return ""
	}
	return string(unsafe.Slice(cred.blob, cred.size))
}

func secretSet(account, secret string) {
	const localMachine = 2 // stays after signing out of Windows, for this user on this computer only
	blob := []byte(secret)
	user, _ := syscall.UTF16PtrFromString("use-profile")
	cred := credential{kind: genericCredential, target: secretTarget(account), size: uint32(len(blob)), blob: &blob[0],
		persist: localMachine, user: user}
	if ok, _, err := advapi32.NewProc("CredWriteW").Call(uintptr(unsafe.Pointer(&cred)), 0); ok == 0 {
		fail(1, "use-profile: could not save the key in %s: %v", secretStore, err)
	}
}

func (p *profile) claudeCredentials() (data []byte, known bool) { return p.credentialsFile() }

func hideInput(tty *os.File) (restore func(), err error) {
	const echo = 0x4
	handle := syscall.Handle(tty.Fd())
	var mode uint32
	if err := syscall.GetConsoleMode(handle, &mode); err != nil {
		return nil, err
	}
	set := func(mode uint32) error {
		if ok, _, err := kernel32.NewProc("SetConsoleMode").Call(uintptr(handle), uintptr(mode)); ok == 0 {
			return err
		}
		return nil
	}
	return func() { set(mode) }, set(mode &^ echo)
}

// Only `remove --delete` and `logout` need these, and neither is offered on Windows yet.
func secretDelete(string) error { return errors.New("not available on Windows yet") }

func (p *profile) deleteClaudeLogin() error { return errors.New("not available on Windows yet") }

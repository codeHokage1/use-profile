package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	secretStore     = "the Keychain"
	terminal        = "/dev/tty"
	keychainService = "use-profile"
	itemNotFound    = 44   // exit code of `security`
	longestCommand  = 4000 // `security -i` reads 4096 characters, then takes the rest for another command
)

// security is spelled out, so nothing else on PATH can stand in for it. The tests build with their own.
var security = "/usr/bin/security"

func secretGet(account string) string {
	secret, _ := secretLook(account)
	return secret
}

// secretLook tells "there is no such key" (no error) from "the Keychain wouldn't say".
func secretLook(account string) (string, error) {
	out, err := exec.Command(security, "find-generic-password", "-s", keychainService, "-a", account, "-w").Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == itemNotFound {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("could not read a key in %s", secretStore)
	}
	return strings.TrimSpace(string(out)), nil
}

// secretSet deletes the old key first, because changing one in place makes macOS ask for the Keychain password.
// If the new one can't be saved, the old one comes back.
func secretSet(account, secret string) {
	old := secretGet(account)
	err := secretAdd(account, secret)
	if err == nil {
		return
	}
	if old != "" && secretAdd(account, old) == nil {
		fail(1, "use-profile: %v. The key you had is still there.", err)
	}
	fail(1, "use-profile: %v.", err)
}

// secretAdd goes through `security -i` on stdin, so the secret never shows in the process list.
func secretAdd(account, secret string) error {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	command := fmt.Sprintf("add-generic-password -s \"%s\" -a \"%s\" -T /usr/bin/security -w \"%s\"\n", keychainService, quote(account), quote(secret))
	if len(command) > longestCommand {
		return fmt.Errorf("that key is too long to save (%d characters)", len(secret))
	}
	if err := secretDelete(account); err != nil {
		return fmt.Errorf("could not replace the key in %s", secretStore)
	}
	cmd := exec.Command(security, "-i")
	cmd.Stdin = strings.NewReader(command)
	if err := cmd.Run(); err != nil || secretGet(account) != secret {
		secretDelete(account)
		return fmt.Errorf("could not save the key in %s", secretStore)
	}
	return nil
}

func secretDelete(account string) error {
	return keychainDelete("-s", keychainService, "-a", account)
}

func keychainDelete(item ...string) error {
	err := exec.Command(security, append([]string{"delete-generic-password"}, item...)...).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == itemNotFound {
		return nil
	}
	return err
}

// claudeService is the name Claude Code gives this profile's login in the Keychain.
func (p *profile) claudeService() string {
	service := "Claude Code-credentials"
	if !p.isDefaultDir() {
		service += fmt.Sprintf("-%x", sha256.Sum256([]byte(p.ConfigDir)))[:9]
	}
	return service
}

func (p *profile) deleteClaudeLogin() error { return keychainDelete("-s", p.claudeService()) }

// claudeCredentials returns the login Claude Code itself saved for this profile, as JSON.
// known is false when the Keychain could not be read (locked, say), which is not the same as signed out.
func (p *profile) claudeCredentials() (data []byte, known bool) {
	out, err := exec.Command(security, "find-generic-password", "-s", p.claudeService(), "-w").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == itemNotFound {
			return p.credentialsFile() // where Claude puts the login when the Keychain refuses it
		}
		return nil, false
	}
	return out, true
}

func hideInput(tty *os.File) (restore func(), err error) {
	stty := func(mode string) error {
		cmd := exec.Command("/bin/stty", mode)
		cmd.Stdin = tty
		return cmd.Run()
	}
	return func() { stty("echo") }, stty("-echo")
}

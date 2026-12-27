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
	itemNotFound    = 44 // exit code of `security`
)

func secretGet(account string) string {
	out, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-a", account, "-w").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// secretSet goes through `security -i` on stdin, so the secret never shows in the process list.
func secretSet(account, secret string) {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(secret)
	cmd := exec.Command("security", "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s \"%s\" -a \"%s\" -T /usr/bin/security -w \"%s\"\n",
		keychainService, account, quoted))
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(strings.ToLower(string(out)), "error") {
		fail(1, "use-profile: could not save the key in %s", secretStore)
	}
}

func secretDelete(account string) error {
	return keychainDelete("-s", keychainService, "-a", account)
}

func keychainDelete(item ...string) error {
	err := exec.Command("security", append([]string{"delete-generic-password"}, item...)...).Run()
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
	out, err := exec.Command("security", "find-generic-password", "-s", p.claudeService(), "-w").Output()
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
		cmd := exec.Command("stty", mode)
		cmd.Stdin = tty
		return cmd.Run()
	}
	return func() { stty("echo") }, stty("-echo")
}

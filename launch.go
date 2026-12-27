package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

type envChange struct {
	name, value string
	unset       bool
	computers   bool // the account uses the computer's login: a terminal puts back what it had
	keep        bool // and what is there now is already the computer's
}

// keysVar notes which keys use-profile set, as hashes, so it can tell them from the ones the person exports.
const keysVar = "USE_PROFILE_KEYS"

func keyNote(name, value string) string {
	return fmt.Sprintf("%s=%.8x", name, sha256.Sum256([]byte(value)))
}

// setByUs says whether a key in the environment is an account's, not the computer's.
func setByUs(name string) bool {
	value := os.Getenv(name)
	if value == "" || strings.HasPrefix(value, noLogin) {
		return true
	}
	notes, noted := os.LookupEnv(keysVar)
	if !noted {
		return os.Getenv("CLAUDE_PROFILE") != "" // set by version 0.1.0, which left no notes
	}
	return slices.Contains(strings.Fields(notes), keyNote(name, value))
}

// profileEnv lists the env changes a profile needs.
func (cfg *config) profileEnv(name string) []envChange {
	p := cfg.profile(name)
	env := []envChange{
		{name: "CLAUDE_PROFILE", value: name},
		{name: "CLAUDE_CONFIG_DIR", value: p.ConfigDir, unset: p.isDefaultDir()},
	}
	notes := []string{}
	for _, toolName := range cfg.Tools.keys {
		t := cfg.Tools.values[toolName]
		for _, v := range overridesOf(toolName, t) {
			own := !t.usesComputers(name)
			ours := strings.HasPrefix(os.Getenv(v), noLogin)
			if own && v == "GH_TOKEN" {
				if cloud, _ := githubLogins(filepath.Join(p.ConfigDir, "tools", toolName)); !cloud {
					env = append(env, envChange{name: v, value: noLogin + name})
					continue
				}
			}
			env = append(env, envChange{name: v, unset: own || ours, computers: !own, keep: !own && !ours})
		}
		for _, v := range t.Env {
			switch {
			case t.usesComputers(name) && t.Kind == "key":
				ours := setByUs(v)
				env = append(env, envChange{name: v, unset: ours, computers: true, keep: !ours})
			case t.usesComputers(name):
				env = append(env, envChange{name: v, unset: true})
			case t.Kind == "folder":
				dir := filepath.Join(p.ConfigDir, "tools", toolName)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					fail(1, "use-profile: %v", err)
				}
				env = append(env, envChange{name: v, value: dir})
			default:
				secret := or(secretGet(name+"/"+toolName+"/"+v), noLogin+name)
				notes = append(notes, keyNote(v, secret))
				env = append(env, envChange{name: v, value: secret})
			}
		}
	}
	return append(env, envChange{name: keysVar, value: or(strings.Join(notes, " "), "none")})
}

// stashedKeys are the computer's own keys that are in the environment now and may be about to be replaced.
func (cfg *config) stashedKeys() map[string]bool {
	keys := map[string]bool{}
	for toolName, t := range cfg.Tools.values {
		names := overridesOf(toolName, t)
		if t.Kind == "key" {
			names = append(slices.Clone(names), t.Env...)
		}
		for _, v := range names {
			_, set := os.LookupEnv(v)
			ours := strings.HasPrefix(os.Getenv(v), noLogin) || slices.Contains(t.Env, v) && setByUs(v)
			keys[v] = set && !ours
		}
	}
	return keys
}

func applyEnv(env []envChange) {
	for _, c := range env {
		switch {
		case c.keep:
		case c.unset:
			os.Unsetenv(c.name)
		default:
			os.Setenv(c.name, c.value)
		}
	}
	os.Setenv("PATH", withShims(os.Getenv("PATH")))
}

func withShims(path string) string {
	parts := []string{shimsDir}
	for _, dir := range filepath.SplitList(path) {
		if dir != "" && dir != shimsDir {
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func withoutShims(path string) string {
	parts, shims := []string{}, realpath(shimsDir)
	for _, dir := range filepath.SplitList(path) {
		if dir != "" && realpath(dir) != shims {
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

// sharedMcpFile writes the login-free connectors every profile gets, minus any the profile already has.
func (cfg *config) sharedMcpFile(name string) string {
	have := cfg.profile(name).claudeState().McpServers
	extra := map[string]json.RawMessage{}
	for server, conf := range cfg.SharedMcpServers {
		if _, ok := have[server]; !ok {
			extra[server] = conf
		}
	}
	if len(extra) == 0 {
		return ""
	}
	path := filepath.Join(runDir, name+"-shared-mcp.json")
	want := map[string]any{"mcpServers": extra}
	var saved, wanted any
	data, _ := json.Marshal(want)
	json.Unmarshal(data, &wanted)
	if !readJSON(path, &saved) || !reflect.DeepEqual(saved, wanted) {
		writeJSON(path, want)
	}
	return path
}

func runWrapped(cfg *config, argv []string) {
	name, _ := cfg.resolve(here(), argv[1:])
	syncShims(cfg)
	applyEnv(cfg.profileEnv(name))
	if me, err := os.Executable(); err == nil {
		os.Setenv("USE_PROFILE_BIN", me) // how the plugin finds this program
	}
	if strings.HasPrefix(filepath.Base(argv[0]), "claude") {
		if extra := cfg.sharedMcpFile(name); extra != "" {
			// First and as one word: subcommands such as `auth status` refuse it after them, and the option takes several values.
			argv = append([]string{argv[0], "--mcp-config=" + extra}, argv[1:]...)
		}
	}
	program := which(argv[0], os.Getenv("PATH"))
	if program == "" {
		if len(argv) == 1 && !strings.Contains(argv[0], "/") && argv[0] != "claude" {
			cfg.accountName(argv[0]) // a mistyped profile, most likely
		}
		fail(127, "use-profile: cannot run %s: not found", argv[0])
	}
	start(program, argv)
}

// syncShims keeps one small blocker per tool that could borrow a login, so a profile without a login never borrows another's.
func syncShims(cfg *config) {
	me, err := os.Executable()
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	wanted := map[string]bool{}
	for _, name := range cfg.Tools.keys {
		command := blockedCommand(name, cfg.Tools.values[name])
		if command == "" {
			continue
		}
		for file, content := range shimFiles(realpath(me), command) {
			wanted[file] = true
			path := filepath.Join(shimsDir, file)
			if saved, err := os.ReadFile(path); err != nil || string(saved) != content {
				if err := writeFile(path, []byte(content), 0o755); err != nil {
					fail(1, "use-profile: could not save %s: %v", path, err)
				}
			}
		}
	}
	existing, err := os.ReadDir(shimsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fail(1, "use-profile: %v", err)
	}
	for _, f := range existing {
		if !wanted[f.Name()] {
			os.Remove(filepath.Join(shimsDir, f.Name()))
		}
	}
}

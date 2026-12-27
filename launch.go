package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

type envChange struct {
	name, value string
	unset       bool
}

// profileEnv lists the env changes a profile needs.
func (cfg *config) profileEnv(name string) []envChange {
	p := cfg.profile(name)
	env := []envChange{
		{name: "CLAUDE_PROFILE", value: name},
		{name: "CLAUDE_CONFIG_DIR", value: p.ConfigDir, unset: p.isDefaultDir()},
	}
	for _, toolName := range cfg.Tools.keys {
		t := cfg.Tools.values[toolName]
		for _, v := range t.Env {
			switch {
			case t.usesComputers(name):
				env = append(env, envChange{name: v, unset: true})
			case t.Kind == "folder":
				dir := filepath.Join(p.ConfigDir, "tools", toolName)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					fail(1, "use-profile: %v", err)
				}
				env = append(env, envChange{name: v, value: dir})
			default:
				secret := secretGet(name + "/" + toolName + "/" + v)
				env = append(env, envChange{name: v, value: or(secret, noLogin+name)})
			}
		}
	}
	return env
}

func applyEnv(env []envChange) {
	for _, c := range env {
		if c.unset {
			os.Unsetenv(c.name)
		} else {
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
		fail(127, "use-profile: cannot run %s: not found", argv[0])
	}
	start(program, argv)
}

// syncShims keeps one small blocker per key tool, so a profile without a login never borrows another's.
func syncShims(cfg *config) {
	me, err := os.Executable()
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	wanted := map[string]bool{}
	for _, name := range cfg.Tools.keys {
		t := cfg.Tools.values[name]
		if t.Kind != "key" || t.Command == "" {
			continue
		}
		for file, content := range shimFiles(realpath(me), t.Command) {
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

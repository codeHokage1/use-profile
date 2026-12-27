package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const pinVar = "CLAUDE_PROFILE_PIN"

// These names end up in file paths and in lines a terminal runs.
var (
	safeName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	safeVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

var (
	home        = realpath(userHome())
	settings    = or(os.Getenv("USE_PROFILE_HOME"), filepath.Join(home, ".use-profile"))
	configPath  = filepath.Join(settings, "config.json")
	choicesPath = filepath.Join(settings, "choices.json")
	shimsDir    = filepath.Join(settings, "shims")
	runDir      = filepath.Join(settings, "run")
)

type config struct {
	DefaultProfile   string                     `json:"defaultProfile"`
	Profiles         ordered[*profile]          `json:"profiles"`
	Folders          []folderRule               `json:"folders"`
	SharedMcpServers map[string]json.RawMessage `json:"sharedMcpServers"`
	Tools            ordered[*tool]             `json:"tools"`
}

type profile struct {
	Label     string `json:"label"`
	ConfigDir string `json:"configDir"`
	Color     string `json:"color"`
}

type folderRule struct {
	Path    string `json:"path"`
	Profile string `json:"profile"`
}

// claudeState is the part of a profile's .claude.json this program reads.
type claudeState struct {
	OAuthAccount *account                   `json:"oauthAccount"`
	McpServers   map[string]json.RawMessage `json:"mcpServers"`
	ClaudeAiSeen []string                   `json:"claudeAiMcpEverConnected"`
}

type account struct {
	Email string `json:"emailAddress"`
	Org   string `json:"organizationName"`
	OrgID string `json:"organizationUuid"`
}

func (s claudeState) account() account {
	if s.OAuthAccount == nil {
		return account{}
	}
	return *s.OAuthAccount
}

// ordered is a JSON object that keeps its key order: profiles and tools are shown in the order they are written.
type ordered[T any] struct {
	keys   []string
	values map[string]T
}

func (o *ordered[T]) has(key string) bool { _, ok := o.values[key]; return ok }

func (o *ordered[T]) set(key string, v T) {
	if o.values == nil {
		o.values = map[string]T{}
	}
	if !o.has(key) {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

func (o *ordered[T]) drop(key string) {
	delete(o.values, key)
	o.keys = slices.DeleteFunc(o.keys, func(k string) bool { return k == key })
}

// plainJSON leaves & and < readable; json.Marshal would write them as codes.
func plainJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

func (o *ordered[T]) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		value, err := plainJSON(o.values[key])
		if err != nil {
			return nil, err
		}
		b.WriteString(jsonString(key) + ":")
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (o *ordered[T]) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return errors.New("expected an object")
	}
	o.keys, o.values = nil, map[string]T{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%v: %w", key, err)
		}
		o.set(key.(string), v)
	}
	return nil
}

func userHome() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		fail(1, "use-profile: cannot find your home folder: %v", err)
	}
	return dir
}

func here() string {
	dir, err := os.Getwd()
	if err != nil {
		fail(1, "use-profile: cannot read the current folder: %v", err)
	}
	return realpath(dir)
}

// realpath resolves links even when the last parts of the path don't exist yet.
func realpath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs
	}
	return filepath.Join(realpath(parent), filepath.Base(abs))
}

// expand gives real paths on both sides, so a folder reached through a link (/var -> /private/var) still matches.
func expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		path = filepath.Join(home, path[1:])
	}
	return realpath(path)
}

func loadConfig() *config {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		fail(1, "use-profile isn't set up yet (no %s). Run: use-profile install", configPath)
	} else if err != nil {
		fail(1, "use-profile: %v", err)
	}
	cfg := &config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		fail(1, "use-profile: %s is not valid: %v", configPath, err)
	}
	for _, name := range append(slices.Clone(cfg.Profiles.keys), cfg.Tools.keys...) {
		if !safeName.MatchString(name) {
			fail(1, "use-profile: %q in %s can only have letters, digits, dots, dashes and underscores", name, configPath)
		}
	}
	for _, name := range cfg.Profiles.keys {
		p := cfg.Profiles.values[name]
		if p == nil || p.Label == "" || p.ConfigDir == "" {
			fail(1, "use-profile: profile %s in %s needs a label and a configDir", name, configPath)
		}
		p.ConfigDir = expand(p.ConfigDir)
	}
	for _, name := range cfg.Tools.keys {
		if t := cfg.Tools.values[name]; t == nil || len(t.Env) == 0 || (t.Kind != "folder" && t.Kind != "key") {
			fail(1, "use-profile: tool %s in %s needs an env and a kind (folder or key)", name, configPath)
		} else if bad := slices.IndexFunc(append(slices.Clone(t.Env), t.Overrides...), func(v string) bool { return !safeVariable.MatchString(v) }); bad >= 0 || t.Command != "" && !safeName.MatchString(t.Command) {
			fail(1, "use-profile: tool %s in %s has a command or variable name with characters that don't belong there", name, configPath)
		}
	}
	for i := range cfg.Folders {
		cfg.Folders[i].Path = expand(cfg.Folders[i].Path)
	}
	return cfg
}

func (cfg *config) profile(name string) *profile {
	p, ok := cfg.Profiles.values[name]
	if !ok {
		fail(1, "use-profile: %s names a profile that doesn't exist: %q", configPath, name)
	}
	return p
}

// isDefaultDir: ~/.claude is Claude's own default. CLAUDE_CONFIG_DIR stays unset for it, or its login and .claude.json move.
func (p *profile) isDefaultDir() bool { return samePath(p.ConfigDir, filepath.Join(home, ".claude")) }

func (p *profile) claudeState() claudeState {
	path := filepath.Join(p.ConfigDir, ".claude.json")
	if p.isDefaultDir() {
		path = filepath.Join(home, ".claude.json")
	}
	var s claudeState
	readJSON(path, &s)
	return s
}

type claudeLogin struct {
	Claude struct {
		Access  string `json:"accessToken"`
		Refresh string `json:"refreshToken"`
	} `json:"claudeAiOauth"`
	McpOAuth map[string]any `json:"mcpOAuth"`
}

// credentialsFile is Claude's own login file: always used on Windows and Linux, a fallback on Mac.
func (p *profile) credentialsFile() (data []byte, known bool) {
	data, err := os.ReadFile(filepath.Join(p.ConfigDir, ".credentials.json"))
	return data, err == nil || errors.Is(err, fs.ErrNotExist)
}

// login reads what Claude saved for this profile. Signing out empties the tokens but keeps the email in .claude.json,
// so only the tokens say whether it is signed in.
func (p *profile) login() (saved claudeLogin, signedIn bool) {
	data, known := p.claudeCredentials()
	json.Unmarshal(data, &saved)
	return saved, !known || saved.Claude.Access != "" || saved.Claude.Refresh != ""
}

// readJSON fills v and says whether the file held JSON. Missing or half-written files count as empty.
func readJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	} else if err != nil {
		fail(1, "use-profile: %v", err)
	}
	err = json.Unmarshal(data, v)
	var oddField *json.UnmarshalTypeError // one field of another type; the rest is still filled in
	return err == nil || errors.As(err, &oddField)
}

func writeJSON(path string, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	if err == nil {
		err = writeFile(path, b.Bytes(), 0o644)
	}
	if err != nil {
		fail(1, "use-profile: could not save %s: %v", path, err)
	}
}

// writeFile swaps the file in whole, so another tab never reads half of it.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(settings, 0o700); err != nil { // private: it holds copies of .zshrc
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(settings, fmt.Sprintf(".%s.%d", filepath.Base(path), os.Getpid()))
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func readChoices() map[string]string {
	choices := map[string]string{}
	readJSON(choicesPath, &choices)
	if choices == nil {
		choices = map[string]string{}
	}
	return choices
}

func samePath(a, b string) bool { return pathKey(a) == pathKey(b) }

// nearest returns the profile of the longest folder that holds path.
func nearest(path string, folders map[string]string) (string, bool) {
	best, found := "", false
	for folder := range folders {
		sep := string(filepath.Separator)
		if !samePath(path, folder) && !strings.HasPrefix(pathKey(path), pathKey(strings.TrimRight(folder, sep)+sep)) {
			continue
		}
		if !found || len(folder) > len(best) {
			best, found = folder, true
		}
	}
	return folders[best], found
}

// resolve says which profile a new process in path gets, and why.
func (cfg *config) resolve(path string, args []string) (name, why string) {
	if id := resumeID(args); id != "" {
		if org := cfg.sessionOrg(id); org != "" {
			for _, name := range cfg.Profiles.keys {
				if cfg.profile(name).claudeState().account().OrgID == org {
					return name, "reopened session"
				}
			}
			fail(3, "use-profile: session %s belongs to org %s, which no profile is logged in to. "+
				"Log a profile in to that org, then reopen it.", id, org)
		}
	}
	if pin := os.Getenv(pinVar); pin != "" {
		if !cfg.Profiles.has(pin) {
			fail(1, "This terminal is set to %s, which is no longer one of your accounts. Run: use-profile default", pin)
		}
		return pin, "this terminal"
	}
	if choice, ok := nearest(path, readChoices()); ok && cfg.Profiles.has(choice) {
		return choice, "switched"
	}
	rules := map[string]string{}
	for _, r := range cfg.Folders {
		rules[r.Path] = r.Profile
	}
	if name, ok := nearest(path, rules); ok {
		return name, "default"
	}
	return cfg.DefaultProfile, "default"
}

func resumeID(args []string) string {
	for i, a := range args {
		if id, ok := strings.CutPrefix(a, "--resume="); ok {
			return id
		}
		if (a == "--resume" || a == "-r") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args[i+1]
		}
	}
	return ""
}

// sessionOrg reads which org a saved session belongs to, from the first lines of its file.
func (cfg *config) sessionOrg(id string) string {
	for _, name := range cfg.Profiles.keys {
		projects := filepath.Join(cfg.profile(name).ConfigDir, "projects")
		folders, _ := os.ReadDir(projects)
		for _, folder := range folders {
			if org := ownerOf(filepath.Join(projects, folder.Name(), id+".jsonl")); org != "" {
				return org
			}
		}
	}
	return ""
}

func ownerOf(sessionFile string) string {
	f, err := os.Open(sessionFile)
	if err != nil {
		return ""
	}
	defer f.Close()
	lines := bufio.NewReader(f)
	for range 20 {
		line, readErr := lines.ReadBytes('\n')
		var row struct {
			Type string `json:"type"`
			Org  string `json:"organizationUuid"`
		}
		if json.Unmarshal(line, &row) == nil && row.Type == "session-owner" {
			return row.Org
		}
		if readErr != nil {
			break
		}
	}
	return ""
}

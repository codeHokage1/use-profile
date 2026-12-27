package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// noLogin fills a key tool's variable when the profile has no key, so the tool fails instead of using another login.
const noLogin = "use-profile:no-login:"

type tool struct {
	Kind         string     `json:"kind"`
	Env          stringList `json:"env"`
	Accounts     []string   `json:"accounts,omitempty"`     // only these have their own login; the others use the computer's
	MachineOwner string     `json:"machineOwner,omitempty"` // or: every account has its own, and this one uses the computer's
	Overrides    stringList `json:"overrides,omitempty"`    // other variables the tool takes a login from, hidden from accounts with their own
	Command      string     `json:"command,omitempty"`
	Login        []string   `json:"login,omitempty"`
	Check        []string   `json:"check,omitempty"`
}

// usesComputers says whether an account uses the login this computer already has for the tool.
func (t *tool) usesComputers(account string) bool {
	return t.MachineOwner == account || t.Accounts != nil && !slices.Contains(t.Accounts, account)
}

// toolCatalog is what `use-profile login <tool>` can set up without anyone editing the settings.
func toolCatalog() ordered[*tool] {
	c := ordered[*tool]{}
	c.set("github", &tool{Kind: "folder", Env: stringList{"GH_CONFIG_DIR"}, Login: []string{"gh", "auth", "login"}, Check: []string{"gh", "auth", "status", "--active"}})
	c.set("render", &tool{Kind: "folder", Env: stringList{"RENDER_CLI_CONFIG_DIR"}, Login: []string{"render", "login"}, Check: []string{"render", "whoami", "-o", "text"}})
	c.set("gcloud", &tool{Kind: "folder", Env: stringList{"CLOUDSDK_CONFIG"}, Login: []string{"gcloud", "auth", "login"}, Check: []string{"gcloud", "config", "get-value", "account"}})
	c.set("railway", &tool{Kind: "key", Env: stringList{"RAILWAY_API_TOKEN"}, Command: "railway", Login: []string{"railway", "login"}, Check: []string{"railway", "whoami"}})
	c.set("cloudflare", &tool{Kind: "key", Env: stringList{"CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCOUNT_ID"}, Command: "wrangler", Login: []string{"wrangler", "login"}, Check: []string{"wrangler", "whoami"}})
	return c
}

// loginOverrides are the other variables each known tool takes a login from. They would win over an account's own login.
var loginOverrides = map[string]stringList{
	"github":     {"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"},
	"render":     {"RENDER_API_KEY"},
	"gcloud":     {"CLOUDSDK_AUTH_ACCESS_TOKEN", "CLOUDSDK_AUTH_ACCESS_TOKEN_FILE", "CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE"},
	"railway":    {"RAILWAY_TOKEN"},
	"cloudflare": {"CLOUDFLARE_API_KEY", "CLOUDFLARE_EMAIL", "CF_API_KEY", "CF_EMAIL", "CF_API_TOKEN"},
}

// knownAs looks a tool up in the catalog by its name or command too, so one written by hand is covered.
func knownAs(name string, t *tool) string {
	catalog := toolCatalog()
	for _, key := range []string{name, t.Command, strings.Join(t.Login[:min(1, len(t.Login))], "")} {
		if known, found := findTool(&catalog, key); found != nil {
			return known
		}
	}
	return ""
}

func overridesOf(name string, t *tool) stringList {
	if t.Overrides != nil {
		return t.Overrides
	}
	return loginOverrides[knownAs(name, t)]
}

// blockedCommand is the command that must not run for an account without its own login, or "".
// gh is one although its login is a folder: without one there, it takes a Keychain entry that all its folders share.
func blockedCommand(name string, t *tool) string {
	if t.Kind == "folder" && knownAs(name, t) == "github" {
		return "gh"
	}
	if t.Kind == "key" {
		return t.Command
	}
	return ""
}

// githubLogins says which logins gh keeps in this folder: one for github.com or a ghe.com company, one for a company's own server.
// A file that can't be read counts as none, so gh is stopped.
func githubLogins(dir string) (cloud, server bool) {
	data, _ := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	host := ""
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		if line[0] != ' ' && line[0] != '\t' {
			host = strings.Trim(key, `"'`)
		} else if (key == "user" || key == "oauth_token") && strings.Trim(value, ` "'`) != "" {
			if host == "github.com" || strings.HasSuffix(host, ".ghe.com") {
				cloud = true
			} else {
				server = true
			}
		}
	}
	return cloud, server
}

// stringList accepts "X" or ["X", "Y"].
type stringList []string

func (l *stringList) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*l = stringList{one}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(l))
}

func findTool(tools *ordered[*tool], key string) (string, *tool) {
	for _, name := range tools.keys {
		if t := tools.values[name]; key == name || key == t.Command || len(t.Login) > 0 && key == t.Login[0] {
			return name, t
		}
	}
	return "", nil
}

func cmdShim(cfg *config, args []string) {
	if len(args) == 0 {
		fail(1, usage)
	}
	cmd, rest := args[0], args[1:]
	name := os.Getenv("CLAUDE_PROFILE")
	if name == "" {
		name, _ = cfg.resolve(here(), nil)
	}
	if !cfg.Profiles.has(name) { // its logins may still be in this terminal, but no longer who they belong to
		fail(1, "%s: this terminal still uses %s, which was renamed or removed. Open a new terminal.", cmd, name)
	}
	if toolName, t := findTool(&cfg.Tools, cmd); t != nil && !t.usesComputers(name) {
		if len(rest) > 0 && (rest[0] == "login" || rest[0] == "logout") {
			fail(1, "%s %s would change the one %s login this computer shares. For profile %s, run: use-profile login %s",
				cmd, rest[0], cmd, name, toolName)
		}
		server := false
		if knownAs(toolName, t) == "github" && strings.HasPrefix(os.Getenv("GH_TOKEN"), noLogin) {
			var cloud bool
			cloud, server = githubLogins(filepath.Join(cfg.profile(name).ConfigDir, "tools", toolName))
			if cloud || len(rest) > 1 && rest[0] == "auth" && rest[1] == "login" {
				os.Unsetenv("GH_TOKEN") // logging in now, or since this terminal opened
			}
		}
		for _, v := range append(slices.Clone(t.Env), overridesOf(toolName, t)...) {
			if v == "GH_TOKEN" && server {
				continue // gh may run for the company's server: this token only stops github.com
			}
			if strings.HasPrefix(os.Getenv(v), noLogin) {
				fail(1, "%s: no login for profile %s. Run: use-profile login %s", cmd, name, toolName)
			}
		}
	}
	real := which(cmd, withoutShims(os.Getenv("PATH")))
	if real == "" {
		fail(127, "%s: not installed", cmd)
	}
	start(real, append([]string{real}, rest...))
}

// cmdLogin logs a tool in for the current account. A tool nobody has set apart yet gets set apart for this account only.
func cmdLogin(cfg *config, args []string) {
	if len(args) == 1 && strings.EqualFold(args[0], "claude") {
		cfg.loginClaude()
		return
	}
	catalog := toolCatalog()
	if len(args) == 0 {
		names := append([]string{"claude"}, cfg.Tools.keys...)
		for _, name := range catalog.keys {
			if _, have := findTool(&cfg.Tools, catalog.values[name].Login[0]); have == nil {
				names = append(names, name)
			}
		}
		fail(1, "Usage: use-profile login <tool>   tools: %s", strings.Join(names, ", "))
	}
	toolName, t := findTool(&cfg.Tools, args[0])
	if t == nil {
		if toolName, t = findTool(&catalog, args[0]); t != nil {
			if _, have := findTool(&cfg.Tools, t.Login[0]); have != nil {
				toolName, t = findTool(&cfg.Tools, t.Login[0])
			} else {
				t.Accounts = []string{}
				cfg.Tools.set(toolName, t)
			}
		}
	}
	if t == nil {
		fail(1, "use-profile doesn't know %s. You can add it by hand under \"tools\" in %s.", args[0], tilde(configPath))
	}
	name, _ := cfg.resolve(here(), nil)
	label := cfg.profile(name).Label
	joins := t.usesComputers(name) && t.MachineOwner != name && name != cfg.mainProfile()
	if joins {
		t.Accounts = append(t.Accounts, name)
		fmt.Printf("%s gets its own %s login. Your other profiles keep the one they use now.\n", label, toolName)
	}
	own := !t.usesComputers(name)

	if t.Kind == "key" && own {
		fmt.Printf("Saving %s keys for %s in %s. Paste each one (input is hidden).\n", toolName, label, secretStore)
		for _, v := range t.Env {
			secret := askHidden("  " + v + ": ")
			if secret == "" {
				fail(1, "Nothing saved: empty value.")
			}
			secretSet(name+"/"+toolName+"/"+v, secret)
		}
	} else {
		if len(t.Login) == 0 {
			fail(1, "No login command listed for %s.", toolName)
		}
		real := which(t.Login[0], withoutShims(os.Getenv("PATH")))
		if real == "" {
			fail(127, "%s: not installed", t.Login[0])
		}
		if !own {
			fmt.Printf("%s uses this computer's own %s login.\n", label, toolName)
		}
		applyEnv(cfg.profileEnv(name))
		if strings.HasPrefix(os.Getenv("GH_TOKEN"), noLogin) {
			os.Unsetenv("GH_TOKEN") // gh refuses to log in while it is set
		}
		fmt.Printf("Logging %s in for %s...\n", toolName, label)
		cmd := exec.Command(real, t.Login[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fail(1, "Not logged in, so nothing changed: %v", err)
		}
	}
	if joins {
		err := editConfig(func(c *rawConfig) {
			if !c.tools.has(toolName) {
				c.tools.set(toolName, raw(t))
			}
			c.setToolAccounts(toolName, t.Accounts)
		})
		if err != nil {
			fail(1, "use-profile: %v", err)
		}
	}
	fmt.Printf("Saved. New %s tabs and terminals use it.\n", label)
}

// cmdLogout puts an account back on the login this computer already has.
func cmdLogout(cfg *config, args []string) {
	onlyMac()
	if len(args) == 0 {
		fail(1, "Usage: use-profile logout <tool>")
	}
	name, _ := cfg.resolve(here(), nil)
	label := cfg.profile(name).Label
	catalog := toolCatalog()
	toolName, t := findTool(&cfg.Tools, args[0])
	if t == nil {
		if _, known := findTool(&catalog, args[0]); known != nil {
			toolName, t = findTool(&cfg.Tools, known.Login[0])
		}
	}
	if t == nil || t.usesComputers(name) {
		fail(1, "%s has no %s login of its own.", label, args[0])
	}
	if t.Accounts == nil {
		fail(1, "%s was set up by hand for every profile, so change it in %s.", toolName, tilde(configPath))
	}
	err := editConfig(func(c *rawConfig) {
		c.setToolAccounts(toolName, slices.DeleteFunc(slices.Clone(t.Accounts), func(a string) bool { return a == name }))
	})
	if t.Kind == "key" {
		for _, v := range t.Env {
			err = errors.Join(err, secretDelete(name+"/"+toolName+"/"+v))
		}
	} else {
		err = errors.Join(err, os.RemoveAll(filepath.Join(cfg.profile(name).ConfigDir, "tools", toolName)))
	}
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	fmt.Printf("%s uses this computer's own %s login again, in new tabs and terminals.\n", label, toolName)
}

var toolLabels = map[string]string{"gh": "GitHub", "github": "GitHub", "render": "Render", "gcloud": "Google Cloud", "railway": "Railway", "cloudflare": "Cloudflare"}

// loginOwner says whose login a tool uses under an account. The computer's own login is the main account's.
func (cfg *config) loginOwner(t *tool, account string) string {
	if t.usesComputers(account) {
		return or(t.MachineOwner, cfg.mainProfile())
	}
	return account
}

// cmdNotice is for the terminal part: one line when moving from another account to this one changes tool logins, else nothing.
func cmdNotice(cfg *config, args []string) {
	if len(args) == 2 && args[0] == "--says" {
		cfg.saysTerminal(args[1])
		return
	}
	from := cfg.DefaultProfile
	if len(args) > 0 && cfg.Profiles.has(args[0]) {
		from = args[0]
	}
	to, _ := cfg.resolve(here(), nil)
	path := withoutShims(os.Getenv("PATH"))
	changed := ordered[[]string]{} // new owner -> tools
	for _, name := range cfg.Tools.keys {
		t := cfg.Tools.values[name]
		command := t.Command
		if command == "" && len(t.Login) > 0 {
			command = t.Login[0]
		}
		owner := cfg.loginOwner(t, to)
		if owner == cfg.loginOwner(t, from) || command != "" && which(command, path) == "" {
			continue
		}
		changed.set(owner, append(changed.values[owner], or(toolLabels[name], name)))
	}
	parts := []string{}
	for _, owner := range changed.keys {
		tools, verb := changed.values[owner], "use"
		if len(tools) == 1 {
			verb = "uses"
		}
		parts = append(parts, fmt.Sprintf("%s now %s %s", joinWords(tools), verb, cfg.profile(owner).Label))
	}
	if len(parts) > 0 {
		fmt.Println("use-profile: " + strings.Join(parts, ". "))
	}
}

// saysTerminal answers `use-profile` in a terminal, from what that terminal really runs on.
func (cfg *config) saysTerminal(after string) {
	label := os.Getenv("CLAUDE_PROFILE_LABEL")
	if name := os.Getenv("CLAUDE_PROFILE"); cfg.Profiles.has(name) {
		label = cfg.profile(name).painted()
	}
	switch {
	case after == "set":
		fmt.Printf("This terminal uses %s. Other terminals are unchanged.\n", label)
	case after == "default":
		fmt.Printf("This terminal follows the folder again: %s.\n", label)
	case os.Getenv(pinVar) != "":
		fmt.Printf("This terminal uses %s (set with use-profile).\n", label)
	default:
		fmt.Printf("This terminal uses %s (follows the folder).\n", label)
	}
}

func joinWords(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	last := len(words) - 1
	return strings.Join(words[:last], ", ") + " and " + words[last]
}

// setToolAccounts forgets the tool once no account keeps its own login for it.
func (c *rawConfig) setToolAccounts(toolName string, accounts []string) {
	if len(accounts) == 0 {
		c.tools.drop(toolName)
		return
	}
	c.tools.set(toolName, setField(c.tools.values[toolName], "accounts", accounts))
}

// askHidden reads one line without showing it: from the terminal, or from stdin when there is none.
func askHidden(prompt string) string {
	tty, err := os.OpenFile(terminal, os.O_RDWR, 0)
	if err != nil {
		fmt.Fprint(os.Stderr, prompt)
		return readLine(os.Stdin)
	}
	defer tty.Close()
	show, err := hideInput(tty)
	if err != nil {
		fail(1, "use-profile: cannot hide what you type, so nothing was asked: %v", err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	go func() {
		<-stop
		show()
		fail(130, "\nNothing saved.")
	}()
	fmt.Fprint(os.Stderr, prompt)
	line := readLine(tty)
	show()
	fmt.Fprintln(os.Stderr)
	return line
}

// readLine reads byte by byte, so it never swallows the start of the next answer.
func readLine(r io.Reader) string {
	line, buf := []byte{}, make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				break
			}
			line = append(line, buf[0])
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(string(line))
}

// printable drops control codes: names from a project's files, or a tool's answer, must not steer the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
}

// checkTool runs the tool's own "who am I" command with the profile's env.
func checkTool(env map[string]string, toolName string, t *tool) string {
	for _, v := range append(slices.Clone(t.Env), overridesOf(toolName, t)...) {
		if v == "GH_TOKEN" && strings.HasPrefix(env[v], noLogin) {
			if _, server := githubLogins(env["GH_CONFIG_DIR"]); server {
				continue
			}
		}
		if strings.HasPrefix(env[v], noLogin) {
			return "no login → use-profile login " + toolName
		}
	}
	if len(t.Check) == 0 {
		return "no check listed"
	}
	program := which(t.Check[0], env["PATH"])
	if program == "" {
		return "not installed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, t.Check[1:]...)
	cmd.WaitDelay = time.Second // a helper it left running must not hold up the report
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "check timed out"
	}
	first, best := "", ""
	for line := range strings.Lines(stdout.String() + "\n" + stderr.String()) {
		line = strings.TrimSpace(line)
		if first == "" {
			first = line
		}
		if best == "" && (strings.Contains(line, "@") || strings.Contains(strings.ToLower(line), "logged in")) {
			best = line
		}
	}
	said := []rune(printable(or(best, first)))
	said = said[:min(len(said), 90)]
	if err != nil {
		return "not logged in: " + string(said)
	}
	return "logged in: " + string(said)
}

func statusText(cfg *config, name string) string {
	p := cfg.profile(name)
	state, acct := p.claudeState(), p.claudeState().account()
	login, loggedIn := p.login()
	signedIn := map[string]bool{}
	for key := range login.McpOAuth {
		server, _, _ := strings.Cut(key, "|")
		signedIn[server] = true
	}

	head := fmt.Sprintf("%s  (%s, org %s)", p.painted(), printable(or(acct.Email, "not logged in")), printable(or(acct.Org, "-")))
	if !loggedIn {
		head += "  · Claude login missing: open a session and log in"
	}
	seen := strings.ReplaceAll(strings.Join(state.ClaudeAiSeen, ", "), "claude.ai ", "")
	out := []string{head, "  claude.ai connectors (last seen; live list: /mcp)", "    " + printable(or(seen, "none yet")), "  Claude connectors"}

	var project claudeState
	readJSON(filepath.Join(here(), ".mcp.json"), &project)
	servers := map[string]json.RawMessage{}
	maps.Copy(servers, cfg.SharedMcpServers)
	maps.Copy(servers, state.McpServers)
	maps.Copy(servers, project.McpServers)
	for _, server := range slices.Sorted(maps.Keys(servers)) {
		var conf struct {
			Type    string         `json:"type"`
			Headers map[string]any `json:"headers"`
			Env     map[string]any `json:"env"`
		}
		json.Unmarshal(servers[server], &conf)
		_, shared := cfg.SharedMcpServers[server]
		_, own := state.McpServers[server]
		says := "no login"
		switch {
		case shared && !own:
			says = "shared, no login"
		case len(conf.Headers) > 0 || len(conf.Env) > 0:
			says = "key saved in this profile"
		case (conf.Type == "http" || conf.Type == "sse") && signedIn[server]:
			says = "signed in"
		case conf.Type == "http" || conf.Type == "sse":
			says = "not signed in → /mcp"
		}
		out = append(out, fmt.Sprintf("    %-12s%s", printable(server), says))
	}

	out = append(out, "  Command-line tools")
	env := map[string]string{}
	for _, pair := range os.Environ() {
		k, v, _ := strings.Cut(pair, "=")
		env[k] = v
	}
	for _, c := range cfg.profileEnv(name) {
		switch {
		case c.keep:
		case c.unset:
			delete(env, c.name)
		default:
			env[c.name] = c.value
		}
	}
	env["PATH"] = withoutShims(env["PATH"])
	lines := make([]string, len(cfg.Tools.keys))
	var wait sync.WaitGroup
	for i, toolName := range cfg.Tools.keys {
		wait.Add(1)
		go func() {
			defer wait.Done()
			lines[i] = fmt.Sprintf("    %-12s%s", toolName, checkTool(env, toolName, cfg.Tools.values[toolName]))
		}()
	}
	wait.Wait()
	if len(lines) == 0 {
		lines = []string{"    every profile uses this computer's own logins → use-profile login <tool>"}
	}
	return strings.Join(append(out, lines...), "\n")
}

func cmdStatus(cfg *config, args []string) {
	names := cfg.Profiles.keys
	if len(args) == 0 || args[0] != "all" {
		name, _ := cfg.resolve(here(), nil)
		names = []string{name}
	}
	for _, name := range names {
		fmt.Print(statusText(cfg, name), "\n\n")
	}
	fmt.Println("A connector added in a session belongs to that session's profile. " +
		"To use the same service in another org, add it again there.")
}

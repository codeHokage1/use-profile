package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// What an account shares with the main one. Logins and connectors live elsewhere (.claude.json and the Keychain), so they never mix.
var (
	sharedFolders = []string{"projects", "skills", "plugins", "agents", "commands", "rules", "output-styles", "themes", "workflows", "agent-memory"}
	sharedFiles   = []string{"CLAUDE.md", "settings.json", "keybindings.json"}
)

// rawConfig edits config.json without losing its order or anything this version doesn't know.
type rawConfig struct {
	all, profiles, tools ordered[json.RawMessage]
	folders              []folderRule
}

func editConfig(edit func(*rawConfig)) error {
	c := &rawConfig{}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &c.all); err != nil {
		return err
	}
	for key, part := range map[string]any{"profiles": &c.profiles, "tools": &c.tools, "folders": &c.folders} {
		if c.all.has(key) {
			if err := json.Unmarshal(c.all.values[key], part); err != nil {
				return err
			}
		}
	}
	if c.folders == nil {
		c.folders = []folderRule{}
	}
	edit(c)
	c.all.set("profiles", raw(&c.profiles))
	c.all.set("folders", raw(c.folders))
	c.all.set("tools", raw(&c.tools))
	writeJSON(configPath, &c.all)
	return nil
}

func raw(v any) json.RawMessage {
	data, err := plainJSON(v)
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	return data
}

// setField changes one field of a JSON object and keeps the rest.
func setField(object json.RawMessage, field string, v any) json.RawMessage {
	var o ordered[json.RawMessage]
	json.Unmarshal(object, &o)
	o.set(field, raw(v))
	return raw(&o)
}

// accountName reads the name of an account someone typed, or stops with the names there are.
func (cfg *config) accountName(typed string) string {
	name := strings.ToLower(strings.TrimSpace(typed))
	if !cfg.Profiles.has(name) && cfg.Profiles.has(slug(typed)) {
		name = slug(typed)
	}
	if !cfg.Profiles.has(name) {
		hint := ""
		if !reserved(slug(typed)) {
			hint = "\nTo create it: use-profile add " + typed
		}
		fail(1, "There is no profile called %q. Yours are: %s.%s", typed, strings.Join(cfg.Profiles.keys, ", "), hint)
	}
	return name
}

func anotherColor(than string) string {
	return colorOrder[(slices.Index(colorOrder, than)+1)%len(colorOrder)]
}

func colorNames() string { return strings.Join(colorOrder, ", ") }

func checkColor(color string) string {
	color = strings.ToLower(color)
	if !slices.Contains(colorOrder, color) {
		fail(1, "%q isn't one of the colors: %s. (Amber is kept for warnings.)", color, colorNames())
	}
	return color
}

func (cfg *config) freeColor() string {
	for _, color := range colorOrder {
		if !slices.ContainsFunc(cfg.Profiles.keys, func(n string) bool { return cfg.profile(n).Color == color }) {
			return color
		}
	}
	return colorOrder[len(cfg.Profiles.keys)%len(colorOrder)]
}

func cmdAdd(cfg *config, args []string) {
	onlyMac()
	f := readSetupFlags("add", args)
	person := f.person()
	f.yes = true // naming the account is the go-ahead; it only adds
	label := strings.Join(f.words, " ")
	if label == "" {
		fail(1, "Usage: use-profile add <name> [--color %s] [--separate] [--from <folder>]", strings.Join(colorOrder, "|"))
	}
	name, label, problem := checkName(label, cfg.Profiles.keys)
	if problem != "" {
		fail(1, "%s", problem)
	}
	color := cfg.freeColor()
	if f.color != "" {
		color = checkColor(f.color)
	}

	used := map[string]string{}
	for _, other := range cfg.Profiles.keys {
		used[other] = cfg.profile(other).ConfigDir
	}
	dir := claudeFolder(name, findAccounts(cfg), used)
	if f.from != "" {
		dir = expand(f.from)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			fail(1, "There is no folder %s.", f.from)
		}
	}
	isNew, problem := checkFolder(dir, used)
	if problem != "" {
		fail(1, "%s", problem)
	}
	folder := ""
	if person {
		folder = askFolder(paint(color, label), cfg.Folders, func(name string) string {
			if !cfg.Profiles.has(name) {
				return name
			}
			return cfg.profile(name).Label
		})
	}

	s := &setup{}
	rec := record{}
	readJSON(recordPath, &rec)
	links := len(rec.Links)
	main := cfg.profile(cfg.mainProfile()).ConfigDir
	pluginIn := dir
	switch {
	case !isNew:
		s.will("Use the account folder that is already at "+tilde(dir)+", as it is", func() error { return nil })
	case f.separate:
		s.will("Make "+tilde(dir)+", with its own history, skills and settings", func() error { return os.MkdirAll(dir, 0o700) })
	default:
		pluginIn = main
		s.will("Make "+tilde(dir)+". It shares history, skills and settings with "+cfg.profile(cfg.mainProfile()).Label, func() error {
			return share(main, dir)
		})
	}
	s.linkPlugin([]string{pluginIn}, &rec)
	if len(rec.Links) != links {
		s.changes = append(s.changes, change{"Remember what changes", func() error { writeJSON(recordPath, rec); return nil }})
	}
	s.will(fmt.Sprintf("Create the profile %s, in %s", paint(color, label), color), func() error {
		return editConfig(func(c *rawConfig) {
			o := ordered[string]{}
			o.set("label", label)
			o.set("configDir", tilde(dir))
			o.set("color", color)
			c.profiles.set(name, raw(&o))
			if folder != "" {
				c.folders = append(c.folders, folderRule{tilde(folder), name})
			}
		})
	})
	if folder != "" {
		s.Changes = append(s.Changes, fmt.Sprintf("Use %s by default in %s", label, tilde(folder)))
	}

	p := &profile{Label: label, ConfigDir: dir}
	acct := p.claudeState().account()
	signedIn := false
	if acct.Email != "" {
		_, signedIn = p.login()
	}
	s.Accounts = []found{{name, label, tilde(dir), acct.Email, acct.Org, signedIn, true}}
	s.Next = []string{fmt.Sprintf("In a Claude tab, type /use-profile %s and open a new tab. (In a terminal: use-profile %[1]s, then claude.)", name)}
	if signedIn {
		s.Next = append(s.Next, fmt.Sprintf("%s is already signed in as %s.", label, acct.Email))
	} else {
		s.Next = append(s.Next, fmt.Sprintf("Claude asks you to sign in there, once. Use the email of the %s account.", label))
	}
	s.finish(f, "")
	if person && !signedIn {
		loadConfig().offerSignIn(name)
		s.Next = s.Next[:1]
	}
	s.report(f, fmt.Sprintf("Created the profile %s. Next:", label), "")
}

// share makes a new account folder whose history, skills and settings are links to the main account's.
func share(main, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, name := range sharedFolders {
		// The real folder has to be there: Claude can't make a folder through a link that leads nowhere.
		if err := os.MkdirAll(filepath.Join(main, name), 0o755); err != nil {
			return err
		}
	}
	for _, name := range append(slices.Clone(sharedFolders), sharedFiles...) {
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); err == nil {
			continue // a run that was cut short
		}
		if err := os.Symlink(filepath.Join(main, name), link); err != nil {
			return err
		}
	}
	return nil
}

func cmdRemove(cfg *config, args []string) {
	onlyMac()
	f := readSetupFlags("remove", args)
	if len(f.words) == 0 {
		fail(1, "Usage: use-profile remove <profile> [--delete]   profiles: %s", strings.Join(cfg.Profiles.keys, ", "))
	}
	name := cfg.accountName(strings.Join(f.words, " "))
	p := cfg.profile(name)
	if len(cfg.Profiles.keys) == 1 {
		fail(1, "%s is your only profile. To remove use-profile itself, run: use-profile uninstall", p.Label)
	}
	if n := openTabs(p); n > 0 {
		fail(1, "%s is open in %s. Close them, then run this again.", p.Label, plural(n, "Claude tab or terminal", "Claude tabs or terminals"))
	}

	s := &setup{Accounts: []found{}}
	next := cfg.DefaultProfile
	if next == name {
		if next = cfg.mainProfile(); next == name {
			next = cfg.Profiles.keys[slices.IndexFunc(cfg.Profiles.keys, func(n string) bool { return n != name })]
		}
	}
	text := "Remove the profile " + p.Label
	if next != cfg.DefaultProfile {
		text += ". " + cfg.profile(next).Label + " becomes the default for all other folders"
	}
	s.will(text, func() error {
		choices := readChoices()
		maps.DeleteFunc(choices, func(_, chosen string) bool { return chosen == name })
		writeJSON(choicesPath, choices)
		return editConfig(func(c *rawConfig) {
			c.all.set("defaultProfile", raw(next))
			c.profiles.drop(name)
			c.folders = slices.DeleteFunc(c.folders, func(r folderRule) bool { return r.Profile == name })
			for _, tool := range slices.Clone(c.tools.keys) {
				if t := cfg.Tools.values[tool]; t != nil && slices.Contains(t.Accounts, name) {
					c.setToolAccounts(tool, slices.DeleteFunc(slices.Clone(t.Accounts), func(a string) bool { return a == name }))
				}
			}
		})
	})
	rec := record{}
	readJSON(recordPath, &rec)
	if link := filepath.Join(p.ConfigDir, "skills", "use-profile"); slices.Contains(rec.Links, link) {
		s.will("Remove the Claude plugin from it", func() error {
			rec.Links = slices.DeleteFunc(rec.Links, func(l string) bool { return l == link })
			writeJSON(recordPath, rec)
			if err := os.Remove(link); !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		})
	}

	if !f.delete {
		s.Notes = append(s.Notes, fmt.Sprintf("Its folder (%s) and login stay on this Mac. To bring it back: use-profile add %s --from %s", tilde(p.ConfigDir), jsonString(p.Label), shellPath(p.ConfigDir)))
	} else {
		if p.isDefaultDir() {
			fail(1, "%s is Claude's own folder, so use-profile never deletes it. Leave out --delete to only remove the profile %s.", tilde(p.ConfigDir), p.Label)
		}
		if holdsHome(p.ConfigDir) || !isAccountFolder(p.ConfigDir) || !strings.HasPrefix(tilde(p.ConfigDir), "~/.claude") {
			fail(1, "%s may hold more than a Claude account, so use-profile won't delete it. Leave out --delete, then delete what you don't need yourself.", tilde(p.ConfigDir))
		}
		for _, other := range cfg.Profiles.keys {
			if o := cfg.profile(other); other != name && (leansOn(o.ConfigDir, p.ConfigDir) || holds(p.ConfigDir, o.ConfigDir)) {
				fail(1, "%s keeps its history and settings in %s, so that folder can't be deleted.", o.Label, tilde(p.ConfigDir))
			}
		}
		text := "Delete " + tilde(p.ConfigDir) + " and its logins for good"
		if n := ownSessions(p.ConfigDir); n > 0 {
			text += fmt.Sprintf(", with %s that exist nowhere else", plural(n, "saved conversation", "saved conversations"))
		} else {
			text += ". The shared history stays"
		}
		s.will(text, func() error {
			for toolName, t := range cfg.Tools.values {
				for _, v := range t.Env {
					if err := secretDelete(name + "/" + toolName + "/" + v); err != nil {
						return err
					}
				}
			}
			if err := p.deleteClaudeLogin(); err != nil {
				return err
			}
			return os.RemoveAll(p.ConfigDir) // links are removed, never what they lead to
		})
	}
	if !f.delete {
		f.yes = true // nothing is lost
	}
	s.finish(f, "Delete it? This can't be undone.")
	s.report(f, "Removed "+p.Label+".", "")
}

// holds says whether inner is outer itself or somewhere inside it.
func holds(outer, inner string) bool {
	outer, inner = pathKey(realpath(outer)), pathKey(realpath(inner))
	sep := string(filepath.Separator)
	return outer == inner || strings.HasPrefix(inner, strings.TrimRight(outer, sep)+sep)
}

func holdsHome(dir string) bool { return holds(dir, home) }

// isAccountFolder: Claude has used it, or it holds nothing but what `add` puts there.
func isAccountFolder(dir string) bool {
	if samePath(dir, filepath.Join(home, ".claude")) {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude.json")); err == nil {
		return true
	}
	entries, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return !slices.Contains(sharedFolders, e.Name()) && !slices.Contains(sharedFiles, e.Name()) && e.Name() != "tools"
	})
}

func shellPath(path string) string {
	if short := tilde(path); !strings.ContainsAny(short, " '\"$&;()") {
		return short
	}
	return shQuote(path)
}

// leansOn says whether an account folder links into another one.
func leansOn(dir, target string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		real := realpath(filepath.Join(dir, e.Name()))
		return e.Type()&fs.ModeSymlink != 0 && strings.HasPrefix(real, realpath(target)+string(filepath.Separator))
	})
}

// ownSessions counts the conversations saved in this folder itself, not in a shared one.
func ownSessions(dir string) int {
	projects := filepath.Join(dir, "projects")
	if info, err := os.Lstat(projects); err != nil || !info.IsDir() {
		return 0
	}
	files, _ := filepath.Glob(filepath.Join(projects, "*", "*.jsonl"))
	return len(files)
}

// openTabs counts the Claude programs running on this account: Claude keeps sessions/<process id>.json for each.
func openTabs(p *profile) (n int) {
	files, _ := filepath.Glob(filepath.Join(p.ConfigDir, "sessions", "*.json"))
	for _, file := range files {
		pid := strings.TrimSuffix(filepath.Base(file), ".json")
		if out, err := exec.Command("/bin/ps", "-p", pid, "-o", "comm=").Output(); err == nil && strings.Contains(string(out), "claude") {
			n++
		}
	}
	return n
}

func cmdFolder(cfg *config, args []string) {
	f := readSetupFlags("folder", args)
	path, account := here(), ""
	switch len(f.words) {
	case 0:
		if len(cfg.Folders) == 0 {
			fmt.Printf("No folder has its own default yet. To set one: %s\n", bold("use-profile folder ~/code/acme <profile>"))
		}
		for _, r := range cfg.Folders {
			fmt.Printf("%s\t%s\n", tilde(r.Path), cfg.paintName(r.Profile))
		}
		fmt.Printf("all other folders\t%s\n", cfg.paintName(cfg.DefaultProfile))
		return
	case 1:
		account = f.words[0]
	case 2:
		if f.words[0] == "all" {
			cfg.setDefault(f, f.words[1])
			return
		}
		path, account = expand(f.words[0]), f.words[1]
	default:
		fail(1, "Usage: use-profile folder [<folder>|all] <profile>|none")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		fail(1, "There is no folder %s.", path)
	}
	if strings.EqualFold(account, "none") {
		had := slices.ContainsFunc(cfg.Folders, func(r folderRule) bool { return samePath(r.Path, path) })
		if !had {
			fail(1, "%s has no rule of its own.", tilde(path))
		}
		account = ""
	} else {
		account = cfg.accountName(account)
	}
	if f.dryRun {
		if account == "" {
			fmt.Printf("Would remove the rule for %s. Nothing changed.\n", tilde(path))
		} else {
			fmt.Printf("Would make new tabs and terminals in %s use %s. Nothing changed.\n", tilde(path), cfg.profile(account).Label)
		}
		return
	}
	err := editConfig(func(c *rawConfig) {
		c.folders = slices.DeleteFunc(c.folders, func(r folderRule) bool { return samePath(expand(r.Path), path) })
		if account != "" {
			c.folders = append(c.folders, folderRule{tilde(path), account})
		}
	})
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	choices := readChoices() // an older switch in this same folder would hide the new rule
	maps.DeleteFunc(choices, func(saved, _ string) bool { return samePath(saved, path) })
	writeJSON(choicesPath, choices)

	cfg = loadConfig()
	now, _ := cfg.resolve(path, nil)
	if f.asJSON {
		printJSON(map[string]string{"folder": tilde(path), "rule": account, "profile": now})
		return
	}
	fmt.Printf("New tabs and terminals in %s use %s.\n", tilde(path), cfg.profile(now).painted())
	if account != "" && now != account {
		fmt.Printf("That is because of a switch made in a folder above it, or this terminal's own setting. To clear it, run `use-profile default` there.\n")
	}
}

// paintName leaves a name that is no longer a profile as it is.
func (cfg *config) paintName(name string) string {
	if !cfg.Profiles.has(name) {
		return name
	}
	return paint(cfg.profile(name).Color, name)
}

func cmdColor(cfg *config, args []string) {
	f := readSetupFlags("color", args)
	if len(f.words) < 2 {
		fail(1, "Usage: use-profile color <profile> <color>   colors: %s", colorNames())
	}
	last := len(f.words) - 1
	name, color := cfg.accountName(strings.Join(f.words[:last], " ")), checkColor(f.words[last])
	if !f.dryRun {
		if err := editConfig(func(c *rawConfig) { c.profiles.set(name, setField(c.profiles.values[name], "color", color)) }); err != nil {
			fail(1, "use-profile: %v", err)
		}
	}
	if f.asJSON {
		printJSON(map[string]string{"account": name, "color": color})
		return
	}
	if f.dryRun {
		fmt.Printf("Would make %s %s. Nothing changed.\n", cfg.profile(name).Label, color)
		return
	}
	fmt.Printf("%s is %s now. Open tabs follow within 15 seconds.\n", paint(color, cfg.profile(name).Label), color)
}

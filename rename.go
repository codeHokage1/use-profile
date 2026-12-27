package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// cmdRename changes what a profile is called and what you type for it. Its folder stays, because Claude keeps the login under that path.
func cmdRename(cfg *config, args []string) {
	onlyMac()
	f := readSetupFlags("rename", args)
	if len(f.words) < 2 {
		fail(1, "Usage: use-profile rename <profile> <new name>")
	}
	old := cfg.accountName(f.words[0])
	p := cfg.profile(old)
	name, label, problem := checkName(strings.Join(f.words[1:], " "), slices.DeleteFunc(slices.Clone(cfg.Profiles.keys), func(n string) bool { return n == old }))
	if problem != "" {
		fail(1, "%s", problem)
	}
	if name != old {
		if n := openTabs(p); n > 0 {
			fail(1, "%s is open in %s. Close them, then run this again.", p.Label, plural(n, "Claude tab or terminal", "Claude tabs or terminals"))
		}
		cfg.checkNoKeys(name, p.Label)
	}
	if f.dryRun {
		fmt.Printf("Would call %s %s (use-profile %s). Nothing changed.\n", p.painted(), paint(p.Color, label), name)
		return
	}
	moved := []string{}
	if name != old {
		moved = cfg.copyKeys(old, name, p.Label)
	}
	to := func(n string) string {
		if n == old {
			return name
		}
		return n
	}
	err := editConfig(func(c *rawConfig) {
		profiles := ordered[json.RawMessage]{}
		for _, n := range c.profiles.keys {
			value := c.profiles.values[n]
			if n == old {
				value = setField(value, "label", label)
			}
			profiles.set(to(n), value)
		}
		c.profiles = profiles
		c.all.set("defaultProfile", raw(to(cfg.DefaultProfile)))
		for i := range c.folders {
			c.folders[i].Profile = to(c.folders[i].Profile)
		}
		for _, tool := range c.tools.keys {
			t := cfg.Tools.values[tool]
			if t.Accounts != nil {
				accounts := []string{}
				for _, a := range t.Accounts {
					accounts = append(accounts, to(a))
				}
				c.tools.set(tool, setField(c.tools.values[tool], "accounts", accounts))
			}
			if t.MachineOwner == old && name != old {
				c.tools.set(tool, setField(c.tools.values[tool], "machineOwner", name))
			}
		}
	})
	if err != nil {
		for _, key := range moved {
			secretDelete(name + "/" + key)
		}
		fail(1, "use-profile: %v", err)
	}
	if name != old {
		choices := readChoices()
		for folder, chosen := range choices {
			choices[folder] = to(chosen)
		}
		writeJSON(choicesPath, choices)
		os.Remove(filepath.Join(runDir, old+"-shared-mcp.json"))
		for _, key := range moved {
			secretDelete(old + "/" + key) // only now: until here the old name still worked
		}
	}
	if f.asJSON {
		printJSON(map[string]string{"was": old, "name": name, "label": label})
		return
	}
	fmt.Printf("%s is now %s. Its login, folders, color and tool logins are the same.\n", p.painted(), paint(p.Color, label))
	if name != old {
		fmt.Printf("Open a new terminal to use the new name: %s\n", bold("use-profile "+name))
	}
}

// keyNames lists what a profile may have saved in the Keychain, as <tool>/<variable>.
func (cfg *config) keyNames() (names []string) {
	catalog := toolCatalog()
	for _, tools := range []*ordered[*tool]{&cfg.Tools, &catalog} {
		for _, name := range tools.keys {
			if t := tools.values[name]; t.Kind == "key" {
				for _, v := range t.Env {
					if key := name + "/" + v; !slices.Contains(names, key) {
						names = append(names, key)
					}
				}
			}
		}
	}
	return names
}

// checkNoKeys stops when an earlier profile of this name left a key, so a renamed profile never picks up someone else's.
func (cfg *config) checkNoKeys(name, label string) {
	for _, key := range cfg.keyNames() {
		secret, err := secretLook(name + "/" + key)
		if err != nil {
			fail(1, "use-profile: %v. Nothing changed: it is still called %s.", err, label)
		}
		if secret != "" {
			tool, _, _ := strings.Cut(key, "/")
			fail(1, "%s still has a key for %s, from an earlier profile called %s. Pick another name.", secretStore, or(toolLabels[tool], tool), name)
		}
	}
}

// copyKeys saves each key under the new name too. If one can't be copied, the copies go and everything is as it was.
func (cfg *config) copyKeys(old, name, label string) (copied []string) {
	for _, key := range cfg.keyNames() {
		secret, err := secretLook(old + "/" + key)
		if err == nil && secret == "" {
			continue
		}
		if err == nil {
			err = secretAdd(name+"/"+key, secret)
		}
		if err != nil {
			for _, done := range copied {
				secretDelete(name + "/" + done)
			}
			fail(1, "use-profile: %v. Nothing changed: it is still called %s.", err, label)
		}
		copied = append(copied, key)
	}
	return copied
}

// cmdList shows every profile with its account and folders.
func cmdList(cfg *config, args []string) {
	f := readSetupFlags("list", args)
	type row struct {
		Name            string   `json:"name"`
		Label           string   `json:"label"`
		Color           string   `json:"color"`
		Email           string   `json:"email"`
		Org             string   `json:"org"`
		SignedIn        bool     `json:"signedIn"`
		Folders         []string `json:"folders"`
		AllOtherFolders bool     `json:"allOtherFolders"`
	}
	rows, wide := []row{}, [2]int{}
	shown := func(r row) string {
		if r.Name != strings.ToLower(r.Label) {
			return r.Label + " (" + r.Name + ")"
		}
		return r.Label
	}
	for _, name := range cfg.Profiles.keys {
		p := cfg.profile(name)
		acct := p.claudeState().account()
		_, signedIn := p.login()
		r := row{name, p.Label, p.Color, acct.Email, acct.Org, signedIn && acct.Email != "", []string{}, name == cfg.DefaultProfile}
		for _, rule := range cfg.Folders {
			if rule.Profile == name {
				r.Folders = append(r.Folders, tilde(rule.Path))
			}
		}
		rows = append(rows, r)
		wide[0], wide[1] = max(wide[0], len([]rune(shown(r)))), max(wide[1], len([]rune(or(r.Email, "-"))))
	}
	if f.asJSON {
		printJSON(rows)
		return
	}
	for _, r := range rows {
		state := "signed in    "
		if !r.SignedIn {
			state = paint("red", "not signed in")
		}
		folders := r.Folders
		if r.AllOtherFolders {
			folders = append(folders, "all other folders")
		}
		line := fmt.Sprintf("%s  %-*s  %s  %s", paint(r.Color, fmt.Sprintf("%-*s", wide[0], shown(r))), wide[1], or(printable(r.Email), "-"), state, strings.Join(folders, ", "))
		fmt.Println(strings.TrimRight(line, " "))
	}
}

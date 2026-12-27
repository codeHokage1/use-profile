// use-profile: runs Claude Code, and the command-line tools it uses, under the right account profile.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const usage = `use-profile: use different Claude accounts, connectors and tool logins side by side, in any VS Code tab or terminal.

Work in one tab, personal in the next, and switch any time. Each account keeps its own Claude login
and connectors, and can have its own login for command-line tools (e.g. GitHub, Railway).

Set up
  use-profile find [--json]         the Claude accounts already on this computer
  use-profile install               set everything up (shows the changes and asks first)
  use-profile doctor                check every part and say how to fix what is wrong
  use-profile update                get the newest version
  use-profile uninstall [--all]     undo it; your accounts and logins stay (--all: don't keep the account list)
  use-profile guide                 instructions for an AI that sets this up for you

Accounts
  use-profile add <name> [--color <color>] [--separate] [--from <folder>]
                                    add an account; --separate gives it its own history and settings
  use-profile remove <account>      take it off the list (--delete also deletes its folder and login)
  use-profile color <account> green|blue|purple|cyan
  use-profile folder [<folder>] <account>|none
                                    the account new tabs and terminals start with in a folder

Every day
  use-profile                       the account this terminal uses
  use-profile <account>|default     change this terminal, or let it follow the folder again
  use-profile status [all]          connectors and tool logins
  use-profile login <tool>          give this account its own login for a command-line tool
  use-profile logout <tool>         go back to the login this computer already has

Set up and account commands also take --dry-run (only show), --yes (don't ask) and --json.
In a Claude tab: /use-profile, /use-profile-status, /use-profile-status-all`

// commands need the saved settings. Some are only for the plugin and the terminal part.
var commands map[string]func(*config, []string)

func init() {
	commands = map[string]func(*config, []string){
		"current": cmdCurrent, "use": cmdUse, "env": cmdEnv, "login": cmdLogin,
		"status": cmdStatus, "profiles": cmdProfiles, "shim": cmdShim,
		"add": cmdAdd, "remove": cmdRemove, "folder": cmdFolder, "color": cmdColor, "logout": cmdLogout, "notice": cmdNotice,
	}
}

func main() {
	if len(os.Args) < 2 {
		fail(1, usage)
	}
	if run, ok := setupCommands[os.Args[1]]; ok {
		run(os.Args[2:])
		return
	}
	if slices.Contains([]string{"help", "--help", "-h"}, os.Args[1]) {
		fmt.Println(usage)
		return
	}
	cfg := loadConfig()
	if run, ok := commands[os.Args[1]]; ok {
		run(cfg, os.Args[2:])
		return
	}
	if cfg.Profiles.has(os.Args[1]) || os.Args[1] == "default" {
		fail(1, "This terminal was opened before use-profile was set up. Open a new terminal, then run it again.")
	}
	runWrapped(cfg, os.Args[1:])
}

func fail(code int, format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(code)
}

func printJSON(v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fail(1, "use-profile: %v", err)
	}
	fmt.Print(b.String())
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func takeFlag(flag string, args []string) (bool, []string) {
	rest := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == flag })
	return len(rest) != len(args), rest
}

// wantedProfile reads an optional <profile>|default argument and refuses anything else.
func wantedProfile(cfg *config, args []string) string {
	if len(args) == 0 {
		return ""
	}
	want := strings.ToLower(args[0])
	if want != "" && want != "default" && !cfg.Profiles.has(want) {
		fail(1, "Usage: use-profile [%s]", strings.Join(append(slices.Clone(cfg.Profiles.keys), "default"), "|"))
	}
	return want
}

func cmdCurrent(cfg *config, args []string) {
	type info struct {
		Profile  string `json:"profile"`
		Label    string `json:"label"`
		Color    string `json:"color"`
		Email    string `json:"email"`
		Org      string `json:"org"`
		SignedIn bool   `json:"signedIn"`
	}
	dir := expand(or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")))
	now := info{Label: filepath.Base(dir), Color: "warning"}
	for _, name := range cfg.Profiles.keys {
		if p := cfg.profile(name); samePath(p.ConfigDir, dir) {
			acct := p.claudeState().account()
			_, signedIn := p.login()
			now = info{name, p.Label, themeColor(p.Color), acct.Email, acct.Org, signedIn}
			break
		}
	}
	if asJSON, _ := takeFlag("--json", args); asJSON {
		printJSON(now)
		return
	}
	note := ""
	if now.Email != "" && !now.SignedIn {
		note = " (signed out)"
	}
	fmt.Printf("%s · %s%s\n", now.Label, or(now.Email, "not logged in"), note)
}

// cmdUse shows or sets the profile new tabs get in this window's folder. --json is for the plugin.
func cmdUse(cfg *config, args []string) {
	asJSON, args := takeFlag("--json", args)
	folder := here()
	if want := wantedProfile(cfg, args); want != "" {
		choices := readChoices()
		maps.DeleteFunc(choices, func(saved, _ string) bool { return samePath(saved, folder) })
		if want != "default" {
			choices[folder] = want
		}
		writeJSON(choicesPath, choices)
	}
	name, why := cfg.resolve(folder, nil)
	p := cfg.profile(name)
	_, loggedIn := p.login()
	if asJSON {
		printJSON(struct {
			Folder   string `json:"folder"`
			Profile  string `json:"profile"`
			Label    string `json:"label"`
			Why      string `json:"why"`
			LoggedIn bool   `json:"loggedIn"`
		}{filepath.Base(folder), name, p.Label, why, loggedIn})
		return
	}
	fmt.Printf("New tabs in %s: %s (%s).\n", filepath.Base(folder), p.Label, why)
	if !loggedIn {
		fmt.Printf("%[1]s isn't logged in yet: the next new tab will ask you to sign in. Use the %[1]s email and org.\n", p.Label)
	}
}

func cmdProfiles(cfg *config, args []string) {
	if len(args) == 2 && args[0] == "--has" { // for the terminal part
		if !cfg.Profiles.has(strings.ToLower(args[1])) {
			os.Exit(1)
		}
		return
	}
	type row struct {
		Name  string `json:"name"`
		Label string `json:"label"`
		Color string `json:"color"`
	}
	rows := []row{}
	for _, name := range cfg.Profiles.keys {
		p := cfg.profile(name)
		rows = append(rows, row{name, p.Label, themeColor(p.Color)})
	}
	if asJSON, _ := takeFlag("--json", args); asJSON {
		printJSON(rows)
		return
	}
	for _, r := range rows {
		fmt.Printf("%s\t%s\n", r.Name, r.Label)
	}
}

// cmdEnv prints lines for the terminal to run (zsh, or PowerShell): follow the folder, or pin this terminal to a profile.
func cmdEnv(cfg *config, args []string) {
	powershell, args := takeFlag("--powershell", args)
	switch want := wantedProfile(cfg, args); want {
	case "":
	case "default":
		os.Unsetenv(pinVar)
	default:
		os.Setenv(pinVar, want)
	}
	name, _ := cfg.resolve(here(), nil)
	syncShims(cfg)
	p := cfg.profile(name)
	pin := os.Getenv(pinVar)
	lines := append([]envChange{{name: pinVar, value: pin, unset: pin == ""}}, cfg.profileEnv(name)...)
	lines = append(lines,
		envChange{name: "PATH", value: withShims(os.Getenv("PATH"))},
		envChange{name: "CLAUDE_PROFILE_LABEL", value: p.Label})
	stashed := cfg.stashedKeys()
	for _, c := range lines {
		// zsh keeps the computer's own keys in a variable that isn't exported, so programs under another account can't see them.
		was := "_use_profile_was_" + c.name
		if !powershell && c.computers {
			otherwise := "unset " + c.name
			if c.keep {
				otherwise = ":"
			}
			fmt.Printf("if (( ${+%[1]s} )); then export %[2]s=\"$%[1]s\"; unset %[1]s; else %[3]s; fi\n", was, c.name, otherwise)
			continue
		}
		if !powershell && stashed[c.name] {
			fmt.Printf("typeset -g %[1]s=\"${%[1]s-$%[2]s}\"; typeset -g +x %[1]s\n", was, c.name)
		}
		switch {
		case c.keep:
		case powershell && c.unset:
			fmt.Printf("Remove-Item Env:%s -ErrorAction SilentlyContinue\n", c.name)
		case powershell:
			fmt.Printf("$env:%s = %s\n", c.name, psQuote(c.value))
		case c.unset:
			fmt.Printf("unset %s\n", c.name)
		default:
			fmt.Printf("export %s=%s\n", c.name, shQuote(c.value))
		}
	}
}

// An account's color, as Claude's own theme names it.
var themeColors = map[string]string{"green": "success", "blue": "suggestion", "purple": "merged", "cyan": "cyan"}

func themeColor(color string) string { return or(themeColors[color], "text") }

func shQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// psQuote doubles curly quotes too: PowerShell ends a string on any of them.
func psQuote(v string) string {
	return "'" + strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b").Replace(v) + "'"
}

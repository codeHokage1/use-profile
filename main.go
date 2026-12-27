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

Work in one tab, personal in the next, and switch any time. Each profile keeps its own Claude login
and connectors, and can have its own login for command-line tools (e.g. GitHub, Railway).

Set up
  use-profile find [--json]         the Claude accounts already on this computer
  use-profile install               set everything up (shows the changes and asks first)
  use-profile doctor                check every part and say how to fix what is wrong
  use-profile update                get the newest version
  use-profile uninstall [--all]     undo it; your accounts and logins stay (--all: don't keep the profile list)
  use-profile guide                 instructions for an AI that sets this up for you

Profiles
  use-profile add <name> [--color <color>] [--separate] [--from <folder>]
                                    create a profile for a Claude account; --separate gives it its own history and settings
  use-profile remove <profile>      remove it; its folder and login stay (--delete: delete them too)
  use-profile rename <profile> <new name>
  use-profile color <profile> green|blue|purple|cyan
  use-profile folder [<folder>|all] <profile>|none
                                    the default profile for a folder's new tabs and terminals; all: every other folder

Every day
  use-profile list                  your profiles, their accounts and folders
  use-profile                       the profile this terminal uses
  use-profile <profile>|default     change this terminal, or let it follow the folder again
  use-profile status [all]          connectors and tool logins
  use-profile login claude          sign this profile in to Claude, in your browser
  use-profile login <tool>          give this profile its own login for a command-line tool
  use-profile logout <tool>         go back to the login this computer already has

Set up and profile commands also take --dry-run (only show), --yes (don't ask) and --json.
In a Claude tab in VS Code: /use-profile, /use-profile-status, /use-profile-status-all`

// commands need the saved settings. Some are only for the plugin and the terminal part.
var commands map[string]func(*config, []string)

func init() {
	commands = map[string]func(*config, []string){
		"current": cmdCurrent, "use": cmdUse, "env": cmdEnv, "login": cmdLogin,
		"status": cmdStatus, "profiles": cmdProfiles, "shim": cmdShim,
		"add": cmdAdd, "remove": cmdRemove, "folder": cmdFolder, "color": cmdColor, "rename": cmdRename, "list": cmdList, "logout": cmdLogout, "notice": cmdNotice,
	}
}

const openedBefore = "This terminal was opened before use-profile was set up. Open a new terminal, then run it again."

func main() {
	if len(os.Args) < 2 { // in a terminal that is set up, the terminal part answers this
		problem := "use-profile isn't set up yet. Run: use-profile install"
		if savedConfig() != nil {
			problem = openedBefore
		}
		fail(1, "%s\nFor every command: use-profile help", problem)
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
		fail(1, openedBefore)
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
	if want := strings.ToLower(args[0]); want == "" || want == "default" {
		return want
	}
	return cfg.accountName(args[0])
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
		for _, name := range cfg.Profiles.keys {
			if strings.EqualFold(name, args[1]) || strings.EqualFold(cfg.profile(name).Label, args[1]) && slug(args[1]) == name {
				return
			}
		}
		os.Exit(1)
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

// cmdEnv prints lines for zsh to run: follow the folder, or pin this terminal to a profile.
func cmdEnv(cfg *config, args []string) {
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
		if c.computers {
			otherwise := "unset " + c.name
			if c.keep {
				otherwise = ":"
			}
			fmt.Printf("if (( ${+%[1]s} )); then export %[2]s=\"$%[1]s\"; unset %[1]s; else %[3]s; fi\n", was, c.name, otherwise)
			continue
		}
		if stashed[c.name] {
			fmt.Printf("typeset -g %[1]s=\"${%[1]s-$%[2]s}\"; typeset -g +x %[1]s\n", was, c.name)
		}
		switch {
		case c.keep:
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

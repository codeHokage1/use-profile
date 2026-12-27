package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// found is a Claude account that already has a folder on this computer.
type found struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Folder   string `json:"folder"`
	Email    string `json:"email"`
	Org      string `json:"org"`
	SignedIn bool   `json:"signedIn"`
	Added    bool   `json:"added"` // already one of use-profile's accounts
}

// findAccounts looks at ~/.claude and at every other ~/.claude* folder, where people and similar tools keep more accounts.
func findAccounts(cfg *config) []found {
	accounts, seen, names := []found{}, map[string]bool{}, map[string]bool{}
	add := func(dir, label string) {
		p := &profile{ConfigDir: realpath(dir)}
		if seen[pathKey(p.ConfigDir)] {
			return
		}
		seen[pathKey(p.ConfigDir)] = true
		acct := p.claudeState().account()
		f := found{Label: label, Folder: tilde(dir), Email: acct.Email, Org: acct.Org}
		if acct.Email != "" {
			_, f.SignedIn = p.login()
		}
		if cfg != nil {
			for _, name := range cfg.Profiles.keys {
				if known := cfg.profile(name); samePath(known.ConfigDir, p.ConfigDir) {
					f.Name, f.Label, f.Added = name, known.Label, true
				}
			}
		}
		if f.Name == "" {
			f.Name = freeName(slug(label), names)
		}
		names[f.Name] = true
		accounts = append(accounts, f)
	}

	add(filepath.Join(home, ".claude"), "Personal")
	var look func(dir, label string, depth int)
	look = func(dir, label string, depth int) {
		if (&profile{ConfigDir: realpath(dir)}).claudeState().account().Email != "" {
			add(dir, label)
			return
		}
		if depth == 0 {
			return
		}
		for _, sub := range folders(dir) {
			look(filepath.Join(dir, sub), title(sub), depth-1)
		}
	}
	for _, dir := range folders(home) {
		if rest, ok := strings.CutPrefix(dir, ".claude"); ok && rest != "" {
			look(filepath.Join(home, dir), title(rest), 2)
		}
	}
	return accounts
}

func folders(dir string) (names []string) {
	entries, _ := os.ReadDir(dir) // a folder this user can't read holds none of their accounts
	for _, e := range entries {
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && info.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

func tilde(path string) string {
	for _, root := range []string{userHome(), home} {
		if rest, ok := strings.CutPrefix(path, root+string(filepath.Separator)); ok {
			return "~/" + filepath.ToSlash(rest)
		}
	}
	return path
}

// title turns a folder name into a label: "-side-project" becomes "Side Project".
func title(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune("-_. ", r) })
	for i, w := range words {
		r := []rune(w)
		words[i] = strings.ToUpper(string(r[:1])) + string(r[1:])
	}
	return or(strings.Join(words, " "), "Account")
}

// slug is the short name typed in commands: "Acme Inc." becomes "acme-inc".
func slug(label string) string {
	words := strings.FieldsFunc(strings.ToLower(label), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	return or(strings.Join(words, "-"), "account")
}

// reserved are words that already mean something after `use-profile`.
func reserved(name string) bool {
	_, isCommand := commands[name]
	_, isSetup := setupCommands[name]
	return isCommand || isSetup || slices.Contains([]string{"default", "help", "all", "none"}, name)
}

func freeName(name string, taken map[string]bool) string {
	if !taken[name] && !reserved(name) {
		return name
	}
	for i := 2; ; i++ {
		if next := fmt.Sprintf("%s-%d", name, i); !taken[next] {
			return next
		}
	}
}

func signInWord(f found) string {
	switch {
	case f.Email == "":
		return "never signed in"
	case f.SignedIn:
		return "signed in"
	}
	return "signed out"
}

func listAccounts(accounts []found) string {
	wide := [2]int{}
	for _, f := range accounts {
		wide[0], wide[1] = max(wide[0], len([]rune(f.Label))), max(wide[1], len([]rune(or(f.Email, "-"))))
	}
	lines := []string{}
	for i, f := range accounts {
		line := fmt.Sprintf("  %d. %-*s  %-*s  %-15s  %s", i+1, wide[0], f.Label, wide[1], or(f.Email, "-"), signInWord(f), f.Folder)
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func cmdFind(args []string) {
	asJSON, _ := takeFlag("--json", args)
	accounts := findAccounts(savedConfig())
	if asJSON {
		printJSON(accounts)
		return
	}
	fmt.Printf("Found %s on this computer:\n%s\n", plural(len(accounts), "Claude account folder", "Claude account folders"), listAccounts(accounts))
}

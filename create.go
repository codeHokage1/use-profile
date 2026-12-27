package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// created is a profile someone asked for that isn't saved yet.
type created struct {
	found
	isNew bool // its folder still has to be made
	color string
}

// person says whether someone at a keyboard can answer. An AI or a script running this gets no questions and no browser.
func (f setupFlags) person() bool { return !f.yes && !f.dryRun && !f.asJSON && atKeyboard() }

func atKeyboard() bool {
	in, err := os.Stdin.Stat()
	if err != nil || in.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	nothing, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(in, nothing)
}

func yes(answer string, byDefault bool) bool {
	answer = strings.ToLower(answer)
	return answer == "y" || answer == "yes" || byDefault && answer == ""
}

// checkName turns what someone typed into a new profile's name and label, or says why it can't.
func checkName(typed string, taken []string) (name, label, problem string) {
	name, label = slug(typed), typed
	switch {
	case !strings.ContainsFunc(strings.ToLower(typed), func(r rune) bool { return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' }):
		return "", "", "A name needs at least one letter or a digit."
	case slices.Contains(taken, name):
		return "", "", fmt.Sprintf("You already have a profile called %s.", name)
	case reserved(name):
		return "", "", fmt.Sprintf("%q is already a use-profile command. Pick another name.", name)
	}
	if label == strings.ToLower(label) {
		label = title(label)
	}
	return name, label, ""
}

// checkFolder says why a folder can't be a new profile's own, or whether it still has to be made.
func checkFolder(dir string, used map[string]string) (isNew bool, problem string) {
	for name, other := range used {
		if samePath(other, dir) {
			return false, fmt.Sprintf("%s already belongs to %s.", tilde(dir), name)
		}
	}
	inside, _ := os.ReadDir(dir)
	isNew = len(inside) == 0
	if holdsHome(dir) || !isNew && !isAccountFolder(dir) {
		return false, tilde(dir) + " holds other things, so it can't be a profile's folder. Pick another name, or point --from at a Claude account folder."
	}
	return isNew, ""
}

// claudeFolder is where a new profile goes: the folder of an account that is here already under that name, else a new one.
// A renamed profile keeps its first folder, so that one can be taken.
func claudeFolder(name string, known []found, used map[string]string) string {
	taken := func(dir string) bool {
		for _, other := range used {
			if samePath(other, dir) {
				return true
			}
		}
		return false
	}
	if i := slices.IndexFunc(known, func(a found) bool { return !a.Added && a.Name == name && a.Email != "" && !taken(expand(a.Folder)) }); i >= 0 {
		return expand(known[i].Folder)
	}
	first := filepath.Join(home, ".claude-"+name)
	if !taken(first) {
		return first
	}
	for n := 2; ; n++ {
		dir := fmt.Sprintf("%s-%d", first, n)
		if _, err := os.Lstat(dir); os.IsNotExist(err) && !taken(dir) {
			return dir
		}
	}
}

// askProfiles asks for more profiles, and a folder for each, until the answer is empty.
func askProfiles(have, known []found) (more []created, rules []folderRule) {
	rules = []folderRule{}
	taken, used := []string{}, map[string]string{}
	for _, a := range have {
		taken, used[a.Name] = append(taken, a.Name), expand(a.Folder)
	}
	fmt.Println()
	for {
		typed := ask(bold("Create another profile?") + " Type a name, or press Enter to skip: ")
		if typed == "" {
			return more, rules
		}
		name, label, problem := checkName(typed, taken)
		if problem != "" {
			fmt.Println("  " + problem)
			continue
		}
		dir := claudeFolder(name, known, used)
		isNew, problem := checkFolder(dir, used)
		if problem != "" {
			fmt.Println("  " + problem)
			continue
		}
		c := created{found{Name: name, Label: label, Folder: tilde(dir)}, isNew, colorOrder[(len(have)+len(more))%len(colorOrder)]}
		more, taken, used[name] = append(more, c), append(taken, name), dir
		if folder := askFolder(paint(c.color, label), rules, func(name string) string {
			return more[slices.IndexFunc(more, func(c created) bool { return c.Name == name })].Label
		}); folder != "" {
			rules = append(rules, folderRule{tilde(folder), name})
		}
	}
}

func askFolder(label string, rules []folderRule, labelOf func(string) string) string {
	for {
		typed := ask(fmt.Sprintf("Use %s by default in a folder? Type the folder, or press Enter to skip: ", label))
		if typed == "" {
			return ""
		}
		folder := expand(typedPath(typed))
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			fmt.Printf("  There is no folder %s.\n", tilde(folder))
			continue
		}
		if i := slices.IndexFunc(rules, func(r folderRule) bool { return samePath(expand(r.Path), folder) }); i >= 0 {
			fmt.Printf("  That is already the folder of %s.\n", labelOf(rules[i].Profile))
			continue
		}
		return folder
	}
}

// typedPath takes off what a terminal adds when a folder is dragged in: quotes, or a backslash before each odd character.
func typedPath(typed string) string {
	if n := len(typed); n > 1 && (typed[0] == '\'' || typed[0] == '"') && typed[n-1] == typed[0] {
		return typed[1 : n-1]
	}
	var b strings.Builder
	escaped := false
	for _, r := range typed {
		if r == '\\' && !escaped {
			escaped = true
			continue
		}
		if escaped && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune('\\')
		}
		escaped = false
		b.WriteRune(r)
	}
	return b.String()
}

func askDefault(accounts []found) string {
	for {
		typed := ask(fmt.Sprintf("Which profile should all other folders use? Press Enter for %s, or type a name: ", accounts[0].Label))
		if typed == "" {
			return accounts[0].Name
		}
		if i := slices.IndexFunc(accounts, func(a found) bool { return a.Name == slug(typed) }); i >= 0 {
			return accounts[i].Name
		}
		fmt.Printf("  There is no profile called %q.\n", typed)
	}
}

// mainProfile is the one in Claude's own folder, else the first. New profiles share its history, and the computer's own tool logins are its.
func (cfg *config) mainProfile() string {
	for _, name := range cfg.Profiles.keys {
		if cfg.profile(name).isDefaultDir() {
			return name
		}
	}
	return cfg.Profiles.keys[0]
}

// claudeProgram finds Claude in a terminal's PATH, else the one inside VS Code's Claude extension, else gives "".
func claudeProgram() string {
	if program := which("claude", withoutShims(os.Getenv("PATH"))); program != "" {
		return program
	}
	extensions := filepath.Join(userHome(), ".vscode", "extensions")
	var installed []struct {
		Identifier struct{ ID string }
		Folder     string `json:"relativeLocation"`
	}
	readJSON(filepath.Join(extensions, "extensions.json"), &installed)
	for _, e := range installed {
		if strings.EqualFold(e.Identifier.ID, "anthropic.claude-code") {
			if program := which(filepath.Join(extensions, e.Folder, "resources", "native-binary", "claude"), ""); program != "" {
				return program
			}
		}
	}
	return ""
}

func signInLater(name string) string {
	return fmt.Sprintf("In a terminal, run use-profile %[1]s and then use-profile login claude. Or in a Claude tab, type /use-profile %[1]s and open a new tab.", name)
}

// offerSignIn asks before opening the browser.
func (cfg *config) offerSignIn(name string) {
	label := cfg.profile(name).Label
	if claudeProgram() == "" {
		fmt.Printf("\nTo sign in to %s, type /use-profile %s in a Claude tab and open a new tab.\n", label, name)
		return
	}
	if !yes(ask(fmt.Sprintf("\nSign in to %s now? Your browser will open. [Y/n] ", cfg.profile(name).painted())), true) {
		fmt.Printf("To sign in later:\n  %s\n", signInLater(name))
		return
	}
	cfg.signIn(name)
}

// signIn runs Claude's own sign-in for one profile. The others keep theirs, because Claude keeps each login under its folder.
func (cfg *config) signIn(name string) bool {
	p, program := cfg.profile(name), claudeProgram()
	if program == "" {
		fmt.Printf("Claude isn't in your PATH or in VS Code. To sign in, type /use-profile %s in a Claude tab and open a new tab.\n", name)
		return false
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "CLAUDE_CONFIG_DIR=") })
	if !p.isDefaultDir() {
		env = append(env, "CLAUDE_CONFIG_DIR="+p.ConfigDir)
	}
	for {
		err := runHere(program, env, "auth", "login")
		who := p.claudeState().account()
		if _, signedIn := p.login(); err != nil || !signedIn {
			if signedIn && who.Email != "" {
				fmt.Printf("\nNothing changed: %s is still signed in as %s.\n", p.Label, who.Email)
			} else {
				fmt.Printf("\n%s isn't signed in yet. To sign in later:\n  %s\n", p.Label, signInLater(name))
			}
			return false
		}
		if other := cfg.sameEmail(name, who.Email); other != nil {
			but := ""
			if other.claudeState().account().OrgID != who.OrgID {
				but = ", but with a different organization"
			}
			fmt.Printf("\n%s already uses %s%s.\n", other.Label, who.Email, but)
			if yes(ask("Try again with another account? Switch account in the browser first. [y/N] "), false) {
				continue
			}
		}
		as := ""
		if who.Email != "" {
			as = " as " + who.Email
		}
		fmt.Printf("%s %s: signed in%s\n", good, p.painted(), as)
		return true
	}
}

func (cfg *config) sameEmail(name, email string) *profile {
	for _, other := range cfg.Profiles.keys {
		if p := cfg.profile(other); other != name && email != "" && strings.EqualFold(p.claudeState().account().Email, email) {
			return p
		}
	}
	return nil
}

// runHere runs a program in this terminal. Ctrl+C stops that program, not this one.
func runHere(program string, env []string, args ...string) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	cmd := exec.Command(program, args...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// loginClaude is `use-profile login claude`: it signs in the profile this terminal uses.
func (cfg *config) loginClaude() {
	if !atKeyboard() {
		fail(1, "Signing in opens your browser. Run this in your own terminal: use-profile login claude")
	}
	name, _ := cfg.resolve(here(), nil)
	p := cfg.profile(name)
	if who := p.claudeState().account(); who.Email != "" {
		if _, signedIn := p.login(); signedIn && !yes(ask(fmt.Sprintf("%s is already signed in as %s. Sign in again? [y/N] ", p.Label, who.Email)), false) {
			return
		}
	}
	if !cfg.signIn(name) {
		os.Exit(1)
	}
}

// setDefault is `use-profile folder all <profile>|none`: which profile every folder without a rule uses.
func (cfg *config) setDefault(f setupFlags, typed string) {
	name := cfg.mainProfile()
	if !strings.EqualFold(typed, "none") {
		name = cfg.accountName(typed)
	}
	label := cfg.profile(name).Label
	if f.dryRun {
		fmt.Printf("Would make new tabs and terminals in all other folders use %s. Nothing changed.\n", label)
		return
	}
	if err := editConfig(func(c *rawConfig) { c.all.set("defaultProfile", json.RawMessage(raw(name))) }); err != nil {
		fail(1, "use-profile: %v", err)
	}
	if f.asJSON {
		printJSON(map[string]string{"folder": "all", "rule": name, "profile": name})
		return
	}
	fmt.Printf("New tabs and terminals in all other folders use %s.\n", cfg.profile(name).painted())
}

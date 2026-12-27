package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// The plugin and the terminal part ship inside the program, so the three always match.
//
//go:embed plugin/.claude-plugin/plugin.json plugin/hooks/hooks.json plugin/hooks/register.tsx shell/use-profile.zsh
var shipped embed.FS

const (
	wrapperKey = "claudeCode.claudeProcessWrapper"
	zshNote    = " # use-profile"

	anotherWrapper = "VS Code already starts Claude through another program: "
)

var (
	ownProgram   = filepath.Join(settings, "bin", "use-profile")
	ownPlugin    = filepath.Join(settings, "plugin")
	ownZsh       = filepath.Join(settings, "use-profile.zsh")
	recordPath   = filepath.Join(settings, "install.json")
	vscodeFolder = filepath.Join(home, "Library", "Application Support", "Code", "User")
	colorOrder   = []string{"green", "blue", "purple", "cyan"}
)

// setupCommands work before there are any settings.
var setupCommands map[string]func([]string)

func init() {
	setupCommands = map[string]func([]string){"find": cmdFind, "install": cmdInstall, "uninstall": cmdUninstall,
		"doctor": cmdDoctor, "guide": cmdGuide, "update": cmdUpdate, "version": cmdVersion, "--version": cmdVersion}
}

// record is what install changed, so uninstall can put it back.
type record struct {
	PreviousWrapper string   `json:"previousWrapper,omitempty"`
	CreatedVSCode   bool     `json:"createdVSCodeSettings,omitempty"`
	CreatedZshrc    bool     `json:"createdZshrc,omitempty"`
	ZshrcAdded      string   `json:"zshrcAdded,omitempty"`
	Links           []string `json:"links"`
}

type change struct {
	text string
	do   func() error
}

type setup struct {
	Accounts []found  `json:"accounts"`
	Changes  []string `json:"changes"`
	Applied  bool     `json:"applied"`
	Notes    []string `json:"notes"`
	Next     []string `json:"next"`

	changes  []change
	backedUp []string
}

const vscodeChange = "Open each Claude tab in VS Code on the right profile"

func (s *setup) will(text string, do func() error) {
	s.changes = append(s.changes, change{text, do})
	s.Changes = append(s.Changes, text)
}

type setupFlags struct {
	yes, dryRun, asJSON, replaceWrapper bool
	labels                              map[string]string
	skip                                map[string]bool
	separate, delete                    bool     // add, remove
	all                                 bool     // uninstall
	checking                            bool     // doctor: say what is wrong instead of stopping
	color, from                         string   // add
	words                               []string // what is not an option
}

// options lists what each command takes besides --yes, --dry-run and --json.
var options = map[string]string{
	"install":   "--label <name>=<label>, --skip <name>, --replace-wrapper",
	"add":       "--color <color>, --separate, --from <folder>",
	"remove":    "--delete",
	"uninstall": "--all",
}

func readSetupFlags(command string, args []string) setupFlags {
	f := setupFlags{labels: map[string]string{}, skip: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		value := func() string {
			if i++; i >= len(args) {
				fail(1, "%s needs a value after it.", args[i-1])
			}
			return args[i]
		}
		switch a := args[i]; {
		case a == "--yes" || a == "-y":
			f.yes = true
		case a == "--dry-run":
			f.dryRun = true
		case a == "--json":
			f.asJSON = true
		case !strings.HasPrefix(a, "-") && command != "install" && command != "uninstall":
			f.words = append(f.words, a)
		case !slices.Contains(strings.FieldsFunc(options[command], func(r rune) bool { return r == ' ' || r == ',' }), a) || a[0] != '-':
			extra := ""
			if options[command] != "" {
				extra = ", " + options[command]
			}
			fail(1, "use-profile %s doesn't know %q. It takes --yes, --dry-run, --json%s.", command, a, extra)
		case a == "--replace-wrapper":
			f.replaceWrapper = true
		case a == "--separate":
			f.separate = true
		case a == "--all":
			f.all = true
		case a == "--delete":
			f.delete = true
		case a == "--color":
			f.color = value()
		case a == "--from":
			f.from = value()
		case a == "--skip":
			f.skip[value()] = true
		case a == "--label":
			name, label, ok := strings.Cut(value(), "=")
			if label = strings.TrimSpace(label); !ok || label == "" {
				fail(1, "Write it as --label <name>=<label>, for example --label work=\"Acme Inc\"")
			}
			f.labels[name] = label
		}
	}
	if f.asJSON && !f.yes && !f.dryRun && (command == "install" || command == "uninstall" || f.delete) {
		fail(1, "--json can't ask questions. Add --dry-run to see the changes, or --yes to make them.")
	}
	return f
}

func onlyMac() {
	if holdsHome(settings) {
		fail(1, "USE_PROFILE_HOME can't be your home folder or one above it.")
	}
	if runtime.GOOS != "darwin" {
		fail(1, "use-profile can only set up a Mac for now.")
	}
}

// ask reads one answer from the person. No answer possible (closed input) counts as empty.
func ask(question string) string {
	fmt.Print(question)
	return readLine(os.Stdin)
}

func (s *setup) finish(f setupFlags, question string) {
	if s.Notes == nil {
		s.Notes = []string{}
	}
	if s.Next == nil {
		s.Next = []string{}
	}
	if s.Changes == nil {
		s.Changes = []string{}
	}
	if !f.asJSON && len(s.changes) > 0 {
		fmt.Println("\n" + bold("Changes:"))
		for _, text := range s.Changes {
			fmt.Println("  • " + text)
		}
	}
	if !f.asJSON && len(s.Notes) > 0 {
		fmt.Println("\n" + bold("Good to know:"))
		for _, n := range s.Notes {
			fmt.Println("  • " + n)
		}
	}
	if f.dryRun || len(s.changes) == 0 {
		return
	}
	if !f.yes {
		if answer := strings.ToLower(ask("\n" + bold(question) + " [y/N] ")); answer != "y" && answer != "yes" {
			fail(1, "\nNothing changed.")
		}
	}
	for _, c := range s.changes {
		if err := c.do(); err != nil {
			fail(1, "use-profile: stopped at \"%s\": %v\nIt is safe to run the same command again.", c.text, err)
		}
	}
	s.Applied = true
}

func (s *setup) report(f setupFlags, done, nothing string) {
	switch {
	case f.asJSON:
		printJSON(s)
		return
	case f.dryRun && len(s.changes) > 0:
		fmt.Println("\nThis was a dry run. Nothing changed.")
		return
	case len(s.changes) == 0:
		fmt.Println("\n" + nothing)
		return
	}
	fmt.Println("\n" + bold(done))
	for i, n := range s.Next {
		fmt.Printf("  %d. %s\n", i+1, n)
	}
}

func savedConfig() *config {
	if _, err := os.Stat(configPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return loadConfig()
}

func cmdInstall(args []string) {
	onlyMac()
	f := readSetupFlags("install", args)
	rec := record{}
	readJSON(recordPath, &rec)
	before := fmt.Sprintf("%+v", rec)
	cfg := savedConfig()
	s := &setup{Accounts: findAccounts(cfg)}
	if !f.asJSON {
		fmt.Printf("Found %s on this Mac:\n%s\n", plural(len(s.Accounts), "Claude account folder", "Claude account folders"), listAccounts(s.Accounts))
	}

	dirs, more := []string{}, []created{}
	if cfg == nil {
		known := s.Accounts
		s.chooseAccounts(f)
		rules, main := []folderRule{}, s.Accounts[0]
		for _, a := range s.Accounts {
			dirs = append(dirs, expand(a.Folder))
		}
		if f.person() {
			more, rules = askProfiles(s.Accounts, known)
			for _, c := range more {
				s.Accounts = append(s.Accounts, c.found)
				if !c.isNew {
					dirs = append(dirs, expand(c.Folder))
					continue
				}
				s.will(fmt.Sprintf("Create the profile %s, in %s. It shares history, skills and settings with %s", paint(c.color, c.Label), c.color, main.Label), func() error {
					return share(expand(main.Folder), expand(c.Folder))
				})
			}
		}
		others := main.Name
		if f.person() && len(s.Accounts) > 1 {
			others = askDefault(s.Accounts)
		}
		names := []string{}
		for _, a := range s.Accounts {
			name := a.Label
			if a.Name != strings.ToLower(a.Label) {
				name += " (type " + a.Name + ")"
			}
			names = append(names, name)
		}
		accounts := s.Accounts
		s.will("Save your profiles: "+strings.Join(names, ", "), func() error { return newConfig(accounts, others, rules) })
		for _, r := range rules {
			s.Changes = append(s.Changes, "Use "+labelOf(accounts, r.Profile)+" by default in "+r.Path)
		}
		if len(accounts) > 1 {
			s.Changes = append(s.Changes, "Make "+labelOf(accounts, others)+" the default profile")
		}
	} else {
		if len(f.labels)+len(f.skip) > 0 {
			fail(1, "Your profiles are already set up, so --label and --skip do nothing now. Edit them in %s.", tilde(configPath))
		}
		for _, name := range cfg.Profiles.keys {
			dirs = append(dirs, cfg.profile(name).ConfigDir)
		}
		for _, a := range s.Accounts {
			if !a.Added {
				s.Notes = append(s.Notes, fmt.Sprintf("%s (%s) has no profile in use-profile.", a.Folder, or(a.Email, "never signed in")))
			}
		}
	}

	s.copyProgram()
	backup := filepath.Join(settings, "backups", time.Now().Format("2006-01-02-150405"))
	s.linkPlugin(dirs, &rec)
	s.addZsh(&rec, backup)
	s.setVSCode(f, &rec, backup)
	if after := fmt.Sprintf("%+v", rec); after != before {
		// First, so uninstall knows what to undo even if install is cut short.
		s.changes = slices.Insert(s.changes, 0, change{"Remember what changes", func() error { writeJSON(recordPath, rec); return nil }})
	}

	s.Next = []string{
		"In VS Code, press Cmd+Shift+P and run \"Developer: Reload Window\". The profile shows above the message box in every Claude tab.",
		"Open a new terminal. Type use-profile there to see which profile it uses.",
		"To switch profile: type " + bold("/use-profile") + " in a Claude tab, or " + bold("use-profile <name>") + " in a terminal.",
	}
	done := "Done. Next:"
	if cfg != nil && !slices.ContainsFunc(s.Changes, func(c string) bool { return strings.HasPrefix(c, vscodeChange) }) {
		s.Next, done = nil, "Done. Open tabs keep running as they are; new tabs and terminals use this version."
	}
	if len(more) > 0 {
		s.Next = append(s.Next, "To change a profile's color: "+bold("use-profile color "+more[0].Name+" "+anotherColor(more[0].color))+". The colors are "+colorNames()+".")
	}
	if len(s.Accounts) == 1 && cfg == nil {
		s.Next = append(s.Next, "To create another profile: "+bold("use-profile add work"))
	}
	if len(s.backedUp) > 0 {
		s.Notes = append(s.Notes, "use-profile keeps a backup of "+strings.Join(s.backedUp, " and ")+" from before it changes them. To undo all of this: "+bold("use-profile uninstall"))
	}
	s.finish(f, "Make these changes?")
	for _, c := range more {
		if c.isNew {
			loadConfig().offerSignIn(c.Name)
		}
	}
	s.report(f, done, "Already set up. Nothing to change.")
}

// chooseAccounts settles which found accounts are used and what they are called.
func (s *setup) chooseAccounts(f setupFlags) {
	for name := range f.labels {
		if !slices.ContainsFunc(s.Accounts, func(a found) bool { return a.Name == name }) {
			fail(1, "--label %s: no account found with that name. Run: use-profile find", name)
		}
	}
	for name := range f.skip {
		if !slices.ContainsFunc(s.Accounts, func(a found) bool { return a.Name == name }) {
			fail(1, "--skip %s: no account found with that name. Run: use-profile find", name)
		}
	}
	asking := !f.yes && !f.dryRun
	if asking {
		fmt.Println("\nWhat should each one be called? Press Enter to keep the name, type a new one, or type - to leave it out.")
	}
	chosen, taken := []found{}, map[string]bool{}
	for _, a := range s.Accounts {
		if f.skip[a.Name] {
			continue
		}
		if label := f.labels[a.Name]; label != "" {
			a.Label = label
		} else if asking {
			answer := ask(fmt.Sprintf("  %s (%s): ", a.Label, or(a.Email, a.Folder)))
			if answer == "-" {
				continue
			}
			a.Label = or(answer, a.Label)
		}
		a.Name = freeName(slug(a.Label), taken)
		taken[a.Name] = true
		chosen = append(chosen, a)
	}
	if len(chosen) == 0 {
		fail(1, "\nNo accounts left to set up. Nothing changed.")
	}
	s.Accounts = chosen
}

func labelOf(accounts []found, name string) string {
	return accounts[slices.IndexFunc(accounts, func(a found) bool { return a.Name == name })].Label
}

func newConfig(accounts []found, others string, rules []folderRule) error {
	profiles, all := ordered[*ordered[string]]{}, ordered[json.RawMessage]{}
	for i, a := range accounts {
		o := &ordered[string]{}
		o.set("label", a.Label)
		o.set("configDir", a.Folder)
		o.set("color", colorOrder[i%len(colorOrder)])
		profiles.set(a.Name, o)
	}
	all.set("defaultProfile", raw(others))
	all.set("profiles", raw(&profiles))
	all.set("folders", raw(rules))
	all.set("tools", json.RawMessage("{}"))
	all.set("sharedMcpServers", json.RawMessage("{}"))
	writeJSON(configPath, &all)
	return nil
}

// copyProgram puts this program, its plugin and its terminal part in ~/.use-profile, so nothing depends on where it was downloaded.
func (s *setup) copyProgram() {
	me, err := os.Executable()
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	program, err := os.ReadFile(realpath(me))
	if err != nil {
		fail(1, "use-profile: %v", err)
	}
	type file struct {
		path string
		data []byte
		mode os.FileMode
	}
	stale := []file{}
	check := func(path string, data []byte, mode os.FileMode) {
		if saved, err := os.ReadFile(path); err != nil || !bytes.Equal(saved, data) {
			stale = append(stale, file{path, data, mode})
		}
	}
	check(ownProgram, program, 0o755) // first: the plugin and the terminal part call it
	fs.WalkDir(shipped, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := shipped.ReadFile(path)
		if err != nil {
			fail(1, "use-profile: %v", err)
		}
		if rest, ok := strings.CutPrefix(path, "plugin/"); ok {
			check(filepath.Join(ownPlugin, filepath.FromSlash(rest)), data, 0o644)
		} else {
			check(ownZsh, data, 0o644)
		}
		return nil
	})
	if info, err := os.Stat(settings); err == nil && info.Mode().Perm()&0o077 != 0 {
		s.will("Make "+tilde(settings)+" readable by you only", func() error { return os.Chmod(settings, 0o700) })
	}
	if len(stale) > 0 {
		s.will("Put use-profile's own files in "+tilde(settings), func() error {
			for _, f := range stale {
				if err := writeFile(f.path, f.data, f.mode); err != nil {
					return err
				}
			}
			return nil
		})
	}
}

// linkPlugin adds the plugin to each account's skills folder. Accounts that share one folder get one link.
func (s *setup) linkPlugin(configDirs []string, rec *record) {
	seen := map[string]bool{}
	for _, dir := range configDirs {
		link := filepath.Join(realpath(filepath.Join(dir, "skills")), "use-profile")
		if seen[link] {
			continue
		}
		seen[link] = true
		if to, err := os.Readlink(link); err == nil && realpath(to) == realpath(ownPlugin) {
			continue
		}
		if _, err := os.Lstat(link); err == nil {
			fail(1, "use-profile: %s already exists and isn't ours. Move it away, then run install again.", tilde(link))
		}
		if !slices.Contains(rec.Links, link) {
			rec.Links = append(rec.Links, link)
		}
		s.will("Show the profile's name in Claude and add /use-profile (a small plugin in "+tilde(link)+")", func() error {
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				return err
			}
			return os.Symlink(ownPlugin, link)
		})
	}
}

func zshrcPath() string {
	return realpath(filepath.Join(or(os.Getenv("ZDOTDIR"), home), ".zshrc")) // a dotfiles link stays a link
}

func (s *setup) addZsh(rec *record, backup string) {
	path := zshrcPath()
	data, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		fail(1, "use-profile: %v", err)
	}
	if missing && !strings.HasSuffix(os.Getenv("SHELL"), "zsh") {
		s.Notes = append(s.Notes, "Your terminal doesn't use zsh, so profiles work in VS Code only for now.")
		return
	}
	if hasZshLine(string(data)) {
		return
	}
	added := fmt.Sprintf("[[ ! -f %[1]s ]] || source %[1]s%[2]s\n", shQuote(ownZsh), zshNote)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		added = "\n" + added
	}
	rec.ZshrcAdded, rec.CreatedZshrc = added, missing
	if !missing {
		s.backedUp = append(s.backedUp, tilde(path))
	}
	s.will("Open each terminal on the right profile (adds one line to "+tilde(path)+")", func() error {
		return editUserFile(path, backup, func(old string) (string, error) { return old + added, nil })
	})
}

func hasZshLine(zshrc string) bool {
	for line := range strings.Lines(zshrc) {
		if strings.HasSuffix(strings.TrimRight(line, "\r\n"), zshNote) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			return true
		}
	}
	return false
}

func (s *setup) setVSCode(f setupFlags, rec *record, backup string) {
	if _, err := os.Stat(vscodeFolder); err != nil {
		s.Notes = append(s.Notes, "VS Code isn't on this Mac, so only terminals are set up. Run install again after you add it.")
		return
	}
	path := realpath(filepath.Join(vscodeFolder, "settings.json"))
	data, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		fail(1, "use-profile: %v", err)
	}
	now, err := getKey(string(data), wrapperKey)
	if err != nil {
		fail(1, "use-profile: can't read VS Code's settings (%s): %v. Fix that file, then run install again.", tilde(path), err)
	}
	if now == ownProgram {
		return
	}
	if now != "" && !f.replaceWrapper {
		problem := anotherWrapper + now + "."
		if f.checking {
			s.will(problem, nil)
			return
		}
		if f.yes || f.dryRun {
			fail(1, "%s\nuse-profile can't work next to it. To replace it, add --replace-wrapper. Uninstalling puts it back.", problem)
		}
		if answer := strings.ToLower(ask("\n" + problem + "\nReplace it? Uninstalling puts it back. [y/N] ")); answer != "y" && answer != "yes" {
			fail(1, "\nNothing changed.")
		}
	}
	text := vscodeChange + " (changes one VS Code setting)"
	if !missing {
		s.backedUp = append(s.backedUp, "VS Code's settings")
	}
	if now != "" {
		text += ", in place of " + tilde(now)
	}
	rec.PreviousWrapper, rec.CreatedVSCode = now, missing
	s.will(text, func() error {
		return editUserFile(path, backup, func(old string) (string, error) { return setKey(old, wrapperKey, ownProgram) })
	})
}

// editUserFile keeps a copy of someone's own file, then swaps the new version in whole with the same permissions.
func editUserFile(path, backup string, edit func(string) (string, error)) error {
	old, err := os.ReadFile(path)
	mode := os.FileMode(0o644)
	if err == nil {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
		if err := writeFile(filepath.Join(backup, strings.TrimPrefix(filepath.Base(path), ".")), old, 0o600); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, err := edit(string(old))
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.use-profile-%d", path, os.Getpid()) // beside it: a rename only works on the same disk
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(tmp, mode), os.Rename(tmp, path)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func cmdUninstall(args []string) {
	onlyMac()
	f := readSetupFlags("uninstall", args)
	rec := record{}
	readJSON(recordPath, &rec)
	s := &setup{Accounts: []found{}}
	if cfg := savedConfig(); cfg != nil {
		for _, a := range findAccounts(cfg) {
			if a.Added {
				s.Accounts = append(s.Accounts, a)
			}
		}
	}
	backup := filepath.Join(settings, "backups", time.Now().Format("2006-01-02-150405")+"-uninstall")

	// VS Code first: it must never point at a program that is gone.
	vscode := realpath(filepath.Join(vscodeFolder, "settings.json"))
	if data, err := os.ReadFile(vscode); err == nil {
		now, err := getKey(string(data), wrapperKey)
		if err != nil {
			fail(1, "use-profile: can't read VS Code's settings (%s): %v. Fix that file, then run uninstall again.", tilde(vscode), err)
		}
		if now == ownProgram {
			text := "Take use-profile out of VS Code's settings"
			if rec.PreviousWrapper != "" {
				text += " and put back " + tilde(rec.PreviousWrapper)
			}
			s.will(text, func() error {
				err := editUserFile(vscode, backup, func(old string) (string, error) {
					if rec.PreviousWrapper != "" {
						return setKey(old, wrapperKey, rec.PreviousWrapper)
					}
					return removeKey(old, wrapperKey)
				})
				return errors.Join(err, removeIfEmpty(vscode, rec.CreatedVSCode, "{}"))
			})
		}
	}
	zshrc := zshrcPath()
	if data, err := os.ReadFile(zshrc); err == nil && hasZshLine(string(data)) {
		s.will("Take the use-profile line out of "+tilde(zshrc), func() error {
			err := editUserFile(zshrc, backup, func(old string) (string, error) { return withoutZshLine(old, rec.ZshrcAdded), nil })
			return errors.Join(err, removeIfEmpty(zshrc, rec.CreatedZshrc, ""))
		})
	}
	for _, link := range rec.Links {
		if to, err := os.Readlink(link); err == nil && realpath(to) == realpath(ownPlugin) {
			s.will("Remove the Claude plugin: "+tilde(link), func() error { return os.Remove(link) })
		}
	}
	parts := []string{ownPlugin, ownZsh, shimsDir, runDir, recordPath, filepath.Dir(ownProgram)}
	if slices.ContainsFunc(parts, func(p string) bool { _, err := os.Lstat(p); return err == nil }) {
		s.will("Delete the program's own files in "+tilde(settings), func() error {
			for _, p := range parts {
				if err := os.RemoveAll(p); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if len(s.Accounts) > 0 {
		folders := []string{}
		for _, a := range s.Accounts {
			folders = append(folders, a.Folder)
		}
		s.Notes = append(s.Notes, "Your accounts and their logins stay where they are: "+strings.Join(folders, ", ")+".")
	}
	hasList := slices.ContainsFunc(ownLists, func(p string) bool { _, err := os.Lstat(p); return err == nil })
	if hasList && f.all {
		s.will("Delete your profile list, folder rules and backups in "+tilde(settings), deleteLists)
	} else if hasList && (f.yes || f.dryRun) {
		s.Notes = append(s.Notes, "Your profile list, folder rules and backups stay in "+tilde(settings)+". To delete them too, add --all.")
	}
	s.Next = []string{
		"In VS Code, press Cmd+Shift+P and run \"Developer: Reload Window\".",
		"Close the terminals that are open now.",
	}
	s.finish(f, "Uninstall?")
	if hasList && !f.all && !f.yes && !f.dryRun {
		answer := strings.ToLower(ask("\nAlso delete your profile list, folder rules and backups? Your Claude accounts and logins stay. [y/N] "))
		if answer == "y" || answer == "yes" {
			if err := deleteLists(); err != nil {
				fail(1, "use-profile: %v", err)
			}
			fmt.Println("Deleted.")
		} else {
			fmt.Println("Kept in " + tilde(settings) + ", for when you install again.")
		}
	}
	s.report(f, "Uninstalled. Next:", "use-profile isn't set up here. Nothing to remove.")
}

// ownLists is what uninstall keeps unless asked: everything else in ~/.use-profile comes back with the next install.
var ownLists = []string{configPath, choicesPath, filepath.Join(settings, "backups")}

func deleteLists() error {
	for _, p := range ownLists {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	os.Remove(settings) // only goes when nothing else is in it
	return nil
}

func withoutZshLine(zshrc, added string) string {
	if rest, ok := strings.CutSuffix(zshrc, added); ok && added != "" {
		return rest // nothing came after it, so the file gets back its exact old ending
	}
	var b strings.Builder
	for line := range strings.Lines(zshrc) {
		if !hasZshLine(line) {
			b.WriteString(line)
		}
	}
	return b.String()
}

// removeIfEmpty deletes a file that install created, if nobody has put anything else in it since.
func removeIfEmpty(path string, created bool, empty string) error {
	if data, err := os.ReadFile(path); created && err == nil && strings.TrimSpace(string(data)) == empty {
		return os.Remove(path)
	}
	return nil
}

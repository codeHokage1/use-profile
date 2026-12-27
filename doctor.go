package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	version = "0.1.4"
	formula = "codeHokage1/tap/use-profile"
	website = "https://github.com/codeHokage1/use-profile"

	// Through the terminal, because macOS blocks unsigned programs that a browser downloaded.
	download = "d=$(mktemp -d) && curl -fsSL " + website + "/releases/latest/download/use-profile-mac-$(uname -m).tar.gz | tar -xz -C \"$d\" && \"$d/use-profile\" install"
)

//go:embed guide.md
var guide string

func cmdGuide([]string) { fmt.Print(guide) }

func cmdVersion([]string) { fmt.Println("use-profile " + version) }

type finding struct {
	OK   bool   `json:"ok"`
	Text string `json:"text"`
	Fix  string `json:"fix,omitempty"`
}

// cmdDoctor checks every part and says how to fix what is wrong. It changes nothing.
func cmdDoctor(args []string) {
	onlyMac()
	asJSON, _ := takeFlag("--json", args)
	findings := []finding{}
	ok := func(format string, a ...any) {
		findings = append(findings, finding{OK: true, Text: fmt.Sprintf(format, a...)})
	}
	bad := func(fix, format string, a ...any) {
		findings = append(findings, finding{Text: fmt.Sprintf(format, a...), Fix: fix})
	}

	cfg := savedConfig()
	if cfg == nil {
		bad("use-profile install", "use-profile isn't set up yet")
	} else {
		// What install would still change is exactly what is broken.
		s, rec := &setup{}, record{}
		readJSON(recordPath, &rec)
		dirs := []string{}
		for _, name := range cfg.Profiles.keys {
			dirs = append(dirs, cfg.profile(name).ConfigDir)
		}
		s.copyProgram()
		s.linkPlugin(dirs, &rec)
		s.addZsh(&rec, "")
		s.setVSCode(setupFlags{checking: true}, &rec, "")
		for _, text := range s.Changes {
			fix := "use-profile install"
			if strings.HasPrefix(text, anotherWrapper) {
				fix += " --replace-wrapper"
			}
			bad(fix, "Not in place: %s", text)
		}
		for _, note := range s.Notes {
			ok("%s", note)
		}
		if len(s.changes) == 0 {
			ok("The program, the Claude plugin, the terminal part and the VS Code setting are in place (version %s)", version)
		}
		cfg.checkAccounts(ok, bad)
	}
	if newest := brewVersion(); newest != "" && newest != version {
		bad("use-profile update", "Homebrew has %s, but tabs and terminals run %s", newest, version)
	}
	for _, v := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if os.Getenv(v) != "" {
			bad("Remove it from your shell's startup file, or use it only where you need it", "%s is set, so Claude may use that key instead of the profile's account", v)
		}
	}

	problems := 0
	for _, f := range findings {
		if !f.OK {
			problems++
		}
	}
	if asJSON {
		printJSON(map[string]any{"ok": problems == 0, "findings": findings})
	} else {
		for _, f := range findings {
			if f.OK {
				fmt.Println(good + " " + f.Text)
			} else {
				fmt.Printf("%s %s\n    → %s\n", wrong, f.Text, bold(f.Fix))
			}
		}
		if problems == 0 {
			fmt.Println("\nEverything is fine.")
		} else {
			fmt.Printf("\n%s to fix.\n", plural(problems, "thing", "things"))
		}
	}
	if problems > 0 {
		os.Exit(1)
	}
}

func (cfg *config) checkAccounts(ok func(string, ...any), bad func(string, string, ...any)) {
	if !cfg.Profiles.has(cfg.DefaultProfile) {
		bad("Set it to one of: "+strings.Join(cfg.Profiles.keys, ", "), "defaultProfile in %s is %q, which isn't a profile", tilde(configPath), cfg.DefaultProfile)
	}
	for _, name := range cfg.Profiles.keys {
		p := cfg.profile(name)
		if reserved(name) {
			bad(fmt.Sprintf("use-profile rename %s <new name>", name), "%s has the same name as a use-profile command", p.painted())
		}
		email := p.claudeState().account().Email
		_, signedIn := p.login()
		switch {
		case email != "" && signedIn:
			ok("%s: signed in as %s", p.painted(), email)
		default:
			bad(signInLater(name), "%s: not signed in", p.painted())
		}
	}
	for _, r := range cfg.Folders {
		if !cfg.Profiles.has(r.Profile) {
			bad("use-profile folder "+shellPath(r.Path)+" <profile>", "%s is set to %s, which isn't a profile", tilde(r.Path), r.Profile)
		} else if _, err := os.Stat(r.Path); err != nil {
			bad(fmt.Sprintf("Delete its entry under \"folders\" in %s", tilde(configPath)), "%s has a rule, but the folder is gone", tilde(r.Path))
		}
	}
}

// brewProgram is where Homebrew keeps its copy of use-profile, or "" when it isn't installed that way.
func brewProgram() (brew, program string) {
	for _, brew := range []string{which("brew", os.Getenv("PATH")), "/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if brew == "" {
			continue
		}
		program := filepath.Join(filepath.Dir(brew), "use-profile")
		if _, err := os.Stat(program); err == nil {
			return brew, program
		}
	}
	return "", ""
}

func brewVersion() string {
	_, program := brewProgram()
	if program == "" {
		return ""
	}
	out, _ := exec.Command(program, "version").Output()
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "use-profile ")
}

func cmdUpdate([]string) {
	onlyMac()
	brew, program := brewProgram()
	if brew == "" {
		fail(1, "This copy didn't come from Homebrew. To get the newest one, run:\n  %s", download)
	}
	step := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fail(1, "use-profile: the update stopped (%v). Your current version still works.", err)
		}
	}
	step(brew, "upgrade", formula)
	step(program, "install", "--yes") // the new version puts its own parts in place
}

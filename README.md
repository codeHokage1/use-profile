# use-profile

**Use different Claude accounts, connectors and tool logins side by side, in any VS Code tab or terminal.**

[![tests](https://github.com/codeHokage1/use-profile/actions/workflows/test.yml/badge.svg)](https://github.com/codeHokage1/use-profile/actions/workflows/test.yml)

![Two Claude tabs in VS Code, one on the Acme profile and one on Personal](docs/vscode.gif)

Have a personal Claude account and one for work? Or one per client? With use-profile, one tab can be on your work account while the next one is on your personal account, at the same time.

- **VS Code and terminals.** Claude shows the profile's name above the message box in both. In a terminal, type `use-profile` to see it any time.
- **Switching never moves an open tab.** Only new tabs change.
- **Folders pick their profile.** Say `~/code/acme` is work, and every tab and terminal there starts on work.
- **Logins and connectors stay apart.** History, skills and settings are shared between your profiles, unless you ask for a separate one.
- **Tool logins too, if you want.** Give a profile its own login for command-line tools (e.g. GitHub, Railway), so a command you run for one client doesn't use another client's login. A terminal tells you once when those logins change.

![A terminal that changes profile and tool logins when you enter a client's folder](docs/terminal.gif)

Mac only for now. Not affiliated with Anthropic.

### Why not do it by hand?
You can keep a second account in a terminal with [a folder and a shortcut](https://code.claude.com/docs/en/authentication#log-in-with-multiple-accounts). use-profile adds what that leaves out:

- VS Code tabs, where Claude's own settings can't pick an account per folder
- the right profile by folder, without remembering which shortcut to type
- shared history, skills and settings, and separate tool logins

## Install

```
brew install codeHokage1/tap/use-profile
use-profile install
```

Homebrew may ask if you trust this formula, because it isn't in Homebrew's own list. Type `y` to continue.

`install` finds the Claude accounts already on your Mac. It then asks if you want another profile, which folder should use it, and which profile all other folders use. Press Enter to skip any question. It lists every change and asks before it makes them. Accounts you are signed in to stay signed in.

After that it offers to sign in to each new profile in your browser. Then reload VS Code (Cmd+Shift+P, "Developer: Reload Window") and open a new terminal.

No Homebrew? This downloads the newest version and starts the same setup. Run it again to update.

```
d=$(mktemp -d) && curl -fsSL https://github.com/codeHokage1/use-profile/releases/latest/download/use-profile-mac-$(uname -m).tar.gz | tar -xz -C "$d" && "$d/use-profile" install
```

### Let your AI set it up

Paste this into Claude Code, or any AI that can run commands on your Mac:

> Set up use-profile on this Mac for me. Install it with `brew install codeHokage1/tap/use-profile`, then run `use-profile guide` and follow those instructions. Ask me which accounts and folders to use. Never ask me for a password or key.

## Everyday use

A profile holds one Claude account and, if you want, its own tool logins (e.g. GitHub, Railway). You give it a name, like `work`, and sign in to it once.

| To | In a terminal | In a Claude tab in VS Code |
|---|---|---|
| Create a profile for a Claude account | `use-profile add work` | `/use-profile add work` |
| Switch to another profile | `use-profile work` (this terminal only) | `/use-profile` (new tabs in this folder) |
| See your profiles, their accounts and folders | `use-profile list` | `/use-profile list` |
| Set the default profile for a folder | `use-profile folder ~/code/acme work` | `/use-profile folder work` (the folder you're in) |
| Set the default profile for all other folders | `use-profile folder all work` | `/use-profile folder all work` |
| Rename a profile | `use-profile rename work "Acme"` | `/use-profile rename work "Acme"` |
| Change the color of a profile's name in Claude (VS Code tab or terminal) | `use-profile color work purple` | `/use-profile color work purple` |
| See connectors and tool logins | `use-profile status` | `/use-profile-status` |
| Give a profile its own tool login | `use-profile login github` | |
| Find out what is wrong | `use-profile doctor` | |
| Update | `use-profile update` | |
| Remove a profile (your Claude account stays) | `use-profile remove work` | |

`use-profile add` offers to sign in right away. To do it later, run `use-profile work` and then `use-profile login claude` in a terminal, or switch to the profile in a Claude tab, open a new tab and sign in there.

To rename a profile, first close the Claude tabs and terminals that are open on it.

## Tool logins

- `use-profile login` knows GitHub, Railway, Render, Cloudflare and Google Cloud so far. You can add another tool by hand under `tools` in `~/.use-profile/config.json`: [see an example](examples/config.json).
- On your main profile, it changes the login your whole computer uses, just like the tool's own login command.
- A profile set to have its own GitHub login can't use `gh` until you run `use-profile login github` on it, so it never borrows another profile's.
- **`git push` is separate.** It uses your computer's own SSH key or Git login on every profile, unless you told Git to use `gh` for logins (`gh auth setup-git`). The name and email on your commits don't change either.

## What it changes on your Mac

| What | Why |
|---|---|
| `~/.use-profile/` | the program, your list of profiles, and copies of the files below from before the change |
| VS Code's `settings.json`, one setting (`claudeCode.claudeProcessWrapper`) | VS Code starts Claude through use-profile |
| `~/.zshrc`, one line at the end | terminals follow the folder's profile |
| `skills/use-profile` in your Claude folder | the profile's name above the message box, and `/use-profile` |

Each extra profile is a folder like `~/.claude-work`.

## Uninstall

```
use-profile uninstall
brew uninstall use-profile
```

Skip the second line if you didn't use Homebrew.
This puts your VS Code settings and `.zshrc` back. Your accounts, logins and history stay. It asks whether to also delete your profile list, folder rules and backups; keep them if you might install again.

## Limits

- A saved conversation reopens on the profile it was started with.
- If two accounts are in the same Claude folder, only the one signed in last is there. Add the other with `use-profile add` and sign in once.
- Two Claude Console (pay-per-use) sign-ins only stay apart if you pick "Create an API key" when signing in. Claude Code keeps the other kind [outside the profile's folder](https://code.claude.com/docs/en/authentication).
- If you set `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` or `CLAUDE_CODE_OAUTH_TOKEN` yourself, use-profile leaves it alone, and Claude may use it on every profile. `use-profile doctor` warns you.
- Terminals need zsh, which is what Macs use. With another shell, only VS Code is set up.

## Security

- Your Claude logins and tool keys stay in the Mac's Keychain. Claude Code does the signing in; use-profile only looks at whether you are signed in.
- The program has no network code and sends nothing anywhere. `update` runs Homebrew, and `status` runs each tool's own "who am I" command; those may go online.
- **It prevents mix-ups. It isn't a wall between profiles:** any program you run can read what your Mac user can read.

[SECURITY.md](SECURITY.md) has the details and how to report a problem privately.

## License

MIT

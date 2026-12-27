# use-profile

**Use different Claude accounts, connectors and tool logins side by side, in any VS Code tab or terminal.**

Have a personal Claude account and one for work? Or one per client? Claude Code keeps one login at a time, so switching means signing out and in again, everywhere. With use-profile, one tab can be on your work account while the next one is on your personal account, at the same time.

- **VS Code and terminals.** Claude shows the account's name above the message box in both. In a terminal, type `use-profile` to see it any time.
- **Switching never moves an open tab.** Only new tabs change.
- **Folders pick their account.** Say `~/code/acme` is work, and every tab and terminal there starts on work.
- **Logins and connectors stay apart.** History, skills and settings are shared between your accounts, unless you ask for a separate one.
- **Tool logins too, if you want.** Give an account its own login for command-line tools (e.g. GitHub, Railway), so a deploy never goes out under the wrong client. A terminal tells you once when those logins change.

Mac only for now. Not affiliated with Anthropic.

## Install

```
brew install codeHokage1/tap/use-profile
use-profile install
```

`install` finds the Claude accounts already on your Mac, lists every change, and asks before it makes them. Accounts you are signed in to stay signed in. Then reload VS Code (Cmd+Shift+P, "Developer: Reload Window") and open a new terminal.

No Homebrew? This downloads the newest version and starts the same setup. Run it again to update.

```
d=$(mktemp -d) && curl -fsSL https://github.com/codeHokage1/use-profile/releases/latest/download/use-profile-mac-$(uname -m).tar.gz | tar -xz -C "$d" && "$d/use-profile" install
```

### Let your AI set it up

Paste this into Claude Code, or any AI that can run commands on your Mac:

> Set up use-profile on this Mac for me. Install it with `brew install codeHokage1/tap/use-profile`, then run `use-profile guide` and follow those instructions. Ask me which accounts and folders to use. Never ask me for a password or key.

## Everyday use

| To | In a terminal | In a Claude tab |
|---|---|---|
| Switch account | `use-profile work` (this terminal only) | `/use-profile` (new tabs in this folder) |
| Add an account | `use-profile add work` | `/use-profile add work` |
| Set a folder's account | `use-profile folder ~/code/acme work` | `/use-profile folder work` |
| Change a color | `use-profile color work purple` | `/use-profile color work purple` |
| See connectors and tool logins | `use-profile status` | `/use-profile-status` |
| Give an account its own tool login | `use-profile login github` | |
| Find out what is wrong | `use-profile doctor` | |
| Update | `use-profile update` | |
| Remove an account | `use-profile remove work` | |

After you add an account, open a new tab on it and sign in there once.

## What it changes on your Mac

| What | Why |
|---|---|
| `~/.use-profile/` | the program, your list of accounts, and copies of the files below from before the change |
| VS Code's `settings.json`, one setting (`claudeCode.claudeProcessWrapper`) | VS Code starts Claude through use-profile |
| `~/.zshrc`, one line at the end | terminals follow the folder's account |
| `skills/use-profile` in your Claude folder | the account name above the message box, and `/use-profile` |

Each extra account is a folder like `~/.claude-work`.

**Your logins.** Claude Code does the signing in and keeps its login where it always does, in the Mac's Keychain. use-profile only looks at whether there is one. Tool keys you give to `use-profile login` are kept in the Keychain. The program has no network code and sends nothing anywhere. `status` runs each tool's own "who am I" command, and those may go online.

## Uninstall

```
use-profile uninstall
brew uninstall use-profile
```

Skip the second line if you didn't use Homebrew.
This puts your VS Code settings and `.zshrc` back. Your accounts, logins and history stay. It asks whether to also delete your account list, folder rules and backups; keep them if you might install again.

## Good to know

- A saved conversation reopens on the account it was started with.
- If two accounts are in the same Claude folder, only the one signed in last is there. Add the other with `use-profile add` and sign in once.
- `use-profile login` on your main account changes the login your whole computer uses, just like the tool's own login command.
- `use-profile login` knows GitHub, Railway, Render, Cloudflare and Google Cloud so far. You can add another tool by hand under `tools` in `~/.use-profile/config.json`: [see an example](examples/config.json).
- Two Claude Console (pay-per-use) sign-ins only stay apart if you pick "Create an API key" when signing in. Claude Code keeps the other kind [outside the account's folder](https://code.claude.com/docs/en/authentication).
- use-profile prevents mix-ups. It isn't a wall between accounts: any program you run can read what your Mac user can read.
- An account set to have its own GitHub login can't use `gh` until you run `use-profile login github` on it, so it never borrows another account's.
- `git push` is separate. It uses your computer's own SSH key or Git login on every account, unless you told Git to use `gh` for logins (`gh auth setup-git`). The name and email on your commits don't change either.
- If you set `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` or `CLAUDE_CODE_OAUTH_TOKEN` yourself, use-profile leaves it alone, and Claude may use it on every account. `use-profile doctor` warns you.
- Terminals need zsh, which is what Macs use. With another shell, only VS Code is set up.

## Build and test

```
go build -o dist/use-profile .
tests/run.sh
```

Needs Go 1.24 or newer and Claude Code. The tests use a throwaway home folder and a pretend Keychain, so they never touch your accounts.

## License

MIT

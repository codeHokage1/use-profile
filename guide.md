# Setting up use-profile for someone

You are an AI helping a person set up use-profile on their Mac. It lets them use different Claude accounts, connectors and tool logins side by side, in any VS Code tab or terminal. Run the commands yourself, except where this says the person does it.

`use-profile guide` prints this text for the version that is installed.

## Rules
- Never ask for a password, token or API key, and never let one be typed in the chat. The person types those in their own terminal, where the input is hidden.
- Signing in to Claude, reloading VS Code and opening a new terminal are always done by the person. Say exactly what to do, then wait.
- Show what will change before you change it, by adding `--dry-run`. `install`, `uninstall` and `remove --delete` ask first, and `--yes` answers for the person. `add`, `folder`, `rename`, `color` and a plain `remove` act straight away.
- Never use `remove --delete`, `uninstall --all` or `install --replace-wrapper` unless the person clearly asked for that.
- Every error says which command to run next. Follow it. If you are stuck, run `use-profile doctor`.

## 1. Get the program
Check with `use-profile version`. If it is missing:

```
brew install codeHokage1/tap/use-profile
```

Homebrew may ask whether to trust this formula, because it isn't in Homebrew's own list. Tell the person, and answer `y` if they agree.

Without Homebrew, run `mktemp -d`, put the folder it prints in place of FOLDER, and use `FOLDER/use-profile` instead of `use-profile` until step 3 is done:

```
curl -fsSL https://github.com/codeHokage1/use-profile/releases/latest/download/use-profile-mac-$(uname -m).tar.gz | tar -xz -C FOLDER
```

## 2. See which accounts are already here
```
use-profile find --json
```
The first one, `~/.claude`, is the main profile: the others share its history, skills and settings, and every folder without its own default uses it until you change that in step 5. Each account has a `name`, `label`, `email`, `org`, `folder` and `signedIn`. Tell the person which ones you found, by email. Ask:
1. Which should get a profile?
2. What should each be called? (Work, Personal, a client's name.)
3. Is there an account that isn't in the list?

An account they signed out of to sign in to another one in the same folder can't be found. Add it in step 4.

## 3. Set it up
```
use-profile install --dry-run --label work="Acme" --skip old
use-profile install --yes --label work="Acme" --skip old
```
`--label <name>=<label>` renames, `--skip <name>` leaves one out. Use the `name` from step 2 here. A new label also changes the name: after `--label work="Acme"` the profile is called `acme` in every later command. Install prints the names to use. Leave both options out to take everything as it is.

With `--yes` it asks no questions, so you create profiles and set folders in steps 4 and 5. A person who runs `use-profile install` themselves is asked for those during setup.

Tell the person what it changes: one setting in VS Code's `settings.json`, one line at the end of `~/.zshrc`, and a small plugin in their Claude folder. Both files are copied to `~/.use-profile/backups` first, and `use-profile uninstall` puts them back.

If it says VS Code already starts Claude through another program, stop and ask the person whether to replace that program.

## 4. Create profiles for accounts that weren't found
```
use-profile add "Side Project" --color purple
```
Colors: green, blue, purple, cyan. A new profile shares history, skills and settings with the main one; its login and connectors are always its own. Add `--separate` if the person wants nothing shared.

## 5. Set the default profile for each folder
```
use-profile folder ~/code/acme acme
```
Ask which folders belong to which profile. Every other folder uses the default profile, which is the main one at first. To change it, run `use-profile folder all <profile>` (`folder all none` goes back to the main one). `use-profile list` shows every profile with its account and folders, and `use-profile status all` shows their connectors and tool logins.

## 6. The person does this
1. In VS Code: Cmd+Shift+P, then "Developer: Reload Window". This also restarts Claude tabs, so if you are running in one, tell them to come back to this conversation afterwards.
2. Open a new Claude tab. The profile's name shows above the message box.
3. For each profile that isn't signed in: in their own terminal, run `use-profile <name>` and then `use-profile login claude`. The browser opens, and they sign in with that account's email. Or in a Claude tab: type `/use-profile <name>`, open a new tab, and sign in there.

## 7. Check
```
use-profile doctor
```
Exit code 0 means everything is fine. Otherwise each problem comes with its fix. A profile that isn't signed in yet counts as a problem, so expect that until the person has done step 6.

## Afterwards
A profile holds one Claude account and, if the person wants, its own tool logins.

| To | In a terminal | In a Claude tab in VS Code |
|---|---|---|
| Switch to another profile | `use-profile work` (this terminal only) | `/use-profile work` (new tabs in this folder) |
| Follow the folder again | `use-profile default` | `/use-profile default` |
| See the profiles, their accounts and folders | `use-profile list` | `/use-profile list` |
| Set the default profile for a folder | `use-profile folder ~/code/acme work` | `/use-profile folder work` (the folder you're in) |
| Create a profile for a Claude account | `use-profile add work` | `/use-profile add work` |
| Sign in to Claude on this terminal's profile | `use-profile login claude` | open a new tab and sign in there |
| Set the default profile | `use-profile folder all work` | `/use-profile folder all work` |
| Rename a profile (close its Claude tabs and terminals first) | `use-profile rename work "Acme"` | `/use-profile rename work "Acme"` |
| Change the color of a profile's name in Claude (VS Code tab or terminal) | `use-profile color work cyan` | `/use-profile color work cyan` |
| See connectors and tool logins | `use-profile status` | `/use-profile-status` |
| Give a profile its own login for a command-line tool (e.g. GitHub, Railway) | `use-profile login github` | not here: keys never go through the chat |
| Update | `use-profile update` | |
| Remove a profile (the Claude account stays) | `use-profile remove work` | |
| Uninstall | `use-profile uninstall`, then `brew uninstall use-profile` | |

A tab keeps the profile it was opened with. Switching only changes new tabs.

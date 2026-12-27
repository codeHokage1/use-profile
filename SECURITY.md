# Security

## Report a problem
Please don't open a public issue for a security problem. Use [Report a vulnerability](https://github.com/codeHokage1/use-profile/security/advisories/new) instead, so only I can see it until it's fixed.

Say what you ran, what happened and which version you have (`use-profile version`). Never include a real token, key or password.

Fixes go into the newest version, so please update first (`use-profile update`).

## Where logins are kept
- **Claude logins:** Claude Code does the signing in and stores them in the Mac's Keychain. use-profile reads that entry only to see whether you are signed in, and deletes it only with `remove --delete`.
- **Tool keys** (e.g. Railway, Cloudflare): `use-profile login` saves them in the Keychain and gives them only to programs started under that profile.
- **Other tool logins** (e.g. GitHub, Render): the tool stores its own, separately for each profile.
- **`~/.use-profile`** holds your profile list, folder rules and backups of `.zshrc` and VS Code's settings. Only your Mac user can open it.

use-profile has no network code. `update` runs Homebrew, and `status` runs each tool's own "who am I" command; those may go online.

## What it doesn't protect against
- **It prevents mix-ups. It isn't a wall between profiles.** Any program you run, Claude included, can read what your Mac user can read, saved tool keys too.
- **`git push` is separate.** It uses your computer's SSH key or Git login on every profile, unless you told Git to use `gh` for logins.
- **Claude keys you set yourself** (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`) are left alone, and Claude may use them on every profile. `use-profile doctor` warns you.
- **History is shared** between your profiles unless you create one with `--separate`.

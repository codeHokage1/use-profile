"""Tests for add, remove, folder, color, tool logins, doctor and update, after a real install in a throwaway HOME."""
import json
import os
import pty
import select
import shutil
import signal
import subprocess
import time
import unittest

from test_install import VSCODE, SetupBase
from test_use_profile import PROGRAM


# Like the real one: refuses to log in while GH_TOKEN is set, and writes hosts.yml when it does.
FAKE_GH = """#!/bin/sh
if [ "$1 $2" = "auth login" ]; then
  [ -n "$GH_TOKEN" ] && { echo "GH_TOKEN is being used for authentication" >&2; exit 1; }
  mkdir -p "$GH_CONFIG_DIR" && printf 'github.com:\\n    user: me\\n' >"$GH_CONFIG_DIR/hosts.yml"
fi
echo "ran $* token=${GH_TOKEN:-none}"
"""


class Installed(SetupBase):
    def setUp(self):
        super().setUp()
        self.claude_login(".claude-studio", {"accessToken": "a", "refreshToken": "r"})
        self.do("install", "--yes")

    def keychain(self):
        return json.loads(self.text("keychain.json"))

    def account_in(self, folder, env=None):
        return self.wrapped_env(folder, env=env)["CLAUDE_PROFILE"]


class Adding(Installed):
    def test_new_account_shares_everything_but_the_login(self):
        out = self.do("add", "Side", "Project")
        self.assertIn("Created the profile Side Project", out)
        self.assertIn("/use-profile side-project", out)
        self.assertEqual(self.config()["profiles"]["side-project"], {"label": "Side Project", "configDir": "~/.claude-side-project", "color": "cyan"})
        new = self.path(".claude-side-project")
        for shared in ("projects", "skills", "settings.json", "CLAUDE.md"):
            self.assertEqual(os.readlink(os.path.join(new, shared)), self.path(f".claude/{shared}"))
        self.assertEqual(os.stat(new).st_mode & 0o777, 0o700)
        self.assertFalse([f for f in os.listdir(new) if "credentials" in f or f == ".claude.json"])
        self.assertTrue(os.path.exists(os.path.join(new, "skills/use-profile/hooks/register.tsx")))
        with open(os.path.join(new, "settings.json"), "w") as f:  # Claude saves a setting there before the main account has any
            f.write("{}")
        self.assertEqual(self.text(".claude/settings.json"), "{}")
        self.do("use", "side-project")
        self.assertEqual(self.wrapped_env("Side")["CLAUDE_CONFIG_DIR"], new)

    def test_separate_account_shares_nothing_and_still_has_the_plugin(self):
        self.do("add", "client", "--separate", "--color", "purple")
        self.assertEqual(os.listdir(self.path(".claude-client")), ["skills"])
        self.assertTrue(os.path.exists(self.path(".claude-client/skills/use-profile/hooks/register.tsx")))
        self.do("uninstall", "--yes")
        self.assertFalse(os.path.lexists(self.path(".claude-client/skills/use-profile")))

    def test_an_account_folder_that_exists_is_used_as_it_is(self):
        self.write(".claude-old/.claude.json", {"oauthAccount": {"emailAddress": "me@old.test"}})
        self.claude_login(".claude-old", {"accessToken": "a", "refreshToken": "r"})
        self.assertIn("already signed in as me@old.test", self.do("add", "old"))
        self.assertEqual(sorted(os.listdir(self.path(".claude-old"))), [".claude.json", "skills"])

    def test_wrong_adds_change_nothing(self):
        before = self.snapshot()
        for args, says in ((["acme"], "already have"), (["status"], "already a use-profile command"), ([], "Usage"), (["x", "--color", "amber"], "kept for warnings"),
                           (["x", "--from", "~/nowhere"], "no folder"), (["x", "--from", "~/.claude-acme"], "already belongs to acme"), (["x", "--colour", "red"], "doesn't know")):
            self.assertIn(says, self.do("add", *args, code=1))
        self.do("add", "x", "--dry-run")
        self.assertEqual(self.snapshot(), before)

    def test_hand_written_settings_survive(self):
        config = self.config()
        config["myNote"] = "keep <me> & this"
        config["profiles"]["acme"]["extra"] = 1
        self.write(".use-profile/config.json", config)
        self.do("add", "x")
        self.do("color", "acme", "purple")
        after = self.config()
        self.assertEqual((after["myNote"], after["profiles"]["acme"]["extra"], after["profiles"]["acme"]["color"]), ("keep <me> & this", 1, "purple"))
        self.assertEqual(list(after)[:2], ["defaultProfile", "profiles"])
        self.assertIn("<me> &", self.text(".use-profile/config.json"))


class Renaming(Installed):
    KEY = "use-profile|acme/railway/RAILWAY_API_TOKEN"

    def test_everything_follows_the_new_name(self):
        self.do("folder", "~/code/Clients", "acme")
        self.do("folder", "all", "acme")
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="secret-1\n")
        self.do("use", "acme")
        claude = {k: v for k, v in self.keychain().items() if k.startswith("Claude")}
        old = self.config()["profiles"]["acme"]
        out = self.do("rename", "acme", "Big", "Client")
        self.assertIn("Acme is now Big Client", out)
        self.assertNotIn("secret-1", out)
        c = self.config()
        self.assertEqual(list(c["profiles"]), ["personal", "big-client", "studio"])  # same place, so the same order everywhere
        self.assertEqual(c["profiles"]["big-client"], {**old, "label": "Big Client"})
        self.assertEqual((c["defaultProfile"], c["folders"][0]["profile"], c["tools"]["railway"]["accounts"]), ("big-client", "big-client", ["big-client"]))
        self.assertEqual({k: v for k, v in self.keychain().items() if k.startswith("Claude")}, claude)
        self.assertNotIn(self.KEY, self.keychain())
        env = self.wrapped_env("Side")
        self.assertEqual((env["CLAUDE_PROFILE"], env["RAILWAY_API_TOKEN"], env["CLAUDE_CONFIG_DIR"]), ("big-client", "secret-1", self.path(".claude-acme")))
        self.assertIn("no longer one of your profiles", self.do("status", env={"CLAUDE_PROFILE_PIN": "acme"}, code=1))

    def test_only_the_look_of_the_name_and_the_main_profile(self):
        self.do("rename", "acme", "ACME")
        self.assertEqual(self.config()["profiles"]["acme"]["label"], "ACME")
        self.do("rename", "Personal", "Sam")
        self.assertEqual((self.config()["defaultProfile"], self.account_in("Side")), ("sam", "sam"))

    def test_wrong_names_change_nothing(self):
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="secret-1\n")
        self.do("remove", "acme")
        self.do("add", "acme")
        self.do("remove", "acme")  # its key stays in the Keychain, for when it comes back
        before = self.snapshot()
        for args, says in ((["studio"], "Usage"), (["nobody", "x"], "no profile called"), (["studio", "personal"], "already have"), (["studio", "status"], "already a use-profile command"),
                           (["studio", "!!!"], "letter or a digit"), (["studio", "acme"], "still has a key")):
            self.assertIn(says, self.do("rename", *args, code=1))
        self.assertIn("Nothing changed", self.do("rename", "studio", "x", "--dry-run"))
        self.assertEqual(self.snapshot(), before)

    def test_a_key_that_cannot_move_keeps_the_old_name_working(self):
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="secret-1\n")
        before = self.config(), self.keychain()
        real = self.text("fakebin/security")
        self.text("fakebin/security", real.replace('if a[:1] == ["-i"]:', 'if a[:1] == ["-i"]:\n    sys.exit(1)\nif False:'))
        self.assertIn("still called Acme", self.do("rename", "acme", "x", code=1))
        self.assertEqual((self.config(), self.keychain()), before)
        self.text("fakebin/security", "#!/bin/sh\nexit 51\n")  # a locked Keychain is not the same as no key
        self.assertIn("still called Acme", self.do("rename", "acme", "x", code=1))
        self.assertEqual((self.config(), self.keychain()), before)

    def test_the_old_name_can_be_used_again_and_brings_no_old_login(self):
        self.do("rename", "acme", "Big Client")
        self.assertIn("Created the profile Acme", self.do("add", "acme"))
        c = self.config()["profiles"]
        self.assertEqual((c["big-client"]["configDir"], c["acme"]["configDir"]), ("~/.claude-acme", "~/.claude-acme-2"))
        self.assertFalse(json.loads(self.do("list", "--json"))[-1]["signedIn"])
        self.assertIn("--from", self.do("remove", "big-client"))  # its folder has the old name, so bringing it back needs the folder

    def test_a_terminal_still_on_the_old_name_never_touches_the_computers_login(self):
        self.text("fakebin/railway", "#!/bin/sh\necho REACHED\n")
        os.chmod(self.path("fakebin/railway"), 0o755)
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="secret-1\n")
        self.assertIn("Open a new terminal", self.do("rename", "acme", "x"))
        out = self.do("shim", "railway", "logout", env={"CLAUDE_PROFILE": "acme"}, code=1)
        self.assertIn("Open a new terminal", out)
        self.assertNotIn("REACHED", out)

    def test_a_name_with_a_space_works_in_the_terminal_too(self):
        self.do("rename", "acme", "Big Client")
        self.do("profiles", "--has", "Big Client")
        self.assertIn("big-client", self.do("env", "Big Client"))
        self.do("profiles", "--has", "Bigger Client", code=1)

    def test_hints_that_would_not_work_are_left_out(self):
        self.assertNotIn("To create it", self.do("folder", "all", code=1))
        c = self.config()
        c["profiles"]["list"] = c["profiles"].pop("studio")
        self.write(".use-profile/config.json", c)
        self.assertIn("use-profile rename list", self.do("doctor", code=1))

    def test_an_open_tab_blocks_it(self):
        fake = os.path.join(self.bin, "claude")
        shutil.copy(PROGRAM, fake)
        tab = subprocess.Popen([fake, "login", "railway"], stdin=subprocess.PIPE, stderr=subprocess.DEVNULL, stdout=subprocess.DEVNULL, start_new_session=True,
                               env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "CLAUDE_PROFILE_PIN": "acme"})
        try:
            self.write(f".claude-acme/sessions/{tab.pid}.json", {})
            self.assertIn("open in 1 Claude tab or terminal", self.do("rename", "acme", "x", code=1))
            self.do("rename", "acme", "ACME")  # only the look: open tabs can follow
        finally:
            tab.kill()
            tab.communicate()


class Listing(Installed):
    def test_every_profile_with_its_account_and_folders(self):
        self.write(".claude-studio/.claude.json", {})
        self.do("folder", "~/code/Clients", "acme")
        self.do("folder", "~/code/Side", "acme")
        self.do("rename", "studio", "Big Studio")
        lines = [line.split() for line in self.do("list").splitlines()]
        self.assertEqual(lines, [["Personal", "me@personal", "signed", "in", "all", "other", "folders"],
                                 ["Acme", "me@acme.test", "signed", "in", "~/code/Clients,", "~/code/Side"],
                                 ["Big", "Studio", "(big-studio)", "-", "not", "signed", "in"]])
        rows = json.loads(self.do("list", "--json"))
        self.assertEqual((rows[1]["name"], rows[1]["folders"], rows[0]["allOtherFolders"], rows[2]["signedIn"]), ("acme", ["~/code/Clients", "~/code/Side"], True, False))


class Removing(Installed):
    def test_remove_keeps_the_folder_and_login_and_clears_what_pointed_to_it(self):
        self.do("folder", "~/code/Clients", "acme")
        self.do("use", "acme")
        keys = self.keychain()
        out = self.do("remove", "Acme")
        self.assertEqual(list(self.config()["profiles"]), ["personal", "studio"])
        self.assertEqual((self.account_in("Side"), self.account_in("Clients")), ("personal", "personal"))
        self.assertTrue(os.path.exists(self.path(".claude-acme/.claude.json")))
        self.assertEqual(self.keychain(), keys)
        back = out.split("To bring it back: use-profile ")[1].splitlines()[0]
        r = subprocess.run(["/bin/sh", "-c", f'"{self.path(".use-profile/bin/use-profile")}" {back}'], env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"},
                           capture_output=True, text=True)
        self.assertIn("already signed in as me@acme.test", r.stdout + r.stderr)

    def test_delete_asks_and_never_touches_shared_history(self):
        self.do("add", "gone")
        self.text(".claude/projects/p/chat.jsonl", "{}\n")
        self.claude_login(".claude-gone", {"accessToken": "a", "refreshToken": "r"})
        self.assertIn("Nothing changed", self.do("remove", "gone", "--delete", stdin="n\n", code=1))
        self.assertTrue(os.path.exists(self.path(".claude-gone")))
        self.assertIn("The shared history stays", self.do("remove", "gone", "--delete", stdin="y\n"))
        self.assertFalse(os.path.exists(self.path(".claude-gone")))
        self.assertTrue(os.path.exists(self.path(".claude/projects/p/chat.jsonl")))
        self.assertEqual(len([k for k in self.keychain() if k.startswith("Claude Code-credentials")]), 3)

    def test_delete_says_how_many_conversations_go_with_it(self):
        self.text(".claude-studio/projects-own/x.jsonl", "")
        os.remove(self.path(".claude-studio/projects"))
        self.text(".claude-studio/projects/a/1.jsonl", "{}")
        self.text(".claude-studio/projects/a/2.jsonl", "{}")
        self.assertIn("2 saved conversations that exist nowhere else", self.do("remove", "studio", "--delete", "--dry-run"))

    def test_claudes_own_folder_and_a_folder_others_use_are_never_deleted(self):
        before = self.snapshot()
        self.assertIn("never deletes it", self.do("remove", "personal", "--delete", "--yes", code=1))
        self.assertEqual(self.snapshot(), before)
        self.do("remove", "personal")  # off the list only; the next account becomes the main one
        self.assertEqual(self.config()["defaultProfile"], "acme")
        self.do("add", "leans")
        self.assertIn("can't be deleted", self.do("remove", "acme", "--delete", "--yes", code=1))

    def test_an_open_tab_blocks_it_and_a_crashed_one_does_not(self):
        fake = os.path.join(self.bin, "claude")
        shutil.copy(PROGRAM, fake)  # waiting for a key, so it stays open (macOS kills copies of its own programs)
        tab = subprocess.Popen([fake, "login", "railway"], stdin=subprocess.PIPE, stderr=subprocess.DEVNULL, stdout=subprocess.DEVNULL, start_new_session=True,
                               env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "CLAUDE_PROFILE_PIN": "acme"})
        try:
            self.write(f".claude-acme/sessions/{tab.pid}.json", {})
            self.assertIn("open in 1 Claude tab or terminal", self.do("remove", "acme", code=1))
        finally:
            tab.kill()
            tab.communicate()
        self.do("remove", "acme")

    def test_the_last_account_stays(self):
        self.do("remove", "acme")
        self.do("remove", "studio")
        self.assertIn("use-profile uninstall", self.do("remove", "personal", code=1))


class FoldersAndColors(Installed):
    def test_folder_rule_wins_over_an_old_switch_there_and_can_be_cleared(self):
        self.do("use", "studio")
        self.assertIn("use Acme", self.do("folder", "acme"))  # this folder
        self.assertEqual(self.account_in("Side"), "acme")
        self.do("folder", "~/code/Side", "studio")
        self.assertEqual(self.config()["folders"], [{"path": "~/code/Side", "profile": "studio"}])
        self.assertIn("~/code/Side\tstudio", self.do("folder"))
        self.do("folder", "none")
        self.assertEqual(self.account_in("Side"), "personal")

    def test_a_switch_higher_up_is_explained(self):
        self.run_in("Clients", "use", "acme")
        self.assertIn("a switch made in a folder above", self.do("folder", "~/code/Clients/fde", "studio"))

    def test_dry_runs_say_what_would_happen_and_change_nothing(self):
        before = self.snapshot()
        self.assertIn("Would make new tabs and terminals in ~/code/Side use Acme", self.do("folder", "acme", "--dry-run"))
        self.assertIn("Would make Acme cyan", self.do("color", "acme", "cyan", "--dry-run"))
        self.assertEqual(self.snapshot(), before)

    def test_wrong_folder_or_account(self):
        self.assertIn("no folder", self.do("folder", "~/nowhere", "acme", code=1))
        self.assertIn("Yours are: personal, acme, studio", self.do("folder", "nobody", code=1))

    def test_color_reaches_the_band(self):
        self.do("color", "acme", "cyan")
        env = {"CLAUDE_CONFIG_DIR": self.path(".claude-acme")}
        self.assertEqual(json.loads(self.run_in("Side", "current", "--json", env=env).stdout)["color"], "cyan")
        self.assertIn("green, blue, purple, cyan", self.do("color", "acme", "red", code=1))


class OwnToolLogins(Installed):
    def setUp(self):
        super().setUp()
        with open(os.path.join(self.bin, "gh"), "w") as f:
            f.write('#!/bin/sh\n[ -n "$GH_FAIL" ] && exit 1\necho "gh $* in ${GH_CONFIG_DIR:-the computer}"\n')
        os.chmod(os.path.join(self.bin, "gh"), 0o755)

    def test_nothing_is_set_apart_until_someone_asks(self):
        env = self.wrapped_env("Side", env={"CLAUDE_PROFILE_PIN": "acme"})
        self.assertFalse({"GH_CONFIG_DIR", "RAILWAY_API_TOKEN"} & set(env))
        self.assertIn("this computer's own logins", self.do("status"))

    def test_login_sets_one_tool_apart_for_one_account(self):
        pin = {"CLAUDE_PROFILE_PIN": "acme"}
        out = self.do("login", "github", env=pin)
        self.assertIn(f"gh auth login in {self.path('.claude-acme/tools/github')}", out)
        self.assertEqual(self.config()["tools"]["github"]["accounts"], ["acme"])
        self.assertIn("GH_CONFIG_DIR", self.wrapped_env("Side", env=pin))
        for other in ("personal", "studio"):
            self.assertNotIn("GH_CONFIG_DIR", self.wrapped_env("Side", env={"CLAUDE_PROFILE_PIN": other}))
        self.do("login", "gh", env={"CLAUDE_PROFILE_PIN": "studio"})
        self.assertEqual(self.config()["tools"]["github"]["accounts"], ["acme", "studio"])
        self.do("logout", "github", env=pin)
        self.assertNotIn("GH_CONFIG_DIR", self.wrapped_env("Side", env=pin))
        self.do("logout", "gh", env={"CLAUDE_PROFILE_PIN": "studio"})
        self.assertEqual(self.config()["tools"], {})

    def test_terminal_says_once_when_tool_logins_change_and_keeps_the_prompt_as_it_was(self):
        self.do("login", "github", env={"CLAUDE_PROFILE_PIN": "acme"})
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="k\n")
        self.do("folder", "~/code/Clients", "acme")
        self.do("folder", "~/code/Clients2", "studio")
        self.text(".zshrc", self.text(".zshrc") + "PROMPT='> '\n")

        def terminal(folder, *lines):
            pid, tty = pty.fork()
            if pid == 0:
                os.chdir(self.path("code/" + folder))
                os.execve("/bin/zsh", ["zsh", "-i"], {"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "TERM": "dumb"})
            out, deadline = b"", time.time() + 30
            for line in [*lines, 'print -r -- "prompt=$PROMPT"', "print fin''ished"]:
                os.write(tty, line.encode() + b"\n")
            while b"finished" not in out and time.time() < deadline:
                if select.select([tty], [], [], 0.5)[0]:
                    out += os.read(tty, 4096)
            os.kill(pid, signal.SIGKILL)
            os.close(tty)
            os.waitpid(pid, 0)
            text = out.decode()
            self.assertIn("prompt=> ", text)
            return [line.strip().split("use-profile: ")[1] for line in text.splitlines() if "use-profile: " in line]

        self.assertEqual(terminal("Side", "cd ../Clients", "cd fde", "cd ../../Clients2", "cd ../Side"),
                         ["GitHub and Railway now use Acme", "GitHub and Railway now use Personal"])  # nothing within Clients, nor Studio to Personal
        self.assertEqual(terminal("Clients", "cd fde"), ["GitHub and Railway now use Acme"])
        self.assertEqual(terminal("Side", "cd ../Clients2"), [])

    def test_failed_or_empty_login_sets_nothing_apart(self):
        self.assertIn("nothing changed", self.do("login", "github", env={"CLAUDE_PROFILE_PIN": "acme", "GH_FAIL": "1"}, code=1))
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="\n", code=1)
        self.assertEqual(self.config()["tools"], {})

    def test_key_stays_with_its_account_and_leaves_with_logout(self):
        pin = {"CLAUDE_PROFILE_PIN": "acme"}
        self.assertNotIn("secret-1", self.do("login", "railway", env=pin, stdin="secret-1\n"))
        self.assertNotIn("secret-1", self.text(".use-profile/config.json"))
        self.assertEqual(self.wrapped_env("Side", env=pin)["RAILWAY_API_TOKEN"], "secret-1")
        self.assertNotIn("RAILWAY_API_TOKEN", self.wrapped_env("Side", env={"CLAUDE_PROFILE_PIN": "studio"}))
        r = self.run_in("Side", "shim", "railway", "login", env={"CLAUDE_PROFILE": "studio"})
        self.assertIn("ran", r.stdout)  # the others still log the computer in as before
        self.do("logout", "railway", env=pin)
        self.assertNotIn("secret-1", self.text("keychain.json"))

    def test_the_main_account_logs_the_computer_in(self):
        self.assertIn("gh auth login in the computer", self.do("login", "github"))
        self.assertEqual(self.config()["tools"], {})


class ComputersOwnKeys(Installed):
    """Login variables someone exports themselves, e.g. in .zshrc: the main account keeps them, an account with its own login never sees them."""
    PIN = {"CLAUDE_PROFILE_PIN": "acme"}
    MINE = {"GH_TOKEN": "mine-gh", "GITHUB_TOKEN": "mine-gh2", "RAILWAY_API_TOKEN": "mine-railway", "RAILWAY_TOKEN": "mine-project"}

    def setUp(self):
        super().setUp()
        with open(os.path.join(self.bin, "gh"), "w") as f:
            f.write(FAKE_GH)
        os.chmod(os.path.join(self.bin, "gh"), 0o755)
        self.do("login", "github", env=self.PIN)
        self.do("login", "railway", env=self.PIN, stdin="acme-key\n")

    def mine(self, env):
        return {k: env[k] for k in self.MINE if k in env}

    def test_a_tab_never_gets_another_accounts_token(self):
        self.assertEqual(self.mine(self.wrapped_env("Side", env={**self.MINE, **self.PIN})), {"RAILWAY_API_TOKEN": "acme-key"})

    def test_accounts_on_the_computers_login_keep_its_keys(self):
        self.assertEqual(self.mine(self.wrapped_env("Side", env=self.MINE)), self.MINE)
        self.assertEqual(self.mine(self.wrapped_env("Side", env={**self.MINE, "CLAUDE_PROFILE_PIN": "studio"})), self.MINE)

    def test_a_tool_written_by_hand_is_covered_too(self):
        config = self.config()
        config["tools"] = {"gh": {"kind": "folder", "env": "GH_CONFIG_DIR", "machineOwner": "personal"}}
        self.write(".use-profile/config.json", config)
        self.assertEqual(self.wrapped_env("Side", env={**self.MINE, **self.PIN})["GH_TOKEN"], "use-profile:no-login:acme")
        self.assertEqual(self.wrapped_env("Side", env=self.MINE)["GH_TOKEN"], "mine-gh")

    def test_wranglers_older_names_are_hidden_too(self):
        old = {"CF_API_KEY": "mine", "CF_EMAIL": "mine", "CF_API_TOKEN": "mine", "CLOUDFLARE_API_KEY": "mine", "CLOUDFLARE_EMAIL": "mine"}
        self.do("login", "cloudflare", env=self.PIN, stdin="acme-token\nacme-id\n")
        self.assertFalse(set(old) & set(self.wrapped_env("Side", env={**old, **self.PIN})))
        self.assertEqual(set(old) - set(self.wrapped_env("Side", env=old)), set())

    def test_a_terminal_swaps_the_keys_and_brings_them_back(self):
        self.do("folder", "~/code/Clients", "acme")
        exports = "".join(f"export {k}='{v}'\n" for k, v in self.MINE.items())
        self.text(".zshrc", exports + self.text(".zshrc"))
        show = 'print -r -- "$1: ${GH_TOKEN-none} ${GITHUB_TOKEN-none} ${RAILWAY_API_TOKEN-none} ${RAILWAY_TOKEN-none}"'
        script = "; ".join(["setopt allexport", f"show() {{ {show} }}", "show main", "cd ../Clients", "show work", "cd fde", "cd ../../Side", "show back",
                            "use-profile acme >/dev/null", "show pinned", "zsh -ic 'print -r -- \"nested: ${GH_TOKEN-none} ${RAILWAY_API_TOKEN-none}\"'",
                            "/usr/bin/env | grep -c mine- | sed 's/^/visible to programs: /'", "use-profile default >/dev/null", "show unpinned"])
        r = subprocess.run(["/bin/zsh", "-ic", script], cwd=self.path("code/Side"), capture_output=True, text=True, start_new_session=True,
                           env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "TERM": "xterm"})
        mine, work = "mine-gh mine-gh2 mine-railway mine-project", "none none acme-key none"
        self.assertEqual(r.stdout.splitlines(), [f"main: {mine}", f"work: {work}", f"back: {mine}", f"pinned: {work}",
                                                 "nested: none acme-key", "visible to programs: 0", f"unpinned: {mine}"], r.stderr)

    def test_an_accounts_key_never_reaches_the_main_account(self):
        work = self.wrapped_env("Side", env=self.PIN)  # e.g. VS Code opened from a terminal on Acme
        del work["CLAUDE_PROFILE_PIN"]
        self.assertEqual(work["RAILWAY_API_TOKEN"], "acme-key")
        self.assertNotIn("RAILWAY_API_TOKEN", self.wrapped_env("Side", env=work))
        self.do("login", "railway", env=self.PIN, stdin="acme-key-2\n")
        self.assertNotIn("RAILWAY_API_TOKEN", self.wrapped_env("Side", env=work))  # still the old key
        self.do("logout", "railway", env=self.PIN)
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "studio"}, stdin="studio-key\n")
        self.assertNotIn("RAILWAY_API_TOKEN", self.wrapped_env("Side", env=work))
        self.assertEqual(self.wrapped_env("Side", env={**work, "RAILWAY_API_TOKEN": "mine"})["RAILWAY_API_TOKEN"], "mine")

    def test_a_terminal_opened_before_the_update_does_not_leak(self):
        old = {"CLAUDE_PROFILE": "acme", "RAILWAY_API_TOKEN": "acme-key"}  # 0.1.0 left no note of what it had set
        self.assertNotIn("RAILWAY_API_TOKEN", self.wrapped_env("Side", env=old))


class GitHubWithoutLogin(Installed):
    """gh falls back to one Keychain entry that every GH_CONFIG_DIR shares, so an account without its own login must be stopped."""
    PIN = {"CLAUDE_PROFILE_PIN": "acme"}
    HOSTS = ".claude-acme/tools/gh/hosts.yml"

    def setUp(self):
        super().setUp()
        with open(os.path.join(self.bin, "gh"), "w") as f:
            f.write(FAKE_GH)
        os.chmod(os.path.join(self.bin, "gh"), 0o755)
        config = self.config()
        config["tools"] = {"gh": {"kind": "folder", "env": "GH_CONFIG_DIR", "machineOwner": "personal", "login": ["gh", "auth", "login"],
                                  "check": ["gh", "auth", "status"]}}
        self.write(".use-profile/config.json", config)

    def gh(self, words, env=None):
        r = self.run_in("Side", "/bin/sh", "-c", "gh " + words, env=env or self.PIN)
        return r.returncode, r.stdout + r.stderr

    def test_it_is_stopped_and_the_main_account_is_not(self):
        code, out = self.gh("pr list")
        self.assertEqual(code, 1)
        self.assertIn("gh: no login for profile acme. Run: use-profile login gh", out)
        self.assertIn("no login → use-profile login gh", self.do("status", env=self.PIN))
        self.assertIn("ran pr list token=none", self.gh("pr list", env={"CLAUDE_PROFILE_PIN": "personal"})[1])
        # a program that skips our blocker, as git does, gets a token that opens nothing
        r = self.run_in("Side", "/bin/sh", "-c", os.path.join(self.bin, "gh") + " auth token", env=self.PIN)
        self.assertIn("token=use-profile:no-login:acme", r.stdout)

    def test_logging_in_either_way_opens_it(self):
        for login in (lambda: self.do("login", "gh", env=self.PIN), lambda: self.gh("auth login")):
            login()
            self.assertIn("ran pr list token=none", self.gh("pr list")[1])
            self.assertNotIn("GH_TOKEN", self.wrapped_env("Side", env=self.PIN))
            os.remove(self.path(self.HOSTS))
            self.assertEqual(self.gh("pr list")[0], 1)

    def test_a_terminal_that_is_open_works_right_after_the_login(self):
        code, out = self.gh("auth login; gh pr list")
        self.assertEqual(code, 0, out)
        self.assertIn("ran pr list token=none", out)

    def test_what_counts_as_a_login(self):
        for hosts, blocked in (("{}\n", True), ("github.com:\n    git_protocol: https\n", True),
                               ("github.com:\n    users:\n        me:\n    user: me\n", False), ("github.com:\n    oauth_token: x\n", False),
                               ("acme.ghe.com:\n    user: me\n", False)):
            self.text(self.HOSTS, hosts)
            self.assertEqual(self.gh("pr list")[0], int(blocked), hosts)

    def test_a_company_server_login_works_and_github_com_still_cannot_borrow(self):
        self.text(self.HOSTS, "git.acme.test:\n    user: me\n")
        code, out = self.gh("pr list")
        self.assertEqual(code, 0, out)
        self.assertIn("token=use-profile:no-login:acme", out)  # gh reads GH_TOKEN for github.com only
        self.assertNotIn("no login →", self.do("status", env=self.PIN))

    def test_a_token_given_on_purpose_still_works_and_the_stop_never_follows_to_the_main_account(self):
        self.assertIn("ran pr list token=given", self.gh("--version >/dev/null 2>&1; GH_TOKEN=given gh pr list")[1])
        work = self.wrapped_env("Side", env=self.PIN)
        del work["CLAUDE_PROFILE_PIN"]
        self.assertNotIn("GH_TOKEN", self.wrapped_env("Side", env=work))
        script = "use-profile acme >/dev/null; print -r -- \"work: $GH_TOKEN\"; cd ../Clients; use-profile default >/dev/null; print -r -- \"main: ${GH_TOKEN-none}\""
        r = subprocess.run(["/bin/zsh", "-ic", script], cwd=self.path("code/Side"), capture_output=True, text=True, start_new_session=True,
                           env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "TERM": "xterm"})
        self.assertEqual(r.stdout.splitlines(), ["work: use-profile:no-login:acme", "main: none"], r.stderr)


class DoctorAndUpdate(Installed):
    def test_all_fine_then_each_broken_part_names_its_fix(self):
        shutil.copy(PROGRAM, os.path.join(self.bin, "use-profile"))  # the same version from Homebrew, whatever this Mac has
        self.brew("exit 0\n")
        self.assertIn("Everything is fine", self.do("doctor"))
        before = self.snapshot()
        self.do("doctor", "--json")
        self.assertEqual(self.snapshot(), before)
        self.text(VSCODE, "{}\n")
        os.remove(self.path(".claude/skills/use-profile"))
        self.claude_login(".claude-acme", {"accessToken": "", "refreshToken": ""})
        out = self.do("doctor", code=1)
        self.assertIn("3 things to fix", out)
        self.assertIn("run use-profile acme and then use-profile login claude", out)
        self.assertIn("type /use-profile acme and open a new tab", out)
        self.do("install", "--yes")
        self.assertIn("1 thing to fix", self.do("doctor", code=1))
        self.text(VSCODE, '{"claudeCode.claudeProcessWrapper": "/opt/other"}')
        self.assertIn("use-profile install --replace-wrapper", self.do("doctor", code=1))
        self.assertIn("ANTHROPIC_API_KEY is set", self.do("doctor", env={"ANTHROPIC_API_KEY": "x"}, code=1))

    def test_a_claude_key_is_left_alone_but_doctor_warns(self):
        for key in ("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"):
            self.assertEqual(self.wrapped_env("Side", env={key: "mine", "CLAUDE_PROFILE_PIN": "acme"})[key], "mine")
            out = self.do("doctor", env={key: "mine"}, code=1)
            self.assertIn(f"{key} is set, so Claude may use that key instead of the profile's account", out)
            self.assertNotIn("mine", out)

    def test_doctor_before_install(self):
        shutil.rmtree(self.path(".use-profile"))
        self.assertIn("→ use-profile install", self.do("doctor", code=1))

    def brew(self, script):
        with open(os.path.join(self.bin, "brew"), "w") as f:
            f.write("#!/bin/sh\n" + script)
        os.chmod(os.path.join(self.bin, "brew"), 0o755)

    def test_update_swaps_in_the_version_brew_brings(self):
        new = os.path.join(self.bin, "use-profile")
        shutil.copy(self.path(".use-profile/bin/use-profile"), new)
        self.brew(f'echo "$*" > "{self.home}/brew-ran"\nprintf newer >> "{new}"\n')
        self.do("update")
        self.assertEqual(self.text("brew-ran").strip(), "upgrade codeHokage1/tap/use-profile")
        with open(self.path(".use-profile/bin/use-profile"), "rb") as f:
            self.assertTrue(f.read().endswith(b"newer"))

    @unittest.skipIf(any(os.path.exists(f"{d}/use-profile") for d in ("/opt/homebrew/bin", "/usr/local/bin")), "this Mac has it from Homebrew")
    def test_update_without_homebrew_gives_the_download_command(self):
        self.assertIn("releases/latest/download/use-profile-mac-$(uname -m).tar.gz", self.do("update", code=1))

    def test_failed_update_keeps_the_current_version(self):
        shutil.copy(self.path(".use-profile/bin/use-profile"), os.path.join(self.bin, "use-profile"))
        self.brew("exit 1\n")
        before = self.snapshot()
        self.assertIn("still works", self.do("update", code=1))
        self.assertEqual(self.snapshot(), before)

    def test_guide_and_version(self):
        self.assertIn("use-profile find --json", self.do("guide"))
        plugin = json.loads(self.text(".use-profile/plugin/.claude-plugin/plugin.json"))
        self.assertEqual(self.do("version").strip(), "use-profile " + plugin["version"])



if __name__ == "__main__":
    unittest.main()

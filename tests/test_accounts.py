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
        self.assertIn("Added Side Project", out)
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


class DoctorAndUpdate(Installed):
    def test_all_fine_then_each_broken_part_names_its_fix(self):
        self.assertIn("Everything is fine", self.do("doctor"))
        before = self.snapshot()
        self.do("doctor", "--json")
        self.assertEqual(self.snapshot(), before)
        self.text(VSCODE, "{}\n")
        os.remove(self.path(".claude/skills/use-profile"))
        self.claude_login(".claude-acme", {"accessToken": "", "refreshToken": ""})
        out = self.do("doctor", code=1)
        self.assertIn("3 things to fix", out)
        self.assertIn("/use-profile acme, open a new tab and sign in", out)
        self.do("install", "--yes")
        self.assertIn("1 thing to fix", self.do("doctor", code=1))
        self.text(VSCODE, '{"claudeCode.claudeProcessWrapper": "/opt/other"}')
        self.assertIn("use-profile install --replace-wrapper", self.do("doctor", code=1))
        self.assertIn("ANTHROPIC_API_KEY is set", self.do("doctor", env={"ANTHROPIC_API_KEY": "x"}, code=1))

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

"""Tests for find, install and uninstall, in a throwaway HOME with a fake Keychain.  Run all tests: tests/run.sh"""
import json
import os
import shutil
import subprocess
import unittest

from test_use_profile import PROGRAM, Base

VSCODE = "Library/Application Support/Code/User/settings.json"
SETTINGS = '// my settings\n{\n    "editor.fontSize": 14, // big\n    "files.exclude": { "**/.git": true, },\n}\n'
ZSHRC = 'export EDITOR=vim\nalias ll="ls -l"'  # no line end, as many have


class SetupBase(Base):
    def setUp(self):
        super().setUp()
        shutil.rmtree(os.path.join(self.home, ".use-profile"))
        self.write(".claude-studio/.claude.json", {"oauthAccount": {"organizationUuid": "org-studio", "emailAddress": "me@studio.test",
                                                                   "organizationName": "Studio Ltd"}})
        self.claude_login(".claude-studio", {"accessToken": "", "refreshToken": ""})  # signed out: the email stays
        self.text(VSCODE, SETTINGS)
        self.text(".zshrc", ZSHRC)

    def path(self, rel):
        return os.path.join(self.home, rel)

    def text(self, rel, content=None):
        if content is not None:
            os.makedirs(os.path.dirname(self.path(rel)), exist_ok=True)
            with open(self.path(rel), "w") as f:
                f.write(content)
        with open(self.path(rel)) as f:
            return f.read()

    def do(self, *args, code=0, stdin=None, env=None):
        r = self.run_in("Side", *args, stdin=stdin, env={"SHELL": "/bin/zsh", **(env or {})})
        self.assertEqual(r.returncode, code, r.stdout + r.stderr)
        return r.stdout + r.stderr

    def snapshot(self):
        """Every file, folder and link in HOME, with its content."""
        seen = {}
        for root, dirs, files in os.walk(self.home):
            for name in dirs + files:
                p = os.path.join(root, name)
                rel = os.path.relpath(p, self.home)
                if os.path.islink(p):
                    seen[rel] = "-> " + os.readlink(p)
                elif os.path.isfile(p):
                    with open(p, "rb") as f:
                        seen[rel] = (oct(os.stat(p).st_mode), f.read())
                else:
                    seen[rel] = "folder"
        return seen

    def config(self):
        return json.loads(self.text(".use-profile/config.json"))


class Find(SetupBase):
    def test_find_lists_every_account_and_its_state_without_the_login(self):
        self.write(".claude-profiles/old-job/.claude.json", {"oauthAccount": {"emailAddress": "me@old.test"}})  # another tool's folder
        self.write(".claude-backup/notes.json", {"a": 1})  # not an account
        out = self.do("find", "--json")
        got = [(a["name"], a["email"], a["signedIn"], a["folder"]) for a in json.loads(out)]
        self.assertEqual(got, [
            ("personal", "me@personal", True, "~/.claude"),
            ("acme", "me@acme.test", True, "~/.claude-acme"),
            ("old-job", "me@old.test", False, "~/.claude-profiles/old-job"),
            ("studio", "me@studio.test", False, "~/.claude-studio"),
        ])
        self.assertNotIn("Token", out)
        self.assertRegex(self.do("find"), r"Studio +me@studio.test +signed out")

    def test_find_when_claude_was_never_used(self):
        for d in (".claude", ".claude-acme", ".claude-studio"):
            shutil.rmtree(self.path(d))
        os.remove(self.path(".claude.json"))
        self.assertEqual([(a["name"], a["email"], a["signedIn"]) for a in json.loads(self.do("find", "--json"))], [("personal", "", False)])


class Install(SetupBase):
    def test_dry_run_changes_nothing(self):
        before = self.snapshot()
        out = self.do("install", "--dry-run")
        self.assertIn("Open each Claude tab in VS Code on the right profile (changes one VS Code setting)", out)
        self.assertEqual(self.snapshot(), before)

    def test_saying_no_changes_nothing(self):
        before = self.snapshot()
        self.assertIn("Nothing changed", self.do("install", stdin="\n\n\nn\n", code=1))
        self.assertIn("Nothing changed", self.do("install", stdin="", code=1))  # nobody there to answer
        self.assertEqual(self.snapshot(), before)

    def test_install_twice_then_uninstall_restores_the_files_exactly(self):
        before = self.snapshot()
        self.do("install", "--yes")
        self.assertEqual(list(self.config()["profiles"]), ["personal", "acme", "studio"])
        self.assertIn("// my settings", self.text(VSCODE))
        self.assertIn("// big", self.text(VSCODE))
        once = self.snapshot()
        self.assertIn("Already set up", self.do("install", "--yes"))
        self.assertEqual(self.snapshot(), once)
        own = self.path(".use-profile/bin/use-profile")
        r = subprocess.run([own, "install", "--yes"], env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "SHELL": "/bin/zsh"},
                           capture_output=True, text=True, stdin=subprocess.DEVNULL)
        self.assertIn("Already set up", r.stdout + r.stderr)
        self.do("uninstall", "--yes")
        after = {k: v for k, v in self.snapshot().items() if not k.startswith(".use-profile")}
        for made in (".claude/skills", ".claude-acme/skills", ".claude-studio/skills"):
            self.assertEqual(after.pop(made), "folder")  # an empty folder Claude itself also makes
        self.assertEqual(after, before)
        left = sorted(os.listdir(self.path(".use-profile")))
        self.assertEqual(left, ["backups", "config.json"])
        self.assertIn("Nothing to remove", self.do("uninstall", "--yes"))
        self.do("install", "--yes")  # and back again, with the same accounts
        self.assertEqual(list(self.config()["profiles"]), ["personal", "acme", "studio"])

    def test_names_can_be_changed_and_accounts_left_out(self):
        self.do("install", stdin="\nAcme Inc.\n-\ny\n")
        self.assertEqual({k: v["label"] for k, v in self.config()["profiles"].items()}, {"personal": "Personal", "acme-inc": "Acme Inc."})
        self.do("uninstall", "--yes")
        os.remove(self.path(".use-profile/config.json"))
        self.assertIn("Status (type status-2)", self.do("install", "--yes", "--label", "acme=Status", "--skip", "studio"))
        self.assertEqual(list(self.config()["profiles"]), ["personal", "status-2"])  # `use-profile status` must keep working
        self.assertEqual(self.config()["profiles"]["status-2"]["color"], "blue")

    def test_wrong_options_are_refused_before_anything_changes(self):
        before = self.snapshot()
        for args in (["--labl", "a=b"], ["--label", "nobody=X"], ["--skip", "nobody"], ["--label", "acme"], ["--skip"], ["--json"]):
            self.do("install", *args, code=1)
        self.assertEqual(self.snapshot(), before)


class Undo(SetupBase):
    def test_another_tools_wrapper_is_never_replaced_silently_and_comes_back(self):
        theirs = SETTINGS.replace("{\n", '{\n    "claudeCode.claudeProcessWrapper": "/opt/other", // theirs\n', 1)
        self.text(VSCODE, theirs)
        before = self.snapshot()
        self.assertIn("/opt/other", self.do("install", "--yes", code=1))
        self.do("install", stdin="\n\n\nn\n", code=1)
        self.assertEqual(self.snapshot(), before)
        self.do("install", "--yes", "--replace-wrapper")
        self.assertIn(self.path(".use-profile/bin/use-profile"), self.text(VSCODE))
        self.do("uninstall", "--yes")
        self.assertEqual(self.text(VSCODE), theirs)

    def test_uninstall_asks_before_deleting_the_account_list(self):
        self.do("install", "--yes")
        self.assertIn("Kept in ~/.use-profile", self.do("uninstall", stdin="y\n\n"))
        self.assertEqual(list(self.config()["profiles"]), ["personal", "acme", "studio"])
        logins = self.text("keychain.json")
        self.assertIn("Deleted.", self.do("uninstall", stdin="y\n"))  # asked again on its own, since the rest is gone
        self.assertFalse(os.path.exists(self.path(".use-profile")))
        self.assertTrue(os.path.exists(self.path(".claude-acme/.claude.json")))
        self.assertEqual(self.text("keychain.json"), logins)

    def test_saying_no_to_uninstall_never_asks_about_the_list(self):
        self.do("install", "--yes")
        before = self.snapshot()
        self.assertNotIn("Also delete", self.do("uninstall", stdin="n\ny\n", code=1))
        self.assertEqual(self.snapshot(), before)

    def test_uninstall_all_leaves_nothing_and_yes_alone_says_what_stays(self):
        self.do("install", "--yes")
        self.text(".use-profile/mine.txt", "not ours")
        self.assertIn("add --all", self.do("uninstall", "--yes", "--dry-run"))
        self.do("uninstall", "--yes", "--all")
        self.assertEqual(os.listdir(self.path(".use-profile")), ["mine.txt"])  # a file we didn't make
        self.assertEqual((self.text(VSCODE), self.text(".zshrc")), (SETTINGS, ZSHRC))

    def test_settings_that_cannot_be_read_stop_the_install(self):
        self.text(VSCODE, '{ "a": ')
        before = self.snapshot()
        self.assertIn("Fix that file", self.do("install", "--yes", code=1))
        self.assertEqual(self.snapshot(), before)

    def test_no_zshrc_and_no_settings_file_yet(self):
        os.remove(self.path(".zshrc"))
        os.remove(self.path(VSCODE))
        self.do("install", "--yes")
        self.assertEqual(json.loads(self.text(VSCODE)), {"claudeCode.claudeProcessWrapper": self.path(".use-profile/bin/use-profile")})
        self.do("uninstall", "--yes")
        self.assertFalse(os.path.exists(self.path(".zshrc")) or os.path.exists(self.path(VSCODE)))

    def test_no_vscode(self):
        shutil.rmtree(self.path("Library"))
        self.assertIn("only terminals are set up", self.do("install", "--yes"))
        self.assertFalse(os.path.exists(self.path("Library")))

    def test_linked_dotfiles_stay_linked_and_keep_their_permissions(self):
        os.makedirs(self.path("dotfiles"))
        shutil.move(self.path(".zshrc"), self.path("dotfiles/zshrc"))
        os.chmod(self.path("dotfiles/zshrc"), 0o600)
        os.symlink(self.path("dotfiles/zshrc"), self.path(".zshrc"))
        self.do("install", "--yes")
        self.assertTrue(os.path.islink(self.path(".zshrc")))
        self.assertIn("# use-profile", self.text("dotfiles/zshrc"))
        self.assertEqual(os.stat(self.path("dotfiles/zshrc")).st_mode & 0o777, 0o600)

    def test_changes_made_after_install_survive_uninstall(self):
        self.do("install", "--yes")
        self.text(".zshrc", self.text(".zshrc") + "alias g=git\n")
        self.text(VSCODE, self.text(VSCODE).replace('"editor.fontSize": 14', '"editor.fontSize": 16'))
        self.do("uninstall", "--yes")
        self.assertIn("alias g=git", self.text(".zshrc").splitlines())
        self.assertIn('alias ll="ls -l"', self.text(".zshrc").splitlines())
        self.assertEqual(self.text(VSCODE), SETTINGS.replace("14", "16"))

    def test_shared_skills_folder_gets_one_link(self):
        os.makedirs(self.path(".claude/skills"))
        os.symlink(self.path(".claude/skills"), self.path(".claude-acme/skills"))
        out = json.loads(self.do("install", "--yes", "--json", "--skip", "studio"))
        self.assertTrue(out["applied"])
        self.assertEqual(sum("a small plugin in" in c for c in out["changes"]), 1)

    def test_a_cut_short_install_can_be_run_again_and_undone(self):
        os.chmod(self.path("Library/Application Support/Code/User"), 0o555)
        self.assertIn("safe to run the same command again", self.do("install", "--yes", code=1))
        os.chmod(self.path("Library/Application Support/Code/User"), 0o755)
        self.do("install", "--yes")
        self.do("uninstall", "--yes")
        self.assertEqual((self.text(VSCODE), self.text(".zshrc")), (SETTINGS, ZSHRC))


class AfterInstall(SetupBase):
    def test_installed_wrapper_starts_the_right_account(self):
        self.do("install", "--yes")
        self.do("use", "acme")
        r = subprocess.run([self.path(".use-profile/bin/use-profile"), "/usr/bin/env"], cwd=self.path("code/Side"), capture_output=True, text=True,
                           env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"})
        self.assertIn("CLAUDE_CONFIG_DIR=" + self.path(".claude-acme"), r.stdout)
        self.assertIn("USE_PROFILE_BIN=" + self.path(".use-profile/bin/use-profile"), r.stdout)

    def zsh(self, script):
        r = subprocess.run(["/bin/zsh", "-ic", script], cwd=self.path("code/Side"), capture_output=True, text=True, start_new_session=True,
                           env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "TERM": "xterm"})
        return r.stdout + r.stderr

    def test_new_terminal_has_the_command_and_an_open_one_survives_uninstall(self):
        self.do("install", "--yes")
        out = self.zsh(f'use-profile; use-profile acme; echo "[$CLAUDE_CONFIG_DIR]"; use-profile profiles; "{PROGRAM}" uninstall --yes >/dev/null; cd /; echo still-here')
        self.assertIn("This terminal uses Personal (follows the folder)", out)
        self.assertIn(f"[{self.path('.claude-acme')}]", out)
        self.assertIn("studio\tStudio", out)
        self.assertTrue(out.strip().endswith("still-here"), out)

    def test_a_terminal_opened_before_setup_gets_one_line_not_the_help(self):
        before = self.run_in("Side")
        self.assertEqual((before.returncode, before.stdout), (1, ""))
        self.assertEqual(before.stderr, "use-profile isn't set up yet. Run: use-profile install\nFor every command: use-profile help\n")
        self.do("install", "--yes")
        after = self.run_in("Side")
        self.assertEqual((after.returncode, after.stdout), (1, ""))
        self.assertEqual(after.stderr, "This terminal was opened before use-profile was set up. Open a new terminal, then run it again.\nFor every command: use-profile help\n")
        self.assertIn("Every day", self.run_in("Side", "help").stdout)

    def test_a_name_that_does_not_exist_says_how_to_create_it(self):
        self.do("install", "--yes")
        for args in (("use", "other"), ("other",)):
            r = self.run_in("Side", *args)
            self.assertEqual(r.returncode, 1)
            self.assertIn('There is no profile called "other". Yours are: personal, acme', r.stderr)
            self.assertIn("To create it: use-profile add other", r.stderr)
        self.assertIn("Acme", self.do("use", "ACME"))

    def test_before_install_every_command_says_what_to_run(self):
        self.assertIn("Run: use-profile install", self.do("status", code=1))
        self.assertIn("use-profile install", self.do("help"))


if __name__ == "__main__":
    unittest.main()

"""Tests for what setup and `add` ask a person at a keyboard: new profiles, folders, the default for all others, and signing in."""
import json
import os
import pty
import re
import select
import shutil
import signal
import sys
import time
import unittest

from test_install import SetupBase
from test_use_profile import PROGRAM

NAME = "Create another profile?"
FOLDER = "by default in a folder?"
OTHERS = "Which profile should all other folders use?"
GO = "Make these changes? [y/N]"
SIGN_IN = "Sign in to"
COLOR = re.compile("\x1b\\[[0-9]*m")

# Like the real one: `auth login` keeps the login under the folder in CLAUDE_CONFIG_DIR. Who signs in is read from logins.json, one per try.
FAKE_CLAUDE = "#!" + sys.executable + r""" -IS
import hashlib, json, os, signal, sys, time
home = os.environ["HOME"]
folder = os.environ.get("CLAUDE_CONFIG_DIR", "")
def load(p):
    return json.load(open(p)) if os.path.exists(p) else {}
if sys.argv[1:] != ["auth", "login"]:
    sys.exit(9)
with open(os.path.join(home, "asked.txt"), "a") as f:
    f.write((folder or "main") + "\n")
tries = load(os.path.join(home, "logins.json")) or []
if not tries:
    print("Login failed"); sys.exit(1)
email, org = tries.pop(0)
json.dump(tries, open(os.path.join(home, "logins.json"), "w"))
if email == "wait":
    print("waiting for the browser", flush=True); time.sleep(20); sys.exit(1)
state = os.path.join(folder, ".claude.json") if folder else os.path.join(home, ".claude.json")
data = load(state); data["oauthAccount"] = {"emailAddress": email, "organizationUuid": org}
json.dump(data, open(state, "w"))
store = os.path.join(home, "keychain.json"); keys = load(store)
tail = "-" + hashlib.sha256(folder.encode()).hexdigest()[:8] if folder else ""
keys[f"Claude Code-credentials{tail}|"] = json.dumps({"claudeAiOauth": {"accessToken": "new", "refreshToken": "new"}})
json.dump(keys, open(store, "w"))
print("Login successful.")
"""


class Person(SetupBase):
    def setUp(self):
        super().setUp()
        for d in (".claude-acme", ".claude-studio"):  # a new user has one account
            shutil.rmtree(self.path(d))
        self.claude = self.path("fakebin/claude")
        self.text("fakebin/claude", FAKE_CLAUDE)
        os.chmod(self.claude, 0o755)

    def logins(self, *who):
        self.text("logins.json", json.dumps(who))

    def talk(self, *args, answers=(), folder="Side", code=0, env=None):
        """Runs the program in a terminal and types each answer once its question shows. Every question has to come, in this order."""
        pid, tty = pty.fork()
        if pid == 0:
            os.chdir(self.path("code/" + folder))
            os.execve(PROGRAM, [PROGRAM, *args], {"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin", "SHELL": "/bin/zsh", "TERM": "xterm", **(env or {})})
        out, seen, left, deadline = "", 0, list(answers), time.time() + 60
        while time.time() < deadline:
            plain = COLOR.sub("", out)
            if left and left[0][0] in plain[seen:]:
                seen = plain.index(left[0][0], seen) + len(left[0][0])
                os.write(tty, left.pop(0)[1].encode())
            if select.select([tty], [], [], 0.05)[0]:
                try:
                    data = os.read(tty, 4096)
                except OSError:
                    break
                if not data:
                    break
                out += data.decode()
        else:
            os.kill(pid, signal.SIGKILL)
        status = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
        os.close(tty)
        self.assertEqual(left, [], out)
        self.assertEqual(status, code, out)
        out = out.replace("\r\n", "\n")
        return out if type(self) is Colors else COLOR.sub("", out)

    def starts_on(self, folder):
        return self.profile(folder)


class Setup(Person):
    def test_skipping_everything_gives_the_same_as_yes(self):
        out = self.talk("install", answers=[("Personal (me@personal):", "\n"), (NAME, "\n"), (GO, "y\n")])
        self.assertNotIn(OTHERS, out)
        self.assertNotIn(SIGN_IN, out)
        asked = self.config()
        shutil.rmtree(self.path(".use-profile"))
        self.do("install", "--yes")
        self.assertEqual(self.config(), asked)

    def test_one_run_creates_profiles_sets_folders_and_signs_in(self):
        self.logins(["me@acme.test", "org-acme"], ["me@studio.test", "org-studio"])
        before = json.loads(self.text("keychain.json"))["Claude Code-credentials|"]
        out = self.talk("install", answers=[("Personal (me@personal):", "\n"), (NAME, "Acme\n"), (FOLDER, "~/code/Clients\n"), (NAME, "side project\n"), (FOLDER, "\n"),
                                            (NAME, "\n"), (OTHERS, "\n"), (GO, "y\n"), (SIGN_IN + " Acme now?", "\n"), (SIGN_IN + " Side Project now?", "y\n")])
        self.assertIn("Acme: signed in as me@acme.test", out)
        self.assertIn("Side Project: signed in as me@studio.test", out)
        c = self.config()
        self.assertEqual({n: (p["label"], p["configDir"], p["color"]) for n, p in c["profiles"].items()}, {
            "personal": ("Personal", "~/.claude", "green"), "acme": ("Acme", "~/.claude-acme", "blue"), "side-project": ("Side Project", "~/.claude-side-project", "purple")})
        self.assertEqual((c["defaultProfile"], c["folders"]), ("personal", [{"path": "~/code/Clients", "profile": "acme"}]))
        self.assertEqual([self.starts_on("Clients"), self.starts_on("Side")], ["acme", "personal"])
        self.assertEqual(os.readlink(self.path(".claude-acme/projects")), self.path(".claude/projects"))
        self.assertTrue(os.path.exists(self.path(".claude-acme/skills/use-profile/hooks/register.tsx")))
        self.assertEqual(self.text("asked.txt").split(), [self.path(".claude-acme"), self.path(".claude-side-project")])
        self.assertEqual(json.loads(self.text("keychain.json"))["Claude Code-credentials|"], before)  # Personal's login is not touched
        self.assertNotIn(NAME, self.talk("install"))  # only the first time

    def test_no_at_the_end_changes_nothing(self):
        before = self.snapshot()
        self.talk("install", answers=[("Personal (me@personal):", "\n"), (NAME, "Acme\n"), (FOLDER, "~/code/Clients\n"), (NAME, "\n"), (OTHERS, "acme\n"), (GO, "n\n")], code=1)
        self.assertEqual(self.snapshot(), before)

    def test_wrong_answers_say_why_and_ask_again(self):
        self.text("code/a-file", "")
        os.makedirs(self.path("code/With Space"))
        os.makedirs(self.path(".claude-taken/stuff"))
        out = self.talk("install", answers=[
            ("Personal (me@personal):", "\n"), (NAME, "personal\n"), ("already have a profile called personal", ""), (NAME, "add\n"), ("already a use-profile command", ""),
            (NAME, "!!!\n"), ("letter or a digit", ""), (NAME, "taken\n"), ("holds other things", ""), (NAME, "Acme\n"),
            (FOLDER, "~/nope\n"), ("There is no folder ~/nope", ""), (FOLDER, "~/code/a-file\n"), ("There is no folder ~/code/a-file", ""), (FOLDER, "~/code/With\\ Space\n"),
            (NAME, "Beta\n"), (FOLDER, "'~/code/With Space'\n"), ("already the folder of Acme", ""), (FOLDER, "\n"), (NAME, "\n"),
            (OTHERS, "nobody\n"), ('no profile called "nobody"', ""), (OTHERS, "ACME\n"), (GO, "y\n"), (SIGN_IN, "n\n"), (SIGN_IN, "n\n")])
        self.assertIn("use-profile login claude", out)
        c = self.config()
        self.assertEqual((c["defaultProfile"], c["folders"]), ("acme", [{"path": "~/code/With Space", "profile": "acme"}]))
        self.assertFalse(os.path.exists(self.path("asked.txt")))

    def test_nobody_at_the_keyboard_gets_no_new_questions(self):
        for args, stdin in ((("install", "--dry-run"), None), (("install", "--yes", "--json"), None)):
            out = self.do(*args, stdin=stdin)
            self.assertNotIn(NAME, out)
        shutil.rmtree(self.path(".use-profile"))
        self.assertNotIn(NAME, self.do("install", stdin="\ny\n"))
        out = self.do("add", "Acme", stdin="")
        self.assertNotIn(FOLDER, out)
        self.assertNotIn(SIGN_IN + " Acme now?", out)
        self.assertFalse(os.path.exists(self.path("asked.txt")))
        self.assertIn("your own terminal", self.do("login", "claude", stdin="", code=1))


class SigningIn(Person):
    def setUp(self):
        super().setUp()
        self.do("install", "--yes")

    def test_add_asks_for_a_folder_and_signs_in(self):
        self.logins(["me@acme.test", "org-acme"])
        out = self.talk("add", "Acme", answers=[(FOLDER, "~/code/Clients\n"), (SIGN_IN + " Acme now?", "\n")])
        self.assertIn("Acme: signed in as me@acme.test", out)
        self.assertEqual(self.starts_on("Clients"), "acme")

    def test_a_folder_left_by_a_profile_that_is_gone_is_asked_about_not_a_crash(self):
        c = self.config()
        c["folders"] = [{"path": "~/code/Side", "profile": "old"}]
        self.write(".use-profile/config.json", c)
        self.assertIn("already the folder of old", self.talk("add", "acme", answers=[(FOLDER, "~/code/Side\n"), (FOLDER, "\n"), (SIGN_IN, "n\n")]))

    def test_closed_browser_and_ctrl_c_keep_the_profile_and_say_how_to_sign_in_later(self):
        out = self.talk("add", "Acme", answers=[(FOLDER, "\n"), (SIGN_IN, "y\n")])
        self.assertIn("Acme isn't signed in yet", out)
        self.assertIn("use-profile login claude", out)
        self.logins(["wait", ""])
        out = self.talk("add", "Beta", answers=[(FOLDER, "\n"), (SIGN_IN, "y\n"), ("waiting for the browser", "\x03")])
        self.assertIn("Beta isn't signed in yet", out)
        self.assertEqual(list(self.config()["profiles"]), ["personal", "acme", "beta"])

    def test_the_same_account_twice_warns_and_can_be_tried_again_or_kept(self):
        self.logins(["me@personal", "org-personal"], ["me@acme.test", "org-acme"])
        out = self.talk("add", "Acme", answers=[(FOLDER, "\n"), (SIGN_IN, "y\n"), ("Personal already uses me@personal", ""), ("Try again", "y\n")])
        self.assertIn("Acme: signed in as me@acme.test", out)
        self.logins(["me@personal", "org-other"])
        out = self.talk("add", "Beta", answers=[(FOLDER, "\n"), (SIGN_IN, "y\n"), ("different organization", ""), ("Try again", "\n")])
        self.assertIn("Beta: signed in as me@personal", out)

    def test_login_claude_signs_in_the_profile_of_this_terminal(self):
        self.do("add", "Acme")
        self.logins(["me@acme.test", "org-acme"])
        self.assertIn("Acme: signed in as me@acme.test", self.talk("login", "claude", env={"CLAUDE_PROFILE_PIN": "acme"}))
        self.talk("login", "claude", answers=[("Personal is already signed in as me@personal. Sign in again?", "\n")])
        self.assertEqual(self.text("asked.txt").split(), [self.path(".claude-acme")])

    def test_claude_inside_the_vscode_extension_is_enough(self):
        inside = ".vscode/extensions/anthropic.claude-code-2/resources/native-binary/claude"
        os.makedirs(os.path.dirname(self.path(inside)))
        shutil.move(self.claude, self.path(inside))
        self.write(".vscode/extensions/extensions.json", [{"identifier": {"id": "other.thing"}, "relativeLocation": "other"},
                                                          {"identifier": {"id": "Anthropic.claude-code"}, "relativeLocation": "anthropic.claude-code-2"}])
        self.logins(["me@acme.test", "org-acme"])
        self.assertIn("signed in as me@acme.test", self.talk("add", "Acme", answers=[(FOLDER, "\n"), (SIGN_IN, "y\n")]))
        shutil.rmtree(self.path(".vscode"))
        out = self.talk("add", "Beta", answers=[(FOLDER, "\n")])
        self.assertNotIn(SIGN_IN + " Beta now?", out)
        self.assertIn("/use-profile beta", out)


class Colors(Person):
    def test_only_in_a_terminal_and_never_with_no_color_or_json(self):
        green, blue, red = "\x1b[32m", "\x1b[94m", "\x1b[31m"
        out = self.talk("install", answers=[("Personal (me@personal):", "\n"), (NAME, "Acme\n"), (FOLDER, "\n"), (NAME, "\n"), (OTHERS, "\n"), (GO, "y\n"), (SIGN_IN, "n\n")])
        self.assertIn(f"{blue}Acme", out)
        self.assertIn("use-profile color acme purple", out.replace("\x1b[1m", "").replace("\x1b[0m", ""))
        out = self.talk("list")
        self.assertIn(f"{green}Personal", out)
        self.assertIn(f"{blue}Acme", out)
        out = self.talk("doctor", code=1)
        self.assertIn(f"{green}✓", out)
        self.assertIn(f"{red}✗", out)
        for args, env in ((("list",), {"NO_COLOR": "1"}), (("list",), {"TERM": "dumb"}), (("list", "--json"), {}), (("doctor", "--json"), {}), (("folder",), {"NO_COLOR": "1"})):
            self.assertNotIn("\x1b", self.talk(*args, env=env, code=1 if args[0] == "doctor" else 0))
        for args in (("list",), ("folder",), ("status", "all"), ("help",)):
            self.assertNotIn("\x1b", self.do(*args))


class EveryOtherFolder(Person):
    def setUp(self):
        super().setUp()
        self.do("install", "--yes")
        self.do("add", "Acme")

    def test_folder_all_sets_the_default_and_none_goes_back(self):
        self.do("folder", self.path("code/Clients"), "personal")
        self.assertIn("all other folders", self.do("folder", "all", "ACME"))
        self.assertEqual([self.starts_on("Side"), self.starts_on("Clients")], ["acme", "personal"])
        self.assertIn("all other folders\tacme", self.do("folder"))
        self.assertIn("Nothing changed", self.do("folder", "all", "personal", "--dry-run"))
        self.assertEqual(self.config()["defaultProfile"], "acme")
        self.do("folder", "all", "none")
        self.assertEqual(self.starts_on("Side"), "personal")

    def test_the_main_profile_keeps_history_and_the_computers_logins(self):
        self.do("folder", "all", "acme")
        self.do("add", "Beta")
        self.assertEqual(os.readlink(self.path(".claude-beta/projects")), self.path(".claude/projects"))
        self.do("login", "railway", env={"CLAUDE_PROFILE_PIN": "acme"}, stdin="secret-1\n")  # not the computer's login
        self.assertEqual(self.config()["tools"]["railway"]["accounts"], ["acme"])

    def test_removing_the_default_hands_it_to_the_main_profile(self):
        self.do("add", "Beta")
        self.do("folder", "all", "beta")
        self.assertIn("Personal becomes the default for all other folders", self.do("remove", "beta"))
        self.assertEqual(self.starts_on("Side"), "personal")


if __name__ == "__main__":
    unittest.main()

"""Tests that use-profile can't be led to delete, leak or run the wrong thing."""
import os
import shutil
import subprocess
import tempfile
import unittest

from test_accounts import Installed

PIN = {"CLAUDE_PROFILE_PIN": "acme"}


class Folders(Installed):
    def test_a_folder_that_holds_other_things_never_becomes_an_account(self):
        self.text("Documents/taxes.txt", "precious")
        self.text(".claude-mem/data.db", "another tool's")
        before = self.snapshot()
        for args in (["docs", "--from", "~/Documents"], ["mem"], ["all", "--from", "~"], ["up", "--from", ".."]):
            self.do("add", *args, code=1)
        self.assertEqual(self.snapshot(), before)

    def test_delete_refuses_a_folder_that_is_more_than_an_account(self):
        self.text("Documents/taxes.txt", "precious")
        self.text("Work/.claude.json", "{}")
        self.text("Work/report.txt", "precious")
        config = self.config()
        for name, folder in (("docs", "~/Documents"), ("work", "~/Work"), ("all", "~")):
            config["profiles"][name] = {"label": name, "configDir": folder}
        self.write(".use-profile/config.json", config)
        for name in ("docs", "work", "all"):
            self.assertIn("won't delete it", self.do("remove", name, "--delete", "--yes", code=1))
        self.assertEqual((self.text("Documents/taxes.txt"), self.text("Work/report.txt")), ("precious", "precious"))

    def test_the_home_folder_is_never_the_settings_folder(self):
        for command in ("install", "uninstall"):
            self.assertIn("can't be your home folder", self.do(command, "--yes", env={"USE_PROFILE_HOME": self.home}, code=1))


class Private(Installed):
    def mode(self, rel):
        return os.stat(self.path(rel)).st_mode & 0o777

    def test_only_you_can_open_the_settings_folder(self):
        self.assertEqual(self.mode(".use-profile"), 0o700)
        os.chmod(self.path(".use-profile"), 0o755)  # as version 0.1.0 left it
        self.do("install", "--yes")
        self.assertEqual(self.mode(".use-profile"), 0o700)


class Names(Installed):
    def test_a_config_name_that_could_run_something_is_refused(self):
        good = self.config()
        tool = {"kind": "key", "env": "X_KEY", "accounts": []}
        for tools in ({"a/../../b": tool}, {"x": {**tool, "env": "A;touch hacked"}}, {"x": {**tool, "overrides": ["$(id)"]}}, {"x": {**tool, "command": "a;b"}}):
            self.write(".use-profile/config.json", {**good, "tools": tools})
            self.do("env", "acme", code=1)
        self.write(".use-profile/config.json", {**good, "profiles": {**good["profiles"], "../x": {"label": "X", "configDir": "~/.claude-x"}}})
        self.do("env", "acme", code=1)

    def test_labels_and_folders_with_odd_characters_stay_text(self):
        odd = "It's $(touch hacked) `touch hacked` \"x\""
        config = self.config()
        config["profiles"]["acme"]["label"] = odd
        self.write(".use-profile/config.json", config)
        out = subprocess.run(["/bin/zsh", "-fc", f'eval "$({self.path(".use-profile/bin/use-profile")} env acme)"; print -r -- "$CLAUDE_PROFILE_LABEL"'], cwd=self.home,
                             env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"}, capture_output=True, text=True)
        self.assertEqual(out.stdout.strip(), odd, out.stderr)
        self.assertFalse(os.path.exists(self.path("hacked")))


class Keys(Installed):
    def key(self):
        return self.wrapped_env("Side", env=PIN).get("RAILWAY_API_TOKEN")

    def test_any_key_comes_back_exactly_and_a_new_one_replaces_it(self):
        for key in ('a"b\\c', "it's $HOME `id`", "k" * 3000):
            self.do("login", "railway", env=PIN, stdin=key + "\n")
            self.assertEqual(self.key(), key)

    def test_a_key_that_is_too_long_leaves_the_old_one(self):
        self.do("login", "railway", env=PIN, stdin="old\n")
        self.assertIn("too long", self.do("login", "railway", env=PIN, stdin="k" * 5000 + "\n", code=1))
        self.assertEqual(self.key(), "old")

    def test_the_released_program_uses_the_macs_own_security_program(self):
        folder = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, folder)
        built = os.path.join(folder, "use-profile")
        subprocess.run(["go", "build", "-o", built, "."], cwd=os.path.dirname(os.path.dirname(os.path.abspath(__file__))), check=True)
        with open(os.path.join(self.bin, "security"), "w") as f:  # one that shouts when it is run
            f.write(f"#!/bin/sh\ntouch '{self.home}/fooled'\n")
        subprocess.run([built, "find"], env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"}, capture_output=True)
        self.assertFalse(os.path.exists(self.path("fooled")))


if __name__ == "__main__":
    unittest.main()

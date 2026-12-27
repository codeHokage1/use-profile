"""Tests for the built program (dist/use-profile, or $TEST_PROGRAM). Each test runs it against a throwaway HOME and a fake
`security` (Keychain), so nothing on the machine is read or changed.  Run: /usr/bin/python3 -m unittest -v"""
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

PROGRAM = os.path.abspath(os.environ.get("TEST_PROGRAM") or os.path.join(os.path.dirname(__file__), "..", "dist", "use-profile"))
if "main.security=security" not in subprocess.run(["go", "version", "-m", PROGRAM], capture_output=True, text=True).stdout:
    sys.exit(f"{PROGRAM} would use the real Keychain. Build it as tests/run.sh does.")

FAKE_SECURITY = "#!" + sys.executable + r""" -IS
import json, os, sys
store = os.path.join(os.environ["HOME"], "keychain.json")
data = json.load(open(store)) if os.path.exists(store) else {}
a = sys.argv[1:]
def arg(flag):
    return a[a.index(flag) + 1] if flag in a else None
if a[:1] == ["find-generic-password"]:
    key = f"{arg('-s')}|{arg('-a') or ''}"
    if key in data:
        print(data[key]); sys.exit(0)
    sys.exit(44)
if a[:1] == ["delete-generic-password"]:
    key = f"{arg('-s')}|{arg('-a') or ''}"
    if key not in data:
        sys.exit(44)
    del data[key]
    with open(store, "w") as f:
        json.dump(data, f)
    sys.exit(0)
if a[:1] == ["-i"]:
    import shlex
    parts = shlex.split(sys.stdin.read())
    s, acct, w = parts[parts.index("-s") + 1], parts[parts.index("-a") + 1], parts[parts.index("-w") + 1]
    data[f"{s}|{acct}"] = w
    json.dump(data, open(store, "w")); sys.exit(0)
sys.exit(1)
"""


class Base(unittest.TestCase):
    def setUp(self):
        self.home = os.path.realpath(tempfile.mkdtemp())
        self.bin = os.path.join(self.home, "fakebin")
        os.makedirs(self.bin)
        with open(os.path.join(self.bin, "security"), "w") as f:
            f.write(FAKE_SECURITY)
        os.chmod(os.path.join(self.bin, "security"), 0o755)
        for cmd in ("railway", "wrangler", "show-env"):
            with open(os.path.join(self.bin, cmd), "w") as f:
                f.write('#!/bin/sh\necho "ran $0 $* token=${RAILWAY_API_TOKEN:-}${CLOUDFLARE_API_TOKEN:-}"\n')
            os.chmod(os.path.join(self.bin, cmd), 0o755)
        g = os.path.join(self.home, "code")
        for d in ("Clients/fde/studio/earth", "Clients/fde/studio-old", "Clients2", "Clients/accounting-agents", "Side"):
            os.makedirs(os.path.join(g, d))
        for d in (".claude/projects/p", ".claude-acme", ".claude-studio"):
            os.makedirs(os.path.join(self.home, d))
        for d in (".claude-acme", ".claude-studio"):
            os.symlink(os.path.join(self.home, ".claude/projects"), os.path.join(self.home, d, "projects"))
        self.write(".claude.json", {"oauthAccount": {"organizationUuid": "org-personal", "emailAddress": "me@personal"}})
        self.write(".claude-acme/.claude.json", {"oauthAccount": {"organizationUuid": "org-acme", "emailAddress": "me@acme.test"},
                                                    "mcpServers": {"browsermcp": {"command": "npx"}}})
        self.claude_login(".claude", {"accessToken": "a", "refreshToken": "r"})
        self.claude_login(".claude-acme", {"accessToken": "a", "refreshToken": "r"})
        self.write(".use-profile/config.json", {
            "defaultProfile": "personal",
            "profiles": {
                "personal": {"label": "Personal", "configDir": "~/.claude", "color": "green"},
                "acme": {"label": "Acme", "configDir": "~/.claude-acme", "color": "blue"},
                "studio": {"label": "Studio", "configDir": "~/.claude-studio", "color": "purple"},
            },
            "folders": [
                {"path": "~/code/Clients/fde/studio", "profile": "studio"},
                {"path": "~/code/Clients", "profile": "acme"},
            ],
            "sharedMcpServers": {"browsermcp": {"command": "npx", "args": ["@browsermcp/mcp"]}},
            "tools": {
                "gh": {"kind": "folder", "env": "GH_CONFIG_DIR", "machineOwner": "personal"},
                "railway": {"kind": "key", "env": ["RAILWAY_API_TOKEN"], "command": "railway"},
                "cloudflare": {"kind": "key", "env": ["CLOUDFLARE_API_TOKEN"], "command": "wrangler", "machineOwner": "personal"},
            },
        })

    def tearDown(self):
        shutil.rmtree(self.home)

    def write(self, rel, data):
        p = os.path.join(self.home, rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "w") as f:
            json.dump(data, f)

    def claude_login(self, folder, oauth):
        """What Claude Code itself keeps in the Keychain for a profile. Signing out empties the tokens but keeps the entry."""
        path = os.path.join(self.home, "keychain.json")
        data = {}
        if os.path.exists(path):
            with open(path) as f:
                data = json.load(f)
        tail = "" if folder == ".claude" else "-" + hashlib.sha256(os.path.join(self.home, folder).encode()).hexdigest()[:8]
        data[f"Claude Code-credentials{tail}|"] = json.dumps({"claudeAiOauth": oauth})
        self.write("keychain.json", data)

    def session(self, sid, org):
        with open(os.path.join(self.home, ".claude/projects/p", f"{sid}.jsonl"), "w") as f:
            f.write(json.dumps({"type": "session-owner", "organizationUuid": org, "sessionId": sid}) + "\n")

    def run_in(self, folder, *args, env=None, stdin=None):
        e = {"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"}
        e.update(env or {})
        return subprocess.run([PROGRAM, *args], cwd=os.path.join(self.home, "code", folder), env=e, capture_output=True,
                              text=True, input=stdin, start_new_session=True)  # no terminal, so key prompts read stdin

    def wrapped_env(self, folder, *extra, env=None):
        r = self.run_in(folder, "/bin/sh", "-c", "/usr/bin/env", "sh", *extra, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        return dict(line.split("=", 1) for line in r.stdout.splitlines() if "=" in line)

    def profile(self, folder, *extra, env=None):
        return self.wrapped_env(folder, *extra, env=env)["CLAUDE_PROFILE"]


class FolderDefaults(Base):
    def test_folder_rules_and_lookalikes(self):
        self.assertEqual(self.profile("Clients/fde/studio/earth"), "studio")
        self.assertEqual(self.profile("Clients/accounting-agents"), "acme")
        self.assertEqual(self.profile("Clients/fde/studio-old"), "acme")
        self.assertEqual(self.profile("Clients2"), "personal")
        self.assertEqual(self.profile("Side"), "personal")

    def test_personal_leaves_claude_config_dir_unset(self):
        self.assertNotIn("CLAUDE_CONFIG_DIR", self.wrapped_env("Side", env={"CLAUDE_CONFIG_DIR": "/stale"}))
        self.assertEqual(self.wrapped_env("Clients")["CLAUDE_CONFIG_DIR"], os.path.join(self.home, ".claude-acme"))


class Switching(Base):
    def test_window_choice_only_moves_its_own_folder(self):
        self.run_in("Side", "use", "acme")
        self.run_in("Side", "use", "personal")
        self.assertEqual(self.profile("Clients"), "acme")
        self.run_in("Clients", "use", "studio")
        self.assertEqual(self.profile("Clients/accounting-agents"), "studio")
        self.assertEqual(self.profile("Side"), "personal")
        self.run_in("Clients", "use", "default")
        self.assertEqual(self.profile("Clients"), "acme")

    def test_switch_reports_new_tabs_and_missing_login(self):
        r = self.run_in("Clients", "use", "studio")
        self.assertIn("New tabs in Clients: Studio (switched).", r.stdout)
        self.assertIn("Studio isn't logged in yet", r.stdout)
        info = json.loads(self.run_in("Clients", "use", "acme", "--json").stdout)
        self.assertEqual((info["profile"], info["why"], info["loggedIn"]), ("acme", "switched", True))

    def test_typo_changes_nothing(self):
        r = self.run_in("Clients", "use", "persnal")
        self.assertEqual(r.returncode, 1)
        self.assertIn("Usage", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.home, ".use-profile/choices.json")))

    def test_terminal_pin_beats_folder_and_saved_choice(self):
        self.run_in("Clients", "use", "acme")
        self.assertEqual(self.profile("Clients", env={"CLAUDE_PROFILE_PIN": "studio"}), "studio")

    def test_env_lines_for_terminal(self):
        r = self.run_in("Clients", "env", "studio")
        self.assertIn("export CLAUDE_PROFILE_PIN='studio'", r.stdout)
        self.assertIn("export CLAUDE_PROFILE='studio'", r.stdout)
        r = self.run_in("Clients", "env", "default", env={"CLAUDE_PROFILE_PIN": "studio"})
        self.assertIn("unset CLAUDE_PROFILE_PIN", r.stdout)
        self.assertIn("export CLAUDE_PROFILE='acme'", r.stdout)


class Reopen(Base):
    def test_reopened_session_uses_its_org_whatever_the_choice(self):
        self.session("s-acme", "org-acme")
        self.session("s-pers", "org-personal")
        self.run_in("Clients", "use", "studio")
        self.assertEqual(self.profile("Clients", "--resume=s-acme"), "acme")
        self.assertEqual(self.profile("Clients", "--resume", "s-pers"), "personal")
        self.assertEqual(self.profile("Side", "-r", "s-acme", env={"CLAUDE_PROFILE_PIN": "personal"}), "acme")

    def test_unknown_org_refuses(self):
        self.session("s-x", "org-nobody")
        r = self.run_in("Clients", "/bin/sh", "-c", "/usr/bin/env", "sh", "--resume=s-x")
        self.assertEqual(r.returncode, 3)
        self.assertIn("org-nobody", r.stderr)

    def test_unknown_session_falls_back_to_folder(self):
        self.assertEqual(self.profile("Clients", "--resume=missing"), "acme")


class Tools(Base):
    def test_folder_tool_owner_keeps_machine_login_others_get_own_folder(self):
        self.assertNotIn("GH_CONFIG_DIR", self.wrapped_env("Side", env={"GH_CONFIG_DIR": "/stale"}))
        self.assertEqual(self.wrapped_env("Clients")["GH_CONFIG_DIR"], os.path.join(self.home, ".claude-acme/tools/gh"))

    def test_key_tool_without_login_is_blocked_never_borrowed(self):
        r = self.run_in("Side", "/bin/sh", "-c", "railway whoami")
        self.assertEqual(r.returncode, 1)
        self.assertIn("no login for profile personal", r.stderr)
        r = self.run_in("Clients", "/bin/sh", "-c", "wrangler whoami")
        self.assertIn("no login for profile acme", r.stderr)

    def test_machine_wide_login_command_is_blocked_for_non_owners(self):
        r = self.run_in("Clients/fde/studio", "/bin/sh", "-c", "railway login")
        self.assertEqual(r.returncode, 1)
        self.assertIn("would change the one railway login", r.stderr)
        r = self.run_in("Side", "/bin/sh", "-c", "wrangler login")
        self.assertIn("ran ", r.stdout)  # Personal owns the machine Cloudflare login

    def test_login_saves_key_for_this_profile_only(self):
        r = self.run_in("Clients", "login", "railway", stdin="")
        self.assertNotEqual(r.returncode, 0)  # empty input saves nothing
        r = self.run_in("Clients", "login", "railway", stdin='tok"en\\1\n')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("tok", r.stdout + r.stderr)
        r = self.run_in("Clients", "/bin/sh", "-c", "railway whoami")
        self.assertIn('token=tok"en\\1', r.stdout)
        r = self.run_in("Side", "/bin/sh", "-c", "railway whoami")
        self.assertIn("no login for profile personal", r.stderr)


class Connectors(Base):
    def test_shared_connector_added_only_where_missing(self):
        r = self.run_in("Clients/fde/studio", "/bin/echo", "claude-x")
        self.assertEqual(r.stdout.strip(), "claude-x")  # not a claude program: nothing appended
        os.symlink("/bin/echo", os.path.join(self.bin, "claude"))
        r = self.run_in("Clients/fde/studio", "claude")
        self.assertIn("--mcp-config", r.stdout)
        r = self.run_in("Clients", "claude")  # Acme already has browsermcp
        self.assertNotIn("--mcp-config", r.stdout)

    def test_shared_connector_goes_first_so_subcommands_still_work(self):
        # VS Code's sign-in check runs `claude auth status`, which refuses --mcp-config after the subcommand.
        os.symlink("/bin/echo", os.path.join(self.bin, "claude"))
        words = self.run_in("Clients/fde/studio", "claude", "auth", "status").stdout.split()
        self.assertTrue(words[0].startswith("--mcp-config="), words)
        self.assertEqual(words[1:], ["auth", "status"])


    def test_status_lists_claude_ai_then_claude_code_connectors_then_tools(self):
        out = self.run_in("Clients", "status").stdout
        heads = [out.index(h) for h in ("claude.ai connectors", "Claude connectors", "Command-line tools")]
        self.assertEqual(heads, sorted(heads), out)

    def test_status_never_passes_a_projects_control_codes_to_the_terminal(self):
        self.write("code/Side/.mcp.json", {"mcpServers": {"bad\x1b]0;owned\x07\nPersonal \u202e\u009bname": {"command": "x"}}})
        out = self.run_in("Side", "status").stdout
        self.assertIn("    bad]0;ownedPersonal name", out)
        self.assertFalse([c for c in out if c != "\n" and not c.isprintable()])


class Label(Base):
    def test_current_label(self):
        r = self.run_in("Clients", "current", "--json", env={"CLAUDE_CONFIG_DIR": os.path.join(self.home, ".claude-acme")})
        info = json.loads(r.stdout)
        self.assertEqual((info["label"], info["email"], info["color"]), ("Acme", "me@acme.test", "suggestion"))
        r = self.run_in("Clients", "current", env={"CLAUDE_CONFIG_DIR": os.path.join(self.home, ".claude-studio")})
        self.assertEqual(r.stdout.strip(), "Studio · not logged in")

    def test_signed_out_account_is_reported_although_its_email_is_still_saved(self):
        env = {"CLAUDE_CONFIG_DIR": os.path.join(self.home, ".claude-acme")}
        self.assertTrue(json.loads(self.run_in("Clients", "current", "--json", env=env).stdout)["signedIn"])
        self.claude_login(".claude-acme", {"accessToken": "", "refreshToken": "", "expiresAt": 0})
        info = json.loads(self.run_in("Clients", "current", "--json", env=env).stdout)
        self.assertEqual((info["email"], info["signedIn"]), ("me@acme.test", False))
        self.assertIn("signed out", self.run_in("Clients", "current", env=env).stdout)
        self.assertFalse(json.loads(self.run_in("Clients", "use", "--json").stdout)["loggedIn"])
        self.assertIn("Claude login missing", self.run_in("Clients", "status").stdout)

    def test_unreadable_keychain_is_not_called_signed_out(self):
        with open(os.path.join(self.bin, "security"), "w") as f:
            f.write("#!/bin/sh\nexit 36\n")  # locked, not missing
        env = {"CLAUDE_CONFIG_DIR": os.path.join(self.home, ".claude-acme")}
        self.assertTrue(json.loads(self.run_in("Clients", "current", "--json", env=env).stdout)["signedIn"])


class Terminal(Base):
    def test_claude_in_a_terminal_gets_the_shared_connector(self):
        os.symlink("/bin/echo", os.path.join(self.bin, "claude"))
        os.makedirs(os.path.join(self.home, ".use-profile/bin"))
        os.symlink(PROGRAM, os.path.join(self.home, ".use-profile/bin/use-profile"))
        script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "shell", "use-profile.zsh")
        r = subprocess.run(["/bin/zsh", "-f", "-c", f"source '{script}'; claude hello"], text=True, capture_output=True,
                           cwd=os.path.join(self.home, "code/Clients/fde/studio"),
                           env={"HOME": self.home, "PATH": f"{self.bin}:/usr/bin:/bin"})
        self.assertRegex(r.stdout, r"^--mcp-config=\S+ hello$", r.stderr)


if __name__ == "__main__":
    unittest.main()

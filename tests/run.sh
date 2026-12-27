#!/bin/sh
# Builds a copy of the program for testing only (its `security` can be replaced), runs every test, the slow groups side by side.  $CLAUDE names the claude program (default: from PATH).
cd "$(dirname "$0")/.." || exit 1
out=$(mktemp -d); trap 'rm -rf "$out"' EXIT; pids=""
export TEST_PROGRAM="$out/bin/use-profile"
go vet . && go build -ldflags='-X main.security=security' -o "$TEST_PROGRAM" . || exit 1
group() { name=$1; shift; ("$@" >"$out/$name" 2>&1; echo $? >"$out/$name.code") & pids="$pids $!"; }
group go go test .
group plugin "${CLAUDE:-claude}" plugin test plugin
cd tests || exit 1
for c in $(sed -n 's/^class \([A-Za-z]*\)(Base).*/\1/p' test_use_profile.py); do group "$c" /usr/bin/python3 -m unittest "test_use_profile.$c"; done
for c in $(sed -n 's/^class \([A-Za-z]*\)(SetupBase).*/\1/p' test_install.py); do group "$c" /usr/bin/python3 -m unittest "test_install.$c"; done
for c in $(sed -n 's/^class \([A-Za-z]*\)(Installed).*/\1/p' test_accounts.py); do group "$c" /usr/bin/python3 -m unittest "test_accounts.$c"; done
for c in $(sed -n 's/^class \([A-Za-z]*\)(Person).*/\1/p' test_questions.py); do group "$c" /usr/bin/python3 -m unittest "test_questions.$c"; done
for c in $(sed -n 's/^class \([A-Za-z]*\)(Installed).*/\1/p' test_safety.py); do group "$c" /usr/bin/python3 -m unittest "test_safety.$c"; done
wait $pids
failed=0
for code in "$out"/*.code; do
  name=$(basename "$code" .code)
  if [ "$(cat "$code")" = 0 ]; then echo "ok      $name: $(grep -E '^Ran|^ok|pass' "$out/$name" | tail -1)"; else failed=1; echo "FAILED  $name"; cat "$out/$name"; fi
done
exit $failed

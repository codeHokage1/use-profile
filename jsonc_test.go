package main

import (
	"strings"
	"testing"
)

const key = "claudeCode.claudeProcessWrapper"

func TestSettingsKeepEveryOtherByte(t *testing.T) {
	for name, s := range map[string]string{
		"comments":        "// mine\n{\n  // font \"claudeCode.claudeProcessWrapper\": 1\n  \"editor.fontSize\": 14, /* big } */\n  \"x\": {\"a\": [1, 2], \"claudeCode.claudeProcessWrapper\": \"no\"},\n}\n",
		"trailing comma":  "{\n\t\"a\": \"b,}\\\"\",\n\t\"c\": true,\n}",
		"one line":        `{"a":1}`,
		"windows lines":   "{\r\n    \"a\": 1\r\n}\r\n",
		"nested comments": "{\n    \"a\": [ // ]\n      1 /* ] */\n    ],\n    \"b\": null // end\n}\n",
		"empty object":    "{}\n",
		"comment only":    "{\n    // nothing yet\n}\n",
		"byte order mark": "\ufeff{\n    \"a\": 1\n}\n",
	} {
		added, err := setKey(s, key, "/a/b")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, err := getKey(added, key); got != "/a/b" || err != nil {
			t.Errorf("%s: read back %q %v from\n%s", name, got, err, added)
		}
		if strings.Contains(s, "\r\n") && strings.Count(added, "\n") != strings.Count(added, "\r\n") {
			t.Errorf("%s: mixed line endings", name)
		}
		back, err := removeKey(added, key)
		if err != nil || back != s {
			t.Errorf("%s: not restored (%v)\nwant %q\ngot  %q", name, err, s, back)
		}
	}
}

func TestSettingsReplaceAndRemoveInPlace(t *testing.T) {
	s := "{\n    \"a\": 1,\n    \"claudeCode.claudeProcessWrapper\": \"/old\", // why\n    \"b\": 2\n}\n"
	got, _ := setKey(s, key, "/new")
	if want := strings.Replace(s, "/old", "/new", 1); got != want {
		t.Errorf("got %q", got)
	}
	last := "{\n    \"a\": 1,\n    \"claudeCode.claudeProcessWrapper\": \"/old\"\n}\n"
	if got, _ := removeKey(last, key); got != "{\n    \"a\": 1,\n}\n" { // VS Code accepts the comma
		t.Errorf("got %q", got)
	}
	if got, _ := setKey("", key, "/new"); got != "{\n    \"claudeCode.claudeProcessWrapper\": \"/new\"\n}\n" {
		t.Errorf("got %q", got)
	}
}

func TestBrokenSettingsAreRefused(t *testing.T) {
	for _, s := range []string{"[1]", "{", `{"a" 1}`, `{"a": }`, `{"a": "b}`, `{"a": 1} x`, "{ /* open", `{"a": 1 "b": 2}`} {
		if got, err := setKey(s, key, "/new"); err == nil {
			t.Errorf("%q was changed to %q", s, got)
		}
	}
}

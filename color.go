package main

import (
	"os"
	"slices"
)

// colored is true only for a person's terminal: not in a pipe, a file or --json, nor where someone turned colors off.
var colored = func() bool {
	out, err := os.Stdout.Stat()
	return err == nil && out.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && !slices.Contains(os.Args, "--json")
}()

var colorCodes = map[string]string{"green": "32", "blue": "94", "purple": "35", "cyan": "36", "red": "31", "bold": "1"}

func paint(color, text string) string {
	if code := colorCodes[color]; colored && code != "" && text != "" {
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	return text
}

func bold(text string) string { return paint("bold", text) }

func (p *profile) painted() string { return paint(p.Color, p.Label) }

var good, wrong = paint("green", "✓"), paint("red", "✗")

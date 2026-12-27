package main

import (
	"encoding/json"
	"errors"
	"strings"
)

// Editing one top-level key of a JSON file that may hold comments and trailing commas (VS Code settings),
// leaving every other byte as it was.

var errNotObject = errors.New("it is not a JSON object")

type jsonKey struct{ start, valueStart, valueEnd int }

type jsonObject struct {
	open  int // just after the opening brace
	close int // at the closing brace
	keys  map[string]jsonKey
}

// skipBlank moves past white space and comments.
func skipBlank(s string, i int) int {
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], "\ufeff"):
			i += len("\ufeff")
		case strings.IndexByte(" \t\r\n", s[i]) >= 0:
			i++
		case strings.HasPrefix(s[i:], "//"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return len(s)
			}
			i += end
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return len(s)
			}
			i += end + 4
		default:
			return i
		}
	}
	return i
}

// skipString returns the position after the string that starts at i, or -1.
func skipString(s string, i int) int {
	for i++; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return -1
}

func skipValue(s string, i int) int {
	depth := 0
	for i < len(s) {
		switch c := s[i]; {
		case c == '"':
			if i = skipString(s, i); i < 0 {
				return -1
			}
			if depth == 0 {
				return i
			}
			continue
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			if depth == 0 {
				return i
			}
			if depth--; depth == 0 {
				return i + 1
			}
		case depth == 0 && strings.IndexByte(", \t\r\n/", c) >= 0:
			return i
		case c == '/':
			if next := skipBlank(s, i); next > i {
				i = next
				continue
			}
		}
		i++
	}
	return -1
}

func parseObject(s string) (jsonObject, error) {
	o := jsonObject{keys: map[string]jsonKey{}}
	i := skipBlank(s, 0)
	if i >= len(s) || s[i] != '{' {
		return o, errNotObject
	}
	i++
	o.open = i
	for {
		i = skipBlank(s, i)
		if i >= len(s) {
			return o, errNotObject
		}
		if s[i] == '}' {
			o.close = i
			if skipBlank(s, i+1) != len(s) {
				return o, errNotObject
			}
			return o, nil
		}
		if s[i] != '"' {
			return o, errNotObject
		}
		start, end := i, skipString(s, i)
		var name string
		if end < 0 || json.Unmarshal([]byte(s[start:end]), &name) != nil {
			return o, errNotObject
		}
		i = skipBlank(s, end)
		if i >= len(s) || s[i] != ':' {
			return o, errNotObject
		}
		i = skipBlank(s, i+1)
		valueEnd := skipValue(s, i)
		if valueEnd <= i {
			return o, errNotObject
		}
		o.keys[name] = jsonKey{start, i, valueEnd} // of two equal keys the last one counts, as in VS Code
		if i = skipBlank(s, valueEnd); i < len(s) && s[i] == ',' {
			i++
		} else if i < len(s) && s[i] != '}' {
			return o, errNotObject
		}
	}
}

func getKey(s, key string) (value string, err error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	o, err := parseObject(s)
	if err != nil {
		return "", err
	}
	if k, ok := o.keys[key]; ok {
		err = json.Unmarshal([]byte(s[k.valueStart:k.valueEnd]), &value)
	}
	return value, err
}

func jsonString(v string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	return strings.TrimSpace(b.String())
}

// setKey replaces the key's value, or adds the key as the first line of the object.
func setKey(s, key, value string) (string, error) {
	if strings.TrimSpace(s) == "" {
		s = "{}\n"
	}
	o, err := parseObject(s)
	if err != nil {
		return "", err
	}
	if k, ok := o.keys[key]; ok {
		return s[:k.valueStart] + jsonString(value) + s[k.valueEnd:], nil
	}
	indent, eol := "    ", "\n"
	if line := strings.IndexByte(s[o.open:o.close], '\n'); line >= 0 {
		if strings.HasSuffix(s[o.open:o.open+line], "\r") {
			eol = "\r\n"
		}
		rest := s[o.open+line+1 : o.close]
		if n := len(rest) - len(strings.TrimLeft(rest, " \t")); n > 0 {
			indent = rest[:n]
		}
	}
	added := eol + indent + jsonString(key) + ": " + jsonString(value)
	if len(o.keys) > 0 {
		added += ","
	} else if strings.TrimSpace(s[o.open:o.close]) == "" {
		return s[:o.open] + added + eol + s[o.close:], nil
	}
	return s[:o.open] + added + s[o.open:], nil
}

// removeKey undoes setKey: the key, its comma and the white space before it.
func removeKey(s, key string) (string, error) {
	o, err := parseObject(s)
	if err != nil {
		return "", err
	}
	k, ok := o.keys[key]
	if !ok {
		return s, nil
	}
	before, after := strings.TrimRight(s[:k.start], " \t\r\n"), s[k.valueEnd:]
	if next := skipBlank(s, k.valueEnd); s[next] == ',' {
		after = s[k.valueEnd:next] + s[next+1:]
	} else if len(o.keys) == 1 && strings.TrimSpace(before[o.open:]+s[k.valueEnd:o.close]) == "" {
		after = s[o.close:]
	}
	return before + after, nil
}

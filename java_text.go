package main

import (
	"regexp"
	"strings"
)

// Reading Java without a language server, for the time one takes to load.

var javaReceiver = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*\.\s*$`)

// javaPlainField matches the text around the name of a field that has no
// modifier, with the name itself cut out. A local variable looks the same, so
// it is only used on a class known to have the field.
var javaPlainField = regexp.MustCompile(`^\s*(?:boolean|byte|char|short|int|long|float|double|[A-Z][\w$.]*)(?:\s*<[^;={}()]*>)?(?:\s*\[\s*\])*\s+\x00\s*[;=]`)

// javaOwner names the type that a member used at line and col is called on:
// for repo.find() the declared type of repo. It is "" for the file's own
// members, and "?" when the text does not tell.
func javaOwner(src, sym string, line, col int) string {
	lines := strings.Split(src, "\n")
	if line > len(lines) {
		return "?"
	}
	text := lines[line-1]
	at := -1 // the use nearest to col
	for from := 0; ; {
		i := strings.Index(text[from:], sym)
		if i < 0 {
			break
		}
		i += from
		if at < 0 || absInt(i-col) < absInt(at-col) && !(at <= col && col <= at+len(sym)) {
			at = i
		}
		from = i + len(sym)
	}
	if at < 0 {
		return "?"
	}
	before := strings.TrimSpace(text[:at])
	if (before == "" || before == ".") && line > 1 { // a call broken over two lines
		if up := strings.TrimSpace(lines[line-2]); before == "." || strings.HasSuffix(up, ".") {
			before = up + before
		}
	}
	if !strings.HasSuffix(before, ".") {
		if strings.HasSuffix(before, "::") {
			before = strings.TrimSuffix(before, "::") + "."
		} else {
			return ""
		}
	}
	m := javaReceiver.FindStringSubmatch(before)
	if m == nil {
		return "?" // the result of a call
	}
	name := m[1]
	if name == "this" {
		return ""
	}
	if name[0] >= 'A' && name[0] <= 'Z' {
		return name
	}
	decl := regexp.MustCompile(`\b([A-Z][\w$]*)(?:\s*<[^;={}()]*>)?(?:\s*\[\s*\])*\s+` + regexp.QuoteMeta(name) + `\s*(?:[;=,):]|$)`)
	for i := min(line, len(lines)) - 1; i >= 0; i-- { // the nearest above wins: locals hide fields
		if m := decl.FindStringSubmatch(strings.TrimRight(lines[i], "\r")); m != nil {
			return m[1]
		}
	}
	for _, l := range lines[line:] {
		if m := decl.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil {
			return m[1]
		}
	}
	return "?"
}

// accessorField names the field behind a getter or setter, or "".
func accessorField(method string) string {
	for _, pre := range []string{"get", "set", "is"} {
		if rest, ok := strings.CutPrefix(method, pre); ok && rest != "" && rest[0] >= 'A' && rest[0] <= 'Z' {
			return strings.ToLower(rest[:1]) + rest[1:]
		}
	}
	return ""
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// sharedDirs counts the leading folders that two slash-separated paths share.
func sharedDirs(a, b string) int {
	x, y := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(x)-1 && n < len(y)-1 && x[n] == y[n] {
		n++
	}
	return n
}

package main

// halos settings --check-kinds: option-kinds (what each Halogen option takes) against an
// edition's template and allowed list. tests/settings.sh runs it for both editions, so a Halogen
// pin that adds an option fails until option-kinds has its line; the halogen-bump agent runs it
// too. It checks what the console's Settings screen and halosd rely on: every line readable, every
// form one Go's RE2 compiles (or the one look-ahead form parseKinds handles), every preset and
// halOS's own template values accepted by their kind.

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// kindProblems: the lines of option-kinds that can't be read, as problems.
func kindProblems(text string) []string {
	var out []string
	for n, l := range strings.Split(text, "\n") {
		n++
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) > 5 || !validName(f[0]) {
			out = append(out, fmt.Sprintf("line %d: not name, kind, accepted, presets, hint", n))
			continue
		}
		for len(f) < 5 {
			f = append(f, "")
		}
		bad := func(why string) { out = append(out, fmt.Sprintf("line %d (%s): %s", n, f[0], why)) }
		switch f[1] {
		case "onoff", "choice":
			var vs []string
			for _, part := range strings.Split(f[2], "|") {
				if v, _, _ := strings.Cut(part, "="); v != "" {
					vs = append(vs, v)
				}
			}
			if len(vs) == 0 {
				bad("no choices")
			} else if f[1] == "onoff" && strings.Join(vs, "|") != "0|1" {
				bad("on/off must name 0 and 1")
			}
		case "int", "dec":
			lo, hi, ok := strings.Cut(f[2], "..")
			if !ok {
				bad("a range is min..max")
				break
			}
			for _, x := range []string{lo, hi} {
				if x == "" {
					continue
				}
				if f[1] == "int" && !intRe.MatchString(x) || f[1] == "dec" && !decRe.MatchString(x) {
					bad(fmt.Sprintf("%q isn't a %s", x, map[string]string{"int": "whole number", "dec": "number"}[f[1]]))
				}
			}
		case "form":
			if _, err := regexp.Compile(`^(?:` + f[2] + `)$`); err == nil {
				break
			}
			if m := lookAhead.FindStringSubmatch(f[2]); m != nil {
				lo, _ := strconv.Atoi(m[2])
				hi, _ := strconv.Atoi(m[3])
				if _, err := regexp.Compile(m[1]); err == nil && lo <= hi {
					break
				}
			}
			bad("a form the console can't check: " + cut(clean(f[2]), 60))
		case "text":
			if f[2] != "" {
				if n, err := strconv.Atoi(f[2]); err != nil || n <= 0 {
					bad("a text's length is a whole number")
				}
			}
		default:
			bad("unknown kind " + cut(clean(f[1]), 20))
		}
	}
	return out
}

// checkKinds: option-kinds against one edition: a line for every option of the template that the
// allowed list has (but the NPU model list, which has its own picker), presets and halOS's
// values that pass.
func checkKinds(template, allowed, kinds string) []string {
	out := kindProblems(kinds)
	k := parseKinds(kinds)
	ok := map[string]bool{}
	for _, l := range strings.Split(allowed, "\n") {
		if n := strings.TrimSpace(l); validName(n) {
			ok[n] = true
		}
	}
	for _, o := range parseTemplate(template) {
		if !ok[o.Name] || o.Name == npuKey {
			continue
		}
		kind := k[o.Name]
		if kind == nil {
			out = append(out, o.Name+": no line in option-kinds")
			continue
		}
		var vs []string
		vs = append(vs, kind.Presets...)
		for _, c := range kind.Choices {
			vs = append(vs, c.Value)
		}
		for _, p := range vs {
			if why := kind.check(p); why != "" {
				out = append(out, fmt.Sprintf("%s: the preset %s %s", o.Name, p, why))
			}
		}
		if o.HasHalOS {
			if why := kind.check(o.HalOS); why != "" {
				out = append(out, fmt.Sprintf("%s: halOS's value %s %s", o.Name, o.HalOS, why))
			}
		}
	}
	return out
}

// settingsCheckKinds (halos settings --check-kinds): the edition's files, or the test hooks'.
func (r *osRun) settingsCheckKinds() {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			r.fail("Can't read %s: %v", p, err)
		}
		return string(b)
	}
	found := checkKinds(read(r.eng.template), read(r.eng.allowed), read(r.set.kinds))
	for _, p := range found {
		fmt.Fprintln(r.err, "option-kinds: "+clean(p))
	}
	if len(found) > 0 {
		panic(osExit{1})
	}
}

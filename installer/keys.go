// The key merge into the player's input.settings (build 526).
//
// The key list (wa-keys.txt, from mod/config) says per context which lines
// the mod adds (+, every one has Action=WA_), which game lines it takes away
// (-) and which game lines may share a key with ours (=). The game rewrites
// input.settings in its own order, so the merge goes by content, never by
// position, and the WA_ prefix is the only marker. Running it twice changes
// nothing. A key the player bound to something of their own in a context is
// never taken: theirs is kept and the report says so.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
)

type keyList struct {
	ctxs   []string            // in the list's order
	add    map[string][]string // context -> lines to add
	remove map[string][]string // context -> game lines to take away
	share  map[string][]string // context -> game lines that may share a key
}

func parseKeyList(r io.Reader) (*keyList, error) {
	kl := &keyList{add: map[string][]string{}, remove: map[string][]string{}, share: map[string][]string{}}
	sc := bufio.NewScanner(r)
	ctx := ""
	n := 0
	for sc.Scan() {
		n++
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, ";") {
			continue
		}
		if strings.HasPrefix(l, "[") {
			ctx = l
			kl.ctxs = append(kl.ctxs, ctx)
			continue
		}
		if ctx == "" || len(l) < 2 {
			return nil, fmt.Errorf("key list line %d: %q is outside a [context]", n, l)
		}
		body := strings.TrimSpace(l[1:])
		switch l[0] {
		case '+':
			if !isWA(body) {
				return nil, fmt.Errorf("key list line %d: an added line must be a WA_ line: %q", n, l)
			}
			kl.add[ctx] = append(kl.add[ctx], body)
		case '-':
			kl.remove[ctx] = append(kl.remove[ctx], body)
		case '=':
			kl.share[ctx] = append(kl.share[ctx], body)
		default:
			return nil, fmt.Errorf("key list line %d: starts with %q, not +, - or =", n, l[:1])
		}
	}
	if len(kl.ctxs) == 0 {
		return nil, fmt.Errorf("the key list is empty")
	}
	return kl, sc.Err()
}

func (kl *keyList) count() (add, remove int) {
	for _, c := range kl.ctxs {
		add += len(kl.add[c])
		remove += len(kl.remove[c])
	}
	return
}

// ---------------------------------------------------------------- input.settings

type section struct {
	header string
	lines  []string // as in the file, blank lines too
}

type settingsFile struct {
	bom      bool
	eol      string
	pre      []string // lines before the first [context]
	secs     []*section
	finalEOL bool
}

func parseSettings(data []byte) *settingsFile {
	f := &settingsFile{eol: "\n"}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		f.bom = true
		data = data[3:]
	}
	if bytes.Contains(data, []byte("\r\n")) {
		f.eol = "\r\n"
	}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	f.finalEOL = strings.HasSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return f
	}
	var cur *section
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			cur = &section{header: t}
			f.secs = append(f.secs, cur)
			continue
		}
		if cur == nil {
			f.pre = append(f.pre, l)
		} else {
			cur.lines = append(cur.lines, l)
		}
	}
	return f
}

func (f *settingsFile) bytes() []byte {
	var all []string
	all = append(all, f.pre...)
	for _, s := range f.secs {
		all = append(all, s.header)
		all = append(all, s.lines...)
	}
	out := strings.Join(all, f.eol)
	if f.finalEOL {
		out += f.eol
	}
	if f.bom {
		return append([]byte{0xEF, 0xBB, 0xBF}, out...)
	}
	return []byte(out)
}

func (f *settingsFile) find(ctx string) *section {
	for _, s := range f.secs {
		if strings.EqualFold(s.header, ctx) {
			return s
		}
	}
	return nil
}

// bindings: the section's key lines, trimmed (no blanks)
func (s *section) bindings() []string {
	var out []string
	for _, l := range s.lines {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, ";") {
			out = append(out, t)
		}
	}
	return out
}

func (s *section) has(line string) bool {
	for _, l := range s.lines {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}

// put adds a line after the section's last key line
func (s *section) put(line string) {
	i := len(s.lines)
	for i > 0 && strings.TrimSpace(s.lines[i-1]) == "" {
		i--
	}
	s.lines = append(s.lines[:i], append([]string{line}, s.lines[i:]...)...)
}

// drop takes away every line that matches; returns how many
func (s *section) drop(match func(string) bool) int {
	n := 0
	kept := s.lines[:0]
	for _, l := range s.lines {
		if t := strings.TrimSpace(l); t != "" && match(t) {
			n++
			continue
		}
		kept = append(kept, l)
	}
	s.lines = kept
	return n
}

func isWA(line string) bool { return strings.Contains(line, "Action=WA_") }

func keyOf(line string) string {
	if i := strings.IndexByte(line, '='); i >= 0 {
		return strings.TrimSpace(line[:i])
	}
	return line
}

// actionOf: "IK_W=(Action=WA_MenuUp)" -> "WA_MenuUp"
func actionOf(line string) string {
	i := strings.Index(line, "Action=")
	if i < 0 {
		return ""
	}
	a := line[i+len("Action="):]
	if j := strings.IndexAny(a, ",)"); j >= 0 {
		a = a[:j]
	}
	return strings.TrimSpace(a)
}

// a pad key: an Xbox-named one, or a PlayStation pad's own (Options, the
// touchpad), which the game sends instead of View and Menu (build 579)
func isPad(line string) bool {
	k := keyOf(line)
	return strings.HasPrefix(k, "IK_Pad_") || strings.HasPrefix(k, "IK_PS4_")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- merge

type keyResult struct {
	added, removed, restored int
	kept                     []string // the player's own keys kept (ours not added)
	moved                    []string // our actions the player has on another key
	changed                  bool
}

// mergeKeys adds the mod's keys to the file (install and update)
func mergeKeys(f *settingsFile, kl *keyList) keyResult {
	var r keyResult
	for _, ctx := range kl.ctxs {
		adds := kl.add[ctx]
		if len(adds) == 0 && len(kl.remove[ctx]) == 0 {
			continue
		}
		sec := f.find(ctx)
		if sec == nil {
			if len(adds) == 0 {
				continue
			}
			// a context the player's file lacks: add it at the end
			if n := len(f.secs); n > 0 {
				last := f.secs[n-1]
				if len(last.lines) == 0 || strings.TrimSpace(last.lines[len(last.lines)-1]) != "" {
					last.lines = append(last.lines, "")
				}
			}
			sec = &section{header: ctx, lines: []string{""}}
			f.secs = append(f.secs, sec)
			r.changed = true
		}
		// how many keys of each of our actions the list wants (keyboard and
		// pad apart)
		want := map[string]int{}
		for _, l := range adds {
			want[groupOf(l)]++
		}
		// the keys, in the list's order
		var keys []string
		seen := map[string]bool{}
		for _, l := range append(append([]string{}, adds...), kl.remove[ctx]...) {
			if k := keyOf(l); !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		for _, k := range keys {
			// the player's own lines on this key: not ours, not a game line
			// we share with or take away
			var own []string
			for _, l := range sec.bindings() {
				if keyOf(l) == k && !isWA(l) && !contains(kl.share[ctx], l) && !contains(kl.remove[ctx], l) {
					own = append(own, actionOf(l))
				}
			}
			var ours []string
			for _, l := range adds {
				if keyOf(l) == k && !sec.has(l) && !groupFull(sec, l, want) {
					ours = append(ours, actionOf(l))
				}
			}
			if len(own) > 0 {
				if len(ours) > 0 {
					r.kept = append(r.kept, fmt.Sprintf("%s %s: kept your %s (Witcher Access wanted it for %s)",
						ctx, keyName2(k), strings.Join(own, ", "), strings.Join(ours, ", ")))
				}
				continue
			}
			for _, l := range kl.remove[ctx] {
				if keyOf(l) == k {
					if n := sec.drop(func(t string) bool { return t == l }); n > 0 {
						r.removed += n
						r.changed = true
					}
				}
			}
			for _, l := range adds {
				if keyOf(l) != k || sec.has(l) {
					continue
				}
				if groupFull(sec, l, want) {
					r.moved = append(r.moved, fmt.Sprintf("%s %s: you have it on another key; kept yours", ctx, actionOf(l)))
					continue
				}
				sec.put(l)
				r.added++
				r.changed = true
			}
		}
	}
	return r
}

// groupOf: our action and whether it is a pad key
func groupOf(line string) string {
	if isPad(line) {
		return actionOf(line) + " pad"
	}
	return actionOf(line) + " keys"
}

// groupFull: the section already has as many keys for this action (keyboard
// or pad) as the list wants: the player moved it, so leave it
func groupFull(sec *section, line string, want map[string]int) bool {
	g := groupOf(line)
	n := 0
	for _, l := range sec.bindings() {
		if isWA(l) && groupOf(l) == g {
			n++
		}
	}
	return n >= want[g]
}

// unmergeKeys takes every WA_ line away and puts back the game lines the
// list says were taken away, where the key is free (uninstall)
func unmergeKeys(f *settingsFile, kl *keyList) keyResult {
	var r keyResult
	for _, sec := range f.secs {
		if n := sec.drop(isWA); n > 0 {
			r.removed += n
			r.changed = true
		}
	}
	for _, ctx := range kl.ctxs {
		sec := f.find(ctx)
		if sec == nil || len(kl.remove[ctx]) == 0 {
			continue
		}
		// a key is free when nothing but game lines from the list is on it
		free := map[string]bool{}
		for _, l := range kl.remove[ctx] {
			free[keyOf(l)] = true
		}
		for _, l := range sec.bindings() {
			k := keyOf(l)
			if free[k] && !contains(kl.share[ctx], l) && !contains(kl.remove[ctx], l) {
				free[k] = false
			}
		}
		for _, l := range kl.remove[ctx] {
			if !free[keyOf(l)] {
				r.kept = append(r.kept, fmt.Sprintf("%s %s: not put back, you use %s for something else", ctx, actionOf(l), keyName2(keyOf(l))))
				continue
			}
			if !sec.has(l) {
				sec.put(l)
				r.restored++
				r.changed = true
			}
		}
	}
	return r
}

// keyName2: "IK_Pad_LeftThumb" -> "Pad LeftThumb" for the report
func keyName2(k string) string {
	return strings.ReplaceAll(strings.TrimPrefix(k, "IK_"), "_", " ")
}

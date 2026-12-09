// How a line is said (1.0, the speech polish pass, layers 1 and 2). The line
// is changed only as it goes to the voice: the log, speechqueue.txt and the
// speech history keep what the game said.
//
// The rules (speechrules=off turns them off) never take a word away:
//   - a word in capitals becomes a normal word, unless it is in keepCaps
//   - the game's markup (<font ...>, <br>) goes, &amp; and the like become the
//     letters they stand for
//   - "2/5" becomes "2 of 5", but not "24/7" (more than there are) and not
//     "1/2 cup" (a measure after it; the game's "2/3 charges" is 2 of 3)
//   - bullets, bars and icon letters between words become a pause
//
// The player's own list (pronunciation=off turns it off) is pronunciation.txt
// next to the exe, if there is one: "Quen = Kwen", one word per line.
package main

import (
	"bufio"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type saying struct {
	rules bool
	list  []respelling
}

type respelling struct {
	from *regexp.Regexp
	to   string
}

// letters that are said one by one, or that the voice knows
var keepCaps = map[string]bool{}

func init() {
	for _, w := range strings.Fields("HUD XP HP DLC PC UI AI ID OK TV GOG RPG NPC NPCS USB " +
		"NVDA JAWS SAPI HDR VRR SDR FOV FPS DPI TAA TAAU FXAA SSAO HBAO SSR GI RT RTX RTAO RTGI FSR DLSS DLAA XESS AMD NVIDIA CPU GPU " +
		"WASD LMB RMB MMB LB RB LT RT LS RS") {
		keepCaps[w] = true
	}
}

var (
	tagRe     = regexp.MustCompile(`(?i)</?(?:font|b|i|u|p|br|li|ul|ol|a|img|span|div|textformat|center)(?:\s[^<>]*)?/?>`)
	breakRe   = regexp.MustCompile(`(?i)</?(?:br|p|li|ul|ol|img|div|textformat|center)(?:\s[^<>]*)?/?>`)
	entityRe  = regexp.MustCompile(`&(?:amp|lt|gt|quot|apos|nbsp|#\d{1,5}|#[xX][0-9a-fA-F]{1,4});`)
	ofRe      = regexp.MustCompile(`(^|[\s(:,])(\d{1,5})/(\d{1,5})($|[\s).,;:!?])`)
	measureRe = regexp.MustCompile(`(?i)^(?:of|an?|cups?|(?:tea|table)?spoons?|spoonfuls?|pints?|quarts?|gallons?|lit(?:re|er)s?|ounces?|pounds?|grams?|kilos?|miles?|inch(?:es)?|(?:foot|feet)|met(?:re|er)s?|hours?|days?|price)(?:[^\p{L}]|$)`)
	wordRe    = regexp.MustCompile(`[\p{L}\p{N}]+`)
	capsRe    = regexp.MustCompile(`\p{L}[\p{L}\p{N}'’]*`)
	romanRe   = regexp.MustCompile(`^M{0,3}(?:CM|CD|D?C{0,3})(?:XC|XL|L?X{0,3})(?:IX|IV|V?I{0,3})$`)
	pauseRe   = regexp.MustCompile(`\s*(?:^|\s)[|•·●■►▪‣◆*~]+(?:\s|$)\s*`)
	ruleRe    = regexp.MustCompile(`[_=~*\-]{3,}`)
	spacesRe  = regexp.MustCompile(`\s+`)
	commaRe   = regexp.MustCompile(`\s+([,.;:!?])`)
	vowelRe   = regexp.MustCompile(`[AEIOUYÀ-ÖØ-Ý]`)
	afterStop = regexp.MustCompile(`([,.;:!?]),`)
)

// say gives a line as the voice should have it
func (s *saying) say(text string) string {
	if s == nil {
		return text
	}
	t := text
	if s.rules {
		t = polish(t)
	}
	for _, r := range s.list {
		t = r.from.ReplaceAllString(t, "${1}"+r.to+"${2}")
		// twice: two words side by side share the space between them
		t = r.from.ReplaceAllString(t, "${1}"+r.to+"${2}")
	}
	if strings.TrimSpace(t) == "" {
		return text
	}
	return t
}

func polish(text string) string {
	t := breakRe.ReplaceAllString(text, " ")
	t = tagRe.ReplaceAllString(t, "")
	t = entityRe.ReplaceAllStringFunc(t, html.UnescapeString)
	t = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1 // nothing to hear: joiners, soft hyphens, byte order marks
		case unicode.Is(unicode.Co, r):
			return '•' // the game's own icon letters
		}
		return r
	}, t)
	t = ruleRe.ReplaceAllString(t, " ")
	// (twice: "1/2 3/4" share the space between them)
	for i := 0; i < 2; i++ {
		t = ofWords(t)
		t = pauseRe.ReplaceAllString(t, ", ")
	}
	t = spacesRe.ReplaceAllString(strings.TrimSpace(t), " ")
	t = commaRe.ReplaceAllString(t, "$1")
	t = afterStop.ReplaceAllString(t, "$1")
	t = strings.ReplaceAll(t, ",.", ".")
	t = strings.Trim(t, ", ")
	t = capsRe.ReplaceAllStringFunc(t, lowerCaps)
	if t == "" {
		return text
	}
	return t
}

// ofWords: "2/5" becomes "2 of 5"
func ofWords(t string) string {
	var b strings.Builder
	at := 0
	for _, m := range ofRe.FindAllStringSubmatchIndex(t, -1) {
		first, _ := strconv.Atoi(t[m[4]:m[5]])
		all, _ := strconv.Atoi(t[m[6]:m[7]])
		part := first > 0 && first < all && m[8] < m[9] && t[m[8]] == ' ' && measureRe.MatchString(t[m[9]:])
		if first > all || part {
			continue
		}
		b.WriteString(t[at:m[5]] + " of ")
		at = m[6]
	}
	return b.String() + t[at:]
}

// roman: a real Roman number (XIV), not only its letters (DID, CIVIC). MIX
// could be one, but is always the word
func roman(w string) bool {
	return w != "MIX" && romanRe.MatchString(w)
}

// lowerCaps: GLYPH becomes Glyph; HUD, XIV, F11 and LB stay
func lowerCaps(w string) string {
	base, _, _ := strings.Cut(strings.ReplaceAll(w, "’", "'"), "'")
	r := []rune(w)
	if len(r) < 3 || keepCaps[base] || roman(base) || !vowelRe.MatchString(w) {
		return w
	}
	for _, c := range r {
		if !unicode.IsUpper(c) && c != 0x27 && c != 0x2019 {
			return w
		}
	}
	return string(r[0]) + strings.ToLower(string(r[1:]))
}

// readList reads the player's list. A line starting with ; or # is a note; a
// line without a word on both sides of the = is left out, so nothing can be
// made silent. More than 1000 lines aren't read.
func readList(r io.Reader) (list []respelling) {
	sc := bufio.NewScanner(r)
	for n := 0; n < 1000 && sc.Scan(); n++ {
		l := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if l == "" || l[0] == ';' || l[0] == '#' {
			continue
		}
		from, to, ok := strings.Cut(l, "=")
		from, to = strings.TrimSpace(from), strings.TrimSpace(to)
		if !ok || !wordRe.MatchString(from) || !wordRe.MatchString(to) {
			continue
		}
		re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(from) + `($|[^\p{L}\p{N}])`)
		if err != nil {
			continue
		}
		list = append(list, respelling{re, strings.ReplaceAll(to, "$", "$$")})
	}
	return
}

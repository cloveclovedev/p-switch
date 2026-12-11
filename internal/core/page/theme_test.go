package page

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func readInputCSS(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("input.css")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

var (
	themeBlock = regexp.MustCompile(`(?s)@theme(?:\s+static)?\s*\{(.*?)\n\}`)
	themeColor = regexp.MustCompile(`--color-([a-z0-9-]+):\s*(#[0-9a-f]{6});`)
)

// themeColors returns the colors of the @theme blocks, @theme static
// included, by their names, such as "ink".
func themeColors(t *testing.T) map[string]string {
	t.Helper()
	blocks := themeBlock.FindAllStringSubmatch(readInputCSS(t), -1)
	if blocks == nil {
		t.Fatal("input.css has no @theme block")
	}
	colors := map[string]string{}
	for _, block := range blocks {
		for _, m := range themeColor.FindAllStringSubmatch(block[1], -1) {
			colors[m[1]] = m[2]
		}
	}
	return colors
}

// luminance is the relative luminance of WCAG 2.2 of a color "#rrggbb".
func luminance(hex string) float64 {
	var l float64
	for i, weight := range []float64{0.2126, 0.7152, 0.0722} {
		v, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		l += weight * c
	}
	return l
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestLuminance_MatchesKnownContrast(t *testing.T) {
	if got := contrast("#000000", "#ffffff"); math.Abs(got-21) > 1e-9 {
		t.Errorf("contrast of black and white = %v, want 21", got)
	}
	// #767676 on white is the darkest gray known to reach 4.5:1.
	if got := contrast("#767676", "#ffffff"); got < 4.5 || got > 4.6 {
		t.Errorf("contrast of #767676 and white = %v, want 4.54", got)
	}
}

func TestTheme_MeetsContrastOfWCAGAA(t *testing.T) {
	colors := themeColors(t)
	tests := []struct {
		fore, back string
		min        float64
	}{
		// Text on the page and on a card, a table, or a field.
		{"ink", "canvas", 4.5},
		{"ink", "surface", 4.5},
		{"muted", "canvas", 4.5},
		{"muted", "surface", 4.5},
		{"accent", "canvas", 4.5},
		{"accent", "surface", 4.5},
		{"accent-strong", "canvas", 4.5},
		{"accent-strong", "surface", 4.5},
		{"error", "canvas", 4.5},
		{"error", "surface", 4.5},
		{"error", "error-soft", 4.5},
		{"warning", "warning-soft", 4.5},
		{"increase", "canvas", 4.5},
		{"increase", "surface", 4.5},
		{"decrease", "canvas", 4.5},
		{"decrease", "surface", 4.5},
		// The text of the primary and the danger buttons.
		{"surface", "accent", 4.5},
		{"surface", "accent-strong", 4.5},
		{"surface", "error", 4.5},
		{"surface", "error-strong", 4.5},
		// The border of a control and the focus ring.
		{"control", "canvas", 3},
		{"control", "surface", 3},
		{"accent", "canvas", 3},
		{"accent", "surface", 3},
	}
	for _, tt := range tests {
		fore, back := colors[tt.fore], colors[tt.back]
		if fore == "" || back == "" {
			t.Errorf("@theme has no hex value for %q or %q", tt.fore, tt.back)
			continue
		}
		if got := contrast(fore, back); got < tt.min {
			t.Errorf("contrast of %s (%s) on %s (%s) = %.2f, want %v or more", tt.fore, fore, tt.back, back, got, tt.min)
		}
	}
}

// A segment of a bar or an area of a chart is a graphical object, which
// needs 3:1 against the page and the card. A segment holds its share in the
// color of the card, which needs 4.5:1; allocation-chart.js reads that color
// from --color-surface.
func TestTheme_ChartColorsMeetContrast(t *testing.T) {
	colors := themeColors(t)
	var kinds []string
	for name := range colors {
		if strings.HasPrefix(name, "kind-") || strings.HasPrefix(name, "series-") {
			kinds = append(kinds, name)
		}
	}
	if len(kinds) == 0 {
		t.Fatal("@theme has no color kind-* or series-*")
	}
	slices.Sort(kinds)
	for _, kind := range kinds {
		for _, back := range []string{"canvas", "surface"} {
			if got := contrast(colors[kind], colors[back]); got < 3 {
				t.Errorf("contrast of %s (%s) on %s (%s) = %.2f, want 3 or more", kind, colors[kind], back, colors[back], got)
			}
		}
		if got := contrast(colors["surface"], colors[kind]); got < 4.5 {
			t.Errorf("contrast of surface on %s (%s) = %.2f, want 4.5 or more", kind, colors[kind], got)
		}
	}
}

func TestAllocationChart_DrawsShareInSurfaceColor(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("static", "allocation-chart.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `style.getPropertyValue("--color-surface")`) {
		t.Error("allocation-chart.js does not read --color-surface for the share text")
	}
}

// The bar by asset and the bar by asset kind stand side by side. A series
// color that is also a kind color makes an asset seem to be of that kind.
func TestTheme_SeriesColorsDifferFromKindColors(t *testing.T) {
	colors := themeColors(t)
	kinds := map[string]string{}
	for name, hex := range colors {
		if strings.HasPrefix(name, "kind-") {
			kinds[hex] = name
		}
	}
	series := 0
	for name, hex := range colors {
		if !strings.HasPrefix(name, "series-") {
			continue
		}
		series++
		if kind, ok := kinds[hex]; ok {
			t.Errorf("%s (%s) is also the color of %s", name, hex, kind)
		}
	}
	if len(kinds) == 0 || series == 0 {
		t.Fatalf("@theme has %d kind-* and %d series-* colors, want both", len(kinds), series)
	}
}

func TestInputCSS_FocusRingUsesAccent(t *testing.T) {
	css := readInputCSS(t)
	for _, want := range []string{
		":where(a, button, input, select, textarea, summary):focus-visible {\n    outline: 2px solid var(--color-accent);",
		"color-scheme: light;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("input.css has no %q", want)
		}
	}
}

func TestInputCSS_KeepsRulesOfJapaneseText(t *testing.T) {
	css := readInputCSS(t)
	for _, want := range []string{
		"text-autospace: normal;",
		"text-spacing-trim: trim-start;",
		"line-break: strict;",
		"overflow-wrap: anywhere;",
		":where(table) {\n    overflow-wrap: break-word;",
		"text-wrap: balance;",
		"word-break: auto-phrase;",
		"text-autospace: no-autospace;",
		"text-spacing-trim: space-all;",
		`input:not([type="button"], [type="reset"], [type="submit"])`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("input.css has no %q", want)
		}
	}
}

// The namespace of an inline SVG names no host that the browser loads.
var svgNamespace = regexp.MustCompile(`xmlns="http://www\.w3\.org/2000/svg"`)

// namesOtherHost returns each mark of another host in text: a scheme, an
// address relative to the protocol, or a font face.
func namesOtherHost(text string) []string {
	text = strings.ToLower(svgNamespace.ReplaceAllString(text, ""))
	var found []string
	for _, banned := range []string{"http:", "https:", `"//`, "'//", "url(//", "@font-face"} {
		if strings.Contains(text, banned) {
			found = append(found, banned)
		}
	}
	return found
}

func TestPages_NameNoOtherHost(t *testing.T) {
	files := []string{"input.css", "layout.html"}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".html") && strings.Contains(filepath.ToSlash(path), "/templates/") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 3 {
		t.Fatalf("files = %v, want the templates of the features too", files)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := namesOtherHost(string(data)); len(found) > 0 {
			t.Errorf("%s names %q", name, found)
		}
	}
}

func TestNamesOtherHost_FindsHostAndPassesSVGNamespace(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{`<svg xmlns="http://www.w3.org/2000/svg"></svg>`, false},
		{`<a href="/prices">価格</a>`, false},
		{`<image href="HTTPS://example.com/a.png"/>`, true},
		{`<script src="//cdn.example.com/a.js"></script>`, true},
		{`<img src='//cdn.example.com/a.png'>`, true},
		{`src: url(//cdn.example.com/a.woff2);`, true},
		{`@font-face { font-family: x; }`, true},
	}
	for _, tt := range tests {
		if got := len(namesOtherHost(tt.text)) > 0; got != tt.want {
			t.Errorf("namesOtherHost(%q) found = %v, want %v", tt.text, got, tt.want)
		}
	}
}

// A typed space between Japanese and Latin text would double the space that
// text-autospace already adds.
var typedSpace = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}] [A-Za-z0-9]|[A-Za-z0-9] [\p{Han}\p{Hiragana}\p{Katakana}]`)

func TestLayout_HasNoTypedSpaceBetweenJapaneseAndLatin(t *testing.T) {
	if m := typedSpace.FindString(layoutHTML); m != "" {
		t.Errorf("layout.html has %q", m)
	}
}

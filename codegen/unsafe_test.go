package codegen_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/codegen"
	"github.com/dejanradmanovic/event-spec/spec"
)

// hostile has what ends a string, a comment or a line, and what starts an interpolation, in each
// language. If it got out, evil() would be code.
const hostile = "a \"quote\" 'one' `tick` \"\"\" */ evil() /* back\\slash \\(evil()) ${evil()} $evil\nfunc evil() {}\r\u2028evil()"

func hostileEvent() *spec.EventDef {
	return &spec.EventDef{
		Name: "plan_changed", Namespace: "a", EventName: strings.NewReplacer("\n", " ", "\r", " ", "\u2028", " ").Replace(hostile),
		Version: "1-0-0", Status: spec.StatusDeprecated, Type: spec.TypeTrack, Description: hostile,
		Properties: map[string]spec.PropertyDef{
			"plan name": {Type: spec.PropertyTypeString, Required: true, Description: hostile, Pattern: hostile, Enum: []string{
				`a"); evil(); ("`, `\(evil())`, `${evil()}`, `N/A`, `1-2 days`, `+`, `-`, ``, `éa`, `it's`,
			}},
			"note": {Type: spec.PropertyTypeString},
		},
		ContextProperties: []string{hostile},
		ProviderOverrides: map[string]spec.ProviderOverride{hostile: {EventName: hostile, PropertyMap: map[string]string{"note": hostile}}},
	}
}

func generated(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		files[d.Name()] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Parts of a file that aren't code, in the order they are looked for.
var (
	quoted  = `"(?:[^"\\\n]|\\.)*"`
	single  = `'(?:[^'\\\n]|\\.)*'`
	notCode = map[string]*regexp.Regexp{
		"go":         regexp.MustCompile(quoted + `|//[^\n]*`),
		"typescript": regexp.MustCompile(quoted + `|` + single + `|//[^\n]*|(?s:/\*.*?\*/)`),
		"kotlin":     regexp.MustCompile(quoted + `|//[^\n]*|(?s:/\*.*?\*/)`),
		"swift":      regexp.MustCompile(quoted + `|//[^\n]*`),
		"python":     regexp.MustCompile(`(?s:""".*?""")|` + quoted + `|` + single + `|#[^\n]*`),
	}
	// What an interpolation looks like in a string that isn't escaped.
	interpolation = map[string]*regexp.Regexp{
		"kotlin": regexp.MustCompile(`(?:^|[^\\])(?:\\\\)*\$`),
		"swift":  regexp.MustCompile(`(?:^|[^\\])(?:\\\\)*\\\(`),
	}
)

// TestGenerate_SpecTextStaysText generates code for text that tries to become code.
func TestGenerate_SpecTextStaysText(t *testing.T) {
	for _, lang := range codegen.RegisteredLangs() {
		t.Run(lang, func(t *testing.T) {
			dir := t.TempDir()
			if err := codegen.Run([]*spec.EventDef{hostileEvent()}, lang, dir, "", hostile, "", []string{"ads: eu.1"}); err != nil {
				t.Fatal(err)
			}
			for name, text := range generated(t, dir) {
				for _, part := range notCode[lang].FindAllString(text, -1) {
					if re := interpolation[lang]; re != nil && part[0] == '"' && re.MatchString(part) {
						t.Errorf("%s evaluates %s", name, part)
					}
				}
				code := notCode[lang].ReplaceAllString(text, "")
				if at := strings.Index(code, "evil("); at >= 0 {
					t.Errorf("%s has evil() as code: …%s", name, code[max(0, at-60):min(len(code), at+40)])
				}
				if strings.ContainsRune(text, '\u2028') {
					t.Errorf("%s has a line separator in it", name)
				}
				if lang == "go" {
					if _, err := parser.ParseFile(token.NewFileSet(), name, text, 0); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
}

func TestGenerate_RefusesWhatIsNoText(t *testing.T) {
	for name, change := range map[string]func(*spec.EventDef){
		"path":          func(e *spec.EventDef) { e.Name = "../../esc" },
		"windows path":  func(e *spec.EventDef) { e.Name = `..\..\esc` },
		"drive":         func(e *spec.EventDef) { e.Name = "c:esc" },
		"name":          func(e *spec.EventDef) { e.Name = "a(); evil" },
		"name lines":    func(e *spec.EventDef) { e.Name = "a\nevil" },
		"empty name":    func(e *spec.EventDef) { e.Name = "" },
		"version":       func(e *spec.EventDef) { e.Version = "1-0-0\nevil()" },
		"status":        func(e *spec.EventDef) { e.Status = "active); evil(" },
		"type":          func(e *spec.EventDef) { e.Type = "track); evil(" },
		"property":      func(e *spec.EventDef) { e.Properties = map[string]spec.PropertyDef{`a"b`: {Type: "string"}} },
		"property type": func(e *spec.EventDef) { e.Properties = map[string]spec.PropertyDef{"a": {Type: "string, evil()"}} },
		"enum lines": func(e *spec.EventDef) {
			e.Properties = map[string]spec.PropertyDef{"a": {Type: "string", Enum: []string{"a\nb"}}}
		},
		"priority": func(e *spec.EventDef) { e.PropertyPriority = "merge); evil(" },
		"sampling": func(e *spec.EventDef) {
			e.Hooks = &spec.HookConfig{Sampling: &spec.SamplingConfig{Strategy: "x; evil()"}}
		},
		"validation": func(e *spec.EventDef) {
			e.Hooks = &spec.HookConfig{Validation: &spec.ValidationConfig{Mode: "x; evil()"}}
		},
	} {
		for _, lang := range codegen.RegisteredLangs() {
			t.Run(name+"/"+lang, func(t *testing.T) {
				root := t.TempDir()
				event := testSessionStartedEvent()
				change(event)
				err := codegen.Run([]*spec.EventDef{testProductViewedEvent(), event}, lang, filepath.Join(root, "a", "b", "out"), "", "", "", nil)
				if err == nil {
					t.Error("it was generated")
				}
				if files := generated(t, root); len(files) > 0 {
					t.Errorf("%d files were written", len(files))
				}
			})
		}
	}
	for _, destination := range []string{`a"""evil()`, "a*/evil()", "a\nevil", "1a", "."} {
		if err := codegen.Run([]*spec.EventDef{testSessionStartedEvent()}, "python", t.TempDir(), "", "s", "", []string{destination}); err == nil {
			t.Errorf("the destination %q was generated", destination)
		}
	}
}

// A deleted event has no generated code, so its name doesn't matter.
func TestGenerate_DeletedEventMayHaveAnyName(t *testing.T) {
	gone := testDeletedEvent()
	gone.Name = "../gone"
	if err := codegen.Run([]*spec.EventDef{testSessionStartedEvent(), gone}, "go", t.TempDir(), "", "", "", nil); err != nil {
		t.Error(err)
	}
}

func TestLiterals(t *testing.T) {
	const text = "\"'\\ \n\r\t\u2028\u202e${a} \\(a) é😀\x01"
	for name, one := range map[string]struct{ got, want string }{
		"js":     {codegen.JSString(text), `"\"'\\ \n\r\t\u2028` + "\u202e" + `${a} \\(a) é😀\u0001"`},
		"kotlin": {codegen.KotlinString(text), `"\"'\\ \n\r\t\u2028\u202e\${a} \\(a) é😀\u0001"`},
		"swift":  {codegen.SwiftString(text), `"\"'\\ \n\r\t\u{2028}\u{202e}${a} \\(a) é😀\u{1}"`},
		"astral": {codegen.KotlinString("\U000e0001"), `"\udb40\udc01"`},
		"comment": {
			codegen.CommentText(" one\ntwo\u2028*/ evil /* \\ \u202e\"x\"\n"), `one two * / evil / * \ "x"`,
		},
	} {
		if one.got != one.want {
			t.Errorf("%s: got %s, want %s", name, one.got, one.want)
		}
	}
}

// A property_map key with dots is a path into an object, and gets to the runtime as it is.
func TestGenerate_PathsIntoObjects(t *testing.T) {
	event := testSessionStartedEvent()
	event.Properties = map[string]spec.PropertyDef{"price": {Type: spec.PropertyTypeObject}}
	event.ProviderOverrides = map[string]spec.ProviderOverride{"ga4": {PropertyMap: map[string]string{
		"price.amount": "price.total", "price.tax.net-eu": "tax",
	}}}
	for _, lang := range codegen.RegisteredLangs() {
		dir := t.TempDir()
		if err := codegen.Run([]*spec.EventDef{event}, lang, dir, "", "", "", nil); err != nil {
			t.Errorf("%s: %v", lang, err)
			continue
		}
		var all strings.Builder
		for _, text := range generated(t, dir) {
			all.WriteString(text)
		}
		for _, want := range []string{`"price.amount"`, `"price.total"`, `"price.tax.net-eu"`} {
			if !strings.Contains(all.String(), want) {
				t.Errorf("%s has no %s", lang, want)
			}
		}
	}
}

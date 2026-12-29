package gitref

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"https://TOKEN@example.com/a.git":                                                           "https://***@example.com/a.git",
		"https://user:TOKEN@example.com/a.git@main":                                                 "https://***@main",
		"https://user:TO/KE@N@example.com/a.git":                                                    "https://***@example.com/a.git",
		"ssh://git:TOKEN@example.com/a.git":                                                         "ssh://***@example.com/a.git",
		"HTTPS://TOKEN@a.example 'http://TOKEN@b.example'":                                          "HTTPS://***@a.example 'http://***@b.example'",
		"--upload-pack=x https://TOKEN@example.com":                                                 "--upload-pack=x https://***@example.com",
		"fatal: could not read Password for 'https://TOKEN@example.com': terminal prompts disabled": "fatal: could not read Password for 'https://***@example.com': terminal prompts disabled",

		"https://example.com/a.git":        "https://example.com/a.git",
		"ssh://git@example.com:22/a.git":   "ssh://git@example.com:22/a.git",
		"file:///tmp/remote":               "file:///tmp/remote",
		"C:/Users/x/remote":                "C:/Users/x/remote",
		"../remote":                        "../remote",
		"git@example.com:org/a.git":        "git@example.com:org/a.git",
		`C:\specs\a.git and /srv/me@home/`: `C:\specs\a.git and /srv/me@home/`,
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// The advice must not be to use the setting the value is already in, nor name another one,
// unless that one is the way out.
func TestCheck_AdviceFitsSetting(t *testing.T) {
	setting := regexp.MustCompile(`registry\.\w+`)
	for _, value := range []string{"HEAD", "main~1", "a..b", "main@{1}", "refs/heads/main", "-x"} {
		for name, check := range map[string]func(string) []string{
			"registry.ref": CheckRef, "registry.branch": CheckBranch, "registry.remote": CheckRemote,
		} {
			why := check(value)
			if why == nil {
				if name != "registry.remote" {
					t.Errorf("%s: %s is allowed", name, value)
				}
				continue
			}
			var want []string
			if name == "registry.ref" && value == "HEAD" {
				want = []string{"registry.branch"}
			}
			if got := setting.FindAllString(strings.Join(why, " "), -1); !slices.Equal(got, want) {
				t.Errorf("%s: %s names the settings %q, want %q:\n%s", name, value, got, want, strings.Join(why, "\n"))
			}
		}
	}
}

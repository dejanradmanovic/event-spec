package gitref

import "testing"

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
		"git@example.com:org/a.git":        "git@example.com:org/a.git",
		`C:\specs\a.git and /srv/me@home/`: `C:\specs\a.git and /srv/me@home/`,
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

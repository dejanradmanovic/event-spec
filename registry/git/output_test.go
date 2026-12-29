package git

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactingWriter(t *testing.T) {
	var got bytes.Buffer
	w := &redactingWriter{to: &got}
	for _, step := range []struct{ write, want string }{
		{"Receiving objects:  10%\r", "Receiving objects:  10%\r"},
		{"Receiving objects: 100%\r\nfatal: 'https://TO", "Receiving objects: 100%\r\n"},
		{"KEN@example.com/a.git'", ""},
		{"\nlast 'https://TOKEN@example.com'", "fatal: 'https://***@example.com/a.git'\n"},
	} {
		got.Reset()
		if n, err := w.Write([]byte(step.write)); err != nil || n != len(step.write) {
			t.Fatalf("Write = %d, %v", n, err)
		}
		if got.String() != step.want {
			t.Errorf("after %q: passed on %q, want %q", step.write, got.String(), step.want)
		}
	}
	got.Reset()
	if err := w.Flush(); err != nil || got.String() != "last 'https://***@example.com'" {
		t.Errorf("Flush passed on %q, %v", got.String(), err)
	}
}

// pullWithToken pulls from a server that refuses it, with git's config as given, and returns
// everything that was printed and the error.
func pullWithToken(t *testing.T, status int, remote, gitconfig func(host string) string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="specs"`)
		w.WriteHeader(status)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")

	home := t.TempDir()
	// The empty helper keeps the computer's own from asking the user.
	config := "[credential]\n\thelper =\n" + gitconfig(host)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	printed, err := os.Create(filepath.Join(home, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = printed
	_, pullErr := NewWithPull(t.Context(), Config{Remote: remote(host), CacheDir: filepath.Join(home, "cache")})
	os.Stderr = stderr
	_ = printed.Close()
	if pullErr == nil {
		t.Fatal("the pull worked")
	}
	text, err := os.ReadFile(printed.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(text) + pullErr.Error()
}

func TestPull_HidesCredentials(t *testing.T) {
	none := func(string) string { return "" }
	for name, tt := range map[string]struct {
		status            int
		remote, gitconfig func(host string) string
		want              string // what git still says
	}{
		"token in remote": {
			status: 401, remote: func(host string) string { return "http://SENTINEL@" + host + "/a.git" }, gitconfig: none,
			want: "could not read Password for 'http://***@",
		},
		"token in insteadOf": {
			status: 401, remote: func(string) string { return "https://example.com/a.git" },
			gitconfig: func(host string) string {
				return "[url \"http://SENTINEL@" + host + "/\"]\n\tinsteadOf = https://example.com/\n"
			},
			want: "could not read Password for 'http://***@",
		},
		"password in remote": {
			status: 401, remote: func(host string) string { return "http://user:SENTINEL@" + host + "/a.git" }, gitconfig: none,
			want: "Authentication failed",
		},
		"no credentials": {
			status: 404, remote: func(host string) string { return "http://" + host + "/a.git" }, gitconfig: none,
			want: "/a.git/' not found",
		},
	} {
		t.Run(name, func(t *testing.T) {
			text := pullWithToken(t, tt.status, tt.remote, tt.gitconfig)
			if strings.Contains(text, "SENTINEL") {
				t.Errorf("the credential was printed:\n%s", text)
			}
			if !strings.Contains(text, tt.want) {
				t.Errorf("git's own message is missing, want %q:\n%s", tt.want, text)
			}
		})
	}
}

func TestErrors_HideCredentials(t *testing.T) {
	const remote = "https://user:SENTINEL@example.invalid/a.git"
	r := &Resolver{cfg: Config{Remote: remote, Ref: "v1"}}
	for _, err := range []error{
		r.unresolvedRef(t.Context(), t.TempDir(), "registry.ref", "v1", nil),
		Config{Remote: "--config=x=" + remote}.checkConfig(),
	} {
		if text := err.Error(); strings.Contains(text, "SENTINEL") || !strings.Contains(text, "https://***@example.invalid/a.git") {
			t.Errorf("want the address without its credentials:\n%s", text)
		}
	}
}

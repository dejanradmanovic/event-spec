package spec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// envVarName matches a conventional environment variable name, such as AMPLITUDE_API_KEY.
var envVarName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// secretRef is how an error names a configured secret's variable or file: the value
// itself when it looks like one, else a placeholder. A secret put in place of the name or
// path by mistake then stays out of the error, and so out of logs.
func secretRef(value string, isName func(string) bool) string {
	if isName(value) {
		return fmt.Sprintf("%q", value)
	}
	return "(the configured value, not shown)"
}

func looksLikeEnvVar(s string) bool { return envVarName.MatchString(s) }

func looksLikePath(s string) bool { return strings.ContainsAny(s, `/\`) }

// withoutPath is err with the path a *fs.PathError carries left out.
func withoutPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: %w", pe.Op, pe.Err)
	}
	return err
}

// ResolveSecret resolves a credential value based on its declared secret type.
// Supported types:
//
//	"env_var"  — value is an env var name or "${VAR}" reference; reads from the environment.
//	"file"     — value is a file path; reads and trims the file contents.
//	"inline"   — value is the literal secret (dev only).
//	""         — a "${VAR}" reference is read from the environment, as with
//	             "env_var"; any other value is the literal secret.
func ResolveSecret(value, secretType string) (string, error) {
	switch secretType {
	case "":
		if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
			return ResolveSecret(value, "env_var")
		}
		return value, nil
	case "inline":
		return value, nil
	case "env_var":
		name := value
		if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
			name = value[2 : len(value)-1]
		}
		v := os.Getenv(name)
		if v == "" {
			return "", fmt.Errorf("env var %s is not set", secretRef(name, looksLikeEnvVar))
		}
		return v, nil
	case "file":
		data, err := os.ReadFile(value)
		if err != nil {
			if !looksLikePath(value) {
				err = withoutPath(err)
			}
			return "", fmt.Errorf("read secret file %s: %w", secretRef(value, looksLikePath), err)
		}
		return strings.TrimSpace(string(data)), nil
	default:
		return "", fmt.Errorf("unknown secret type %q; expected env_var, file, or inline", secretType)
	}
}

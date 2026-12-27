package provider

import (
	"strings"
	"testing"
)

// A secret put where its variable name or file path goes stays out of the error, which is
// logged; a value that looks like a name or a path is shown, to say what to fix.
func TestResolveSecretErrorsLeaveOutSecrets(t *testing.T) {
	const key = "sk_live_51HqLyjWDarjtT1zdp7dc" //nolint:gosec // a made-up key
	for _, tc := range []struct {
		value, secretType, want string
	}{
		{key, "env_var", "provider: env var (the configured value, not shown) is not set"},
		{"EVENT_SPEC_TEST_UNSET_VAR", "env_var", `provider: env var "EVENT_SPEC_TEST_UNSET_VAR" is not set`},
		{"${EVENT_SPEC_TEST_UNSET_VAR}", "env_var", `provider: env var "EVENT_SPEC_TEST_UNSET_VAR" is not set`},
		{key, "file", "provider: reading secret file (the configured value, not shown): open: "},
		{"/nonexistent/event-spec/key", "file", `provider: reading secret file "/nonexistent/event-spec/key": open /nonexistent/event-spec/key: `},
	} {
		_, err := ResolveSecret(tc.value, SecretType(tc.secretType))
		if err == nil {
			t.Fatalf("ResolveSecret(%q, %q): no error", tc.value, tc.secretType)
		}
		if !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("ResolveSecret(%q, %q) = %q, want it to start %q", tc.value, tc.secretType, err, tc.want)
		}
		if tc.value == key && strings.Contains(err.Error(), key) {
			t.Errorf("the error shows the secret: %q", err)
		}
	}
}

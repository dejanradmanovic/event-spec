package gitref

import (
	"regexp"
	"strings"
)

// userinfoRe matches the start of a URL up to its last "@". That can be more than the user and
// the password: git takes neither from a URL whose password has a raw "/" in it, but still
// prints them.
var userinfoRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S*@`)

// Redact replaces the user and the password in every URL in text by "***". A user without a
// password can be an access token, except over SSH, where it stays.
func Redact(text string) string {
	return userinfoRe.ReplaceAllStringFunc(text, func(match string) string {
		scheme, userinfo, _ := strings.Cut(match, "://")
		if strings.Contains(strings.ToLower(scheme), "ssh") && !strings.Contains(userinfo, ":") {
			return match
		}
		return scheme + "://***@"
	})
}

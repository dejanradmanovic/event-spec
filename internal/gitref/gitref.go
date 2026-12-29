// Package gitref says which values of registry.remote, registry.branch and registry.ref can't
// be given to git. `event-spec pull` refuses them before it runs git, and validate reports them.
package gitref

import (
	"regexp"
	"strings"
)

// revExprRe matches the syntax git forbids in a ref name and reads as a
// revision expression instead: the characters git-check-ref-format(1) rules
// out, plus "..", "@{" and a leading "-". None of them can appear in a tag
// name, a branch name or a SHA, so a Ref containing one cannot name anything
// the remote has.
var revExprRe = regexp.MustCompile(`[\s~^:?*\[\\]|\.\.|@\{|^-`)

// CheckRemote returns why value can't be the address of a remote, in lines, or nil when git can
// be given it. Git would read one that begins with "-" as an option, and some options run a
// command: "--upload-pack=<command>".
func CheckRemote(value string) []string {
	if strings.HasPrefix(value, "-") {
		return []string{
			"an address cannot begin with \"-\", which git would read as an",
			"option rather than an address",
		}
	}
	return nil
}

// CheckRef returns why value can't be registry.ref, in lines, or nil when it can.
func CheckRef(value string) []string {
	if value == "HEAD" {
		return []string{
			"HEAD is whichever commit the cache is already on, not a ref the",
			"remote has: to follow the default branch, use registry.branch",
		}
	}
	return checkName(value)
}

// CheckBranch returns why value can't be registry.branch, in lines, or nil when it can.
func CheckBranch(value string) []string {
	if value == "HEAD" {
		return []string{
			"HEAD is whichever commit the cache is already on, not a branch:",
			"give the name of the branch to follow, such as main",
		}
	}
	return checkName(value)
}

// checkName applies git's own refname rules, which a branch and a ref share. The leading dash
// is reported separately from the rest: it is an argument-injection guard rather than revision
// syntax, and a reader told to look for "~ ^ : ? * [" would not find the dash among them.
// revExprRe matches it too, so the value stays rejected even if these cases are ever reordered.
func checkName(value string) []string {
	switch {
	case value == "":
		return nil
	case strings.HasPrefix(value, "-"):
		return []string{
			"a ref name cannot begin with \"-\", which a command line would",
			"read as an option rather than a name",
		}
	case revExprRe.MatchString(value):
		return []string{
			"it contains revision-expression syntax — a space, ~ ^ : ? * [ \\,",
			"\"..\" or \"@{\" — which git does not allow in a ref name",
		}
	case strings.HasPrefix(value, "refs/"):
		return []string{
			"name it the way the remote names it, without the refs/ prefix:",
			"main, not refs/heads/main",
		}
	}
	return nil
}

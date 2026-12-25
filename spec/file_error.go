package spec

import (
	"fmt"
	"regexp"
	"strconv"
)

// FileError is a spec, source, destination or workspace config file that could not be read
// or parsed. Its message is "<op> <path>: <cause>", such as "parse specs/a.yaml: yaml: line 3:
// did not find expected key".
type FileError struct {
	Op   string // "read" or "parse"
	Path string
	Err  error
}

func (e *FileError) Error() string { return fmt.Sprintf("%s %s: %v", e.Op, e.Path, e.Err) }

func (e *FileError) Unwrap() error { return e.Err }

var yamlLine = regexp.MustCompile(`\bline (\d+)\b`)

// Line is the 1-based line the YAML parser reported the problem at, or 0 when it named none.
func (e *FileError) Line() int {
	if e.Op != "parse" || e.Err == nil {
		return 0
	}
	m := yamlLine.FindStringSubmatch(e.Err.Error())
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

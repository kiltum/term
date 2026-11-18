package termcli

import "strings"

// stringListFlag collects a repeatable string flag.
type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, " ") }
func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

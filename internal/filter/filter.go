// Package filter selects names with an include and an exclude pattern.
package filter

import "regexp"

// Filter matches names. The zero value matches everything.
type Filter struct{ include, exclude *regexp.Regexp }

// New compiles a filter. Patterns must match the whole name; an empty pattern
// is ignored.
func New(include, exclude string) (Filter, error) {
	in, err := compile(include)
	if err != nil {
		return Filter{}, err
	}
	ex, err := compile(exclude)
	return Filter{in, ex}, err
}

func compile(p string) (*regexp.Regexp, error) {
	if p == "" {
		return nil, nil
	}
	return regexp.Compile("^(?:" + p + ")$")
}

// Match reports whether name is included and not excluded.
func (f Filter) Match(name string) bool {
	return (f.include == nil || f.include.MatchString(name)) &&
		(f.exclude == nil || !f.exclude.MatchString(name))
}

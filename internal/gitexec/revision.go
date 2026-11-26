package gitexec

// RevisionError says why a value is not a single revision Pyra will pass to
// git. Reason completes a sentence about the value, such as "must not start
// with '-'".
type RevisionError struct {
	Value  string
	Reason string
}

func (e *RevisionError) Error() string { return "revision " + quote(e.Value) + " " + e.Reason }

// CheckRevision refuses a value that git could read as an option, or as more
// than one revision, before it reaches a git argument list. Every revision Pyra
// takes from a flag or a caller goes through it: a value such as
// "--output=<file>" must never pass. It does not check that the revision
// exists; `rev-parse --verify` does that.
func CheckRevision(ref string) error {
	reject := func(reason string) error { return &RevisionError{Value: ref, Reason: reason} }
	switch {
	case ref == "":
		return reject("is required")
	case ref[0] == '-':
		return reject("must not start with '-'")
	case containsDotDot(ref):
		return reject("must be a single revision (use base and head for a range)")
	case len(ref) > 256:
		return reject("is too long")
	}
	for _, r := range ref {
		if r <= ' ' || r == 0x7f {
			return reject("must not contain whitespace or control characters")
		}
	}
	return nil
}

func containsDotDot(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '.' && s[i+1] == '.' {
			return true
		}
	}
	return false
}

func quote(s string) string {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c < ' ' || c == 0x7f:
			b = append(b, '\\', 'x', "0123456789abcdef"[c>>4], "0123456789abcdef"[c&0xf])
		default:
			b = append(b, c)
		}
	}
	return string(append(b, '"'))
}

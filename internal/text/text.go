// Copyright (c) 2026 Neomantra Corp.

// Package nt3dtext makes text that came from outside, such as a name in a file
// or a URI, safe to put in an error or on screen.
package nt3dtext

import (
	"net/url"
	"strings"
)

// Printable returns s as text safe to show: one line of printable
// characters, of at most limit bytes, with what was cut marked.
func Printable(s string, limit int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == '�' || r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' || r == ' ' || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			r = ' '
		}
		if r == ' ' {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		if b.Len()+len(string(r)) > limit {
			return b.String() + "…"
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Redact returns uri as it is safe to show in an error or on screen: without
// its query and fragment, where keys and tokens travel, and with a password
// in it masked. A URI that cannot be read as one is cut at its first '?' or
// '#'.
func Redact(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		if i := strings.IndexAny(uri, "?#"); i >= 0 {
			uri = uri[:i]
		}
		return uri
	}
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
	return u.Redacted()
}

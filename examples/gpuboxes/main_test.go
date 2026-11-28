// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"slices"
	"testing"
)

// A replaced field is released only when no session's last frame drew it:
// a session that sat a frame out (the picture-in-picture while hidden)
// still holds bind groups over the field it last drew, however many frames
// the other session has encoded since.
func TestRetiredFieldsWaitForEverySession(t *testing.T) {
	a, b, c := &field{}, &field{}, &field{}
	for _, tc := range []struct {
		name          string
		retired, held []*field
		free, keep    []*field
	}{
		{"both sessions drew the new field", []*field{a}, []*field{b, b}, []*field{a}, nil},
		{"the hidden session last drew the old one", []*field{a}, []*field{b, a}, nil, []*field{a}},
		{"a session that never drew holds nothing", []*field{a}, []*field{b, nil}, []*field{a}, nil},
		{"two replaced, one still held", []*field{a, b}, []*field{c, a}, []*field{b}, []*field{a}},
		{"nothing retired", nil, []*field{a, a}, nil, nil},
	} {
		free, keep := unheld(tc.retired, tc.held...)
		if !slices.Equal(free, tc.free) || !slices.Equal(keep, tc.keep) {
			t.Errorf("%s: free %v keep %v, want free %v keep %v", tc.name, free, keep, tc.free, tc.keep)
		}
	}
}

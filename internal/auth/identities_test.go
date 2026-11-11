package auth

import "testing"

func TestUsernameFrom(t *testing.T) {
	for _, c := range []struct {
		hints []string
		want  string
	}{
		{[]string{"alice"}, "alice"},
		{[]string{"", "bob.smith@example.org"}, "bob-smith"},
		{[]string{"jörg"}, "j-rg"},
		{[]string{"a__b"}, "a_b"},
		{[]string{"--x--"}, "user"},
		{[]string{"current", "c@x"}, "user"},
		{[]string{"x", "日本"}, "user"},
		{[]string{"averyveryveryveryverylongusername-x"}, "averyveryveryveryverylongusernam"},
	} {
		if got := usernameFrom(c.hints...); got != c.want {
			t.Errorf("%q: %q, want %q", c.hints, got, c.want)
		}
	}
}

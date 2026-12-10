package greet

import "testing"

func TestGreeting(t *testing.T) {
	tests := map[string]string{
		"Ada": "Hello, Ada!",
		"  ":  "Hello, stranger!",
	}
	for name, want := range tests {
		if got := Greeting(name); got != want {
			t.Errorf("Greeting(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestWelcome(t *testing.T) {
	if got := Welcome([]string{"Ada", " ", "Linus"}); got != 2 {
		t.Errorf("Welcome = %d, want 2", got)
	}
}

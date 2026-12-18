package text

import "testing"

func TestClean(t *testing.T) {
	got := Clean("a\tb\r\nc\x1b[31m\u200d\ufe0f\u202e \U0001F1E6\U0001F1F1\U0001F1FD")
	if got != "a    b\nc[31m [AL]X" {
		t.Fatalf("clean gave %q", got)
	}
}

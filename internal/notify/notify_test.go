package notify

import (
	"slices"
	"strings"
	"testing"
)

func TestMessageTextCannotBecomeOptionsOrMarkup(t *testing.T) {
	a := args("--urgency=critical", `<b>hi</b> & C:\new`)
	sep := slices.Index(a, "--")
	if sep != len(a)-3 || a[sep+1] != "--urgency=critical" {
		t.Fatalf("title and body must follow --: %q", a)
	}
	if want := `&lt;b&gt;hi&lt;/b&gt; &amp; C:\\new`; a[sep+2] != want {
		t.Fatalf("body %q, want %q", a[sep+2], want)
	}
}

func TestLongMessagesAreCutBeforeEscaping(t *testing.T) {
	a := args("Ana", strings.Repeat("&", maxBody+50))
	if want := strings.Repeat("&amp;", maxBody-1) + "…"; a[len(a)-1] != want {
		t.Fatalf("body %q", a[len(a)-1])
	}
}

func TestMessageNamesTheSenderInGroups(t *testing.T) {
	if title, body := Message("Ana", false, "Ana K", "hi"); title != "Ana" || body != "hi" {
		t.Errorf("direct: %q, %q", title, body)
	}
	if title, body := Message("Family", true, "Mom", "dinner"); title != "Family" || body != "Mom: dinner" {
		t.Errorf("group: %q, %q", title, body)
	}
}

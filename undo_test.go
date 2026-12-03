package slate

import (
	"context"
	"testing"
)

// Undo takes back what was typed and stops at the document the editor
// opened with.
func TestUndoKeepsTheOpeningDocument(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "body\n", Cols: 40, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ed.Key(Key{Name: "x"})
	for range 3 {
		ed.Key(Key{Name: "z", Mod: Ctrl})
	}
	if md, err := ed.Markdown(context.Background()); err != nil || md != "body\n" {
		t.Fatalf("after undo the document is %q, %v", md, err)
	}
}

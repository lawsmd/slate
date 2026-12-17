package bubble

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/browser/browsertest"
)

// TestEmptyPasteAsksForAnImage sends a block what terminals send for a
// clipboard with no text, and the keys that mean the same. The test leaves
// the clipboard alone: whatever it holds, the block either hands the host an
// image or reports that there is none.
func TestEmptyPasteAsksForAnImage(t *testing.T) {
	browsertest.Need(t)
	asked := make(chan struct{}, 8)
	ed, err := slate.New(slate.Options{
		Cols: 20, Rows: 5,
		StoreImage: func(context.Context, string, []byte) (string, error) {
			asked <- struct{}{}
			return "a.png", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	m := New(ed)
	defer m.Close()

	for name, msg := range map[string]tea.Msg{
		"an empty paste": tea.PasteMsg{},
		"ctrl+v":         tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl},
		"alt+v":          tea.KeyPressMsg{Code: 'v', Mod: tea.ModAlt},
	} {
		m.Update(msg)
		late := time.After(20 * time.Second)
		for waiting := true; waiting; {
			select {
			case <-asked:
				waiting = false
			case ev := <-ed.Events():
				if failed, ok := ev.(slate.Failed); ok && failed.Op == "PasteImage" {
					waiting = false
				}
			case <-late:
				t.Fatalf("%s did not ask for an image", name)
			}
		}
	}

	m.Update(tea.PasteMsg{Content: "words"})
	select {
	case <-asked:
		t.Error("pasted text asked for an image")
	case <-time.After(200 * time.Millisecond):
	}
}

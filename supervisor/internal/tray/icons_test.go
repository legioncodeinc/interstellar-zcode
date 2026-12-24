package tray

import (
	"bytes"
	"image/png"
	"testing"
)

func TestTemplateIconsAreMonochromeAndDistinct(t *testing.T) {
	states := []State{StateStarting, StateHealthy, StateDegraded, StatePaused, StateOffline}
	seen := make(map[string]State, len(states))
	for _, state := range states {
		data := iconPNG(state)
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode %s icon: %v", state, err)
		}
		if img.Bounds().Dx() != 22 || img.Bounds().Dy() != 22 {
			t.Fatalf("%s icon has bounds %v", state, img.Bounds())
		}
		signature := string(data)
		if previous, ok := seen[signature]; ok {
			t.Fatalf("%s and %s icons are identical", previous, state)
		}
		seen[signature] = state

		nonTransparent := 0
		for y := 0; y < 22; y++ {
			for x := 0; x < 22; x++ {
				r, g, b, a := img.At(x, y).RGBA()
				if r != 0 || g != 0 || b != 0 {
					t.Fatalf("%s icon contains a non-black pixel", state)
				}
				if a != 0 {
					nonTransparent++
				}
			}
		}
		if nonTransparent == 0 {
			t.Fatalf("%s icon is empty", state)
		}
	}
}

func TestUnknownStateUsesStartingTemplate(t *testing.T) {
	if !bytes.Equal(iconPNG(State("unknown")), iconPNG(StateStarting)) {
		t.Fatal("unknown state did not use the starting template")
	}
}

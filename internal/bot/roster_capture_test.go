package bot

import (
	"image"
	"math"
	"testing"
)

func TestNativeRosterFrames(t *testing.T) {
	for _, name := range []string{"heroes", "heroes-bottom", "mercenaries", "mercenaries-bottom"} {
		t.Run(name, func(t *testing.T) {
			raw := nativeWindowFrame(t, name)
			requireAncientOCR(t)
			client, err := findViewport(raw, raw.Bounds())
			if err != nil {
				t.Fatal(err)
			}
			screen := compactCrop(raw, client)
			c, err := recognizedGame(screen)
			heroes := name == "heroes" || name == "heroes-bottom"
			if err != nil || !c.known || c.heroes != heroes || c.mercenaries == heroes || c.questDialog || c.mercenaryDialog {
				t.Fatalf("roster context %+v err=%v", c, err)
			}
			f := gameFrame{image: screen, context: c}
			m, err := readMercenaryObservation(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			if !heroes {
				// Each view contains four complete Collect rows. The last view
				// exposes the fifth card with some track still below the thumb.
				if !m.readable || !m.thumbFound || m.top != (name == "mercenaries") || m.bottom || len(m.collect) != 4 || len(m.dead)+len(m.start)+len(m.running) != 0 {
					t.Fatalf("unexpected roster %+v", m)
				}
				if m.vacancy || m.clippedHire || m.recruiting || m.recruitReward != (image.Point{}) {
					t.Fatal("ruby or relic reward mistaken for recruitment")
				}
				return
			}
			if m.notify != (name == "heroes") {
				t.Errorf("wrong mercenary alert state: %t", m.notify)
			}
			bottom := name == "heroes-bottom"
			o, err := readHeroObservation(t.Context(), f, heroReaders{readHeroGold, readHeroPrice, readHeroLevel}, nil)
			if err != nil || !o.x1 || !o.thumbFound || o.bottom != bottom || o.found != bottom {
				t.Fatalf("unexpected hero observation %+v err=%v", o, err)
			}
			if !bottom {
				return
			}
			// The upgrade footer is already visible at Alabaster with Astraea still for hire.
			if _, known, enabled, err := readHeroUpgradeFooter(t.Context(), screen); err != nil || !known || !enabled {
				t.Fatalf("footer known=%t enabled=%t err=%v", known, enabled, err)
			}
			if !o.owned || o.level != 210 || math.Abs(o.gold-(157+math.Log10(1.233))) > .001 || math.Abs(o.nextPrice-(159+math.Log10(8.958))) > .001 {
				t.Fatalf("Alabaster or successor price misread: %+v", o)
			}
			startup, err := readStartupHeroObservation(t.Context(), f, heroReaders{}, nil, startupSweep{})
			if err != nil || !startup.found || !startup.owned || startup.button != o.button {
				t.Fatalf("startup did not pick Alabaster: %+v err=%v", startup, err)
			}
		})
	}
}

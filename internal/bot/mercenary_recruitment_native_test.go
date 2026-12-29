package bot

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMercenaryRecruitmentNativeIcons(t *testing.T) {
	// The atlas contains only the reward column from native Steam captures.
	icons := loadTestImage(t, "../../testdata/mercenary-recruit-icons.png")
	screen := image.NewRGBA(image.Rect(0, 0, 3408, 1917))
	row := image.Pt(1022, 1695)
	icon := image.Rect(1308, 1628, 1448, 1762)
	for i, tc := range []struct {
		name      string
		isRecruit bool
	}{
		{"running recruitment", true},
		{"completed recruitment", true},
		{"rubies", false},
		{"gold", false},
		{"relic", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draw.Draw(screen, icon, icons, image.Pt(i*icon.Dx(), 0), draw.Src)
			if got := mercenaryRecruitIcon(screen, row); got != tc.isRecruit {
				t.Fatalf("recruitment icon = %t, want %t", got, tc.isRecruit)
			}
		})
	}
}

// Native frames are local evidence. Set MERCENARY_RECRUITMENT_FIXTURES to the
// directory containing the recorded viewport images to run the roster checks.
func TestMercenaryRecruitmentLocalFrames(t *testing.T) {
	dir := os.Getenv("MERCENARY_RECRUITMENT_FIXTURES")
	if dir == "" {
		t.Skip("local mercenary recruitment frames unavailable")
	}
	requireAncientOCR(t)

	const buttonX = 1022
	assertRows := func(t *testing.T, label string, got []image.Point, wantY []int) {
		t.Helper()
		want := make([]image.Point, len(wantY))
		for i, y := range wantY {
			want[i] = image.Pt(buttonX, y)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s rows = %v, want %v", label, got, want)
		}
	}
	for _, tc := range []struct {
		name                         string
		collect, start, running      []int
		recruitY                     int
		completed                    bool
		bottom, vacancy, clippedHire bool
	}{
		{name: "free-top", collect: []int{827}, start: []int{1116, 1405, 1695}, clippedHire: true},
		{name: "free-bottom", start: []int{946, 1235, 1524}, bottom: true, vacancy: true},
		{name: "all-working", running: []int{827, 1116, 1405, 1695}, recruitY: 1695},
		{name: "recruit-completed", collect: []int{827, 1116, 1405}, recruitY: 1695, completed: true},
		{name: "recruit-roster", collect: []int{827, 1116, 1405}, start: []int{1695}},
		// The lower idle card is the newly recruited mercenary.
		{name: "new-mercenary", collect: []int{796, 1079}, start: []int{1368, 1657}, bottom: true},
		{name: "next-s-running", collect: []int{796, 1079, 1368}, running: []int{1657}, recruitY: 1657, bottom: true},
		{name: "next-rewards-done", start: []int{796, 1079, 1368}, running: []int{1657}, recruitY: 1657, bottom: true},
		{name: "next-vacancy", collect: []int{1235}, start: []int{1524}, bottom: true, vacancy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := loadTestImage(t, filepath.Join(dir, tc.name+".png"))
			if screen.Bounds().Size() != image.Pt(3408, 1917) {
				t.Fatalf("unexpected capture size %v", screen.Bounds().Size())
			}
			game, err := recognizedGame(screen)
			if err != nil || !game.known || !game.mercenaries || game.questDialog || game.mercenaryDialog {
				t.Fatalf("active mercenary roster unrecognized: %v", err)
			}
			o, err := readMercenaryObservation(t.Context(), gameFrame{image: screen, context: game})
			if err != nil || !o.readable {
				t.Fatalf("roster unreadable: %v", err)
			}
			if !o.thumbFound || o.top == tc.bottom || o.bottom != tc.bottom || o.vacancy != tc.vacancy || o.clippedHire != tc.clippedHire {
				t.Errorf("thumb=%t, top=%t, bottom=%t, vacancy=%t, clipped hire=%t", o.thumbFound, o.top, o.bottom, o.vacancy, o.clippedHire)
			}
			var reward image.Point
			if tc.completed {
				reward = image.Pt(buttonX, tc.recruitY)
			}
			if o.recruiting != (tc.recruitY != 0 && !tc.completed) || o.recruitReward != reward {
				t.Errorf("recruiting=%t, recruitment reward=%v", o.recruiting, o.recruitReward)
			}
			for _, row := range mercenaryRows(screen) {
				if got := mercenaryRecruitIcon(screen, row); got != (row.Y == tc.recruitY) {
					t.Errorf("recruitment icon at %v = %t", row, got)
				}
			}
			if tc.completed {
				o.frame.id = 1
				planner := mercenaryPlanner{}
				planner.observe(o, o.frame.at)
				a, ok := planner.action(o.frame.at)
				if !ok || !a.mercenary.recruit || !mercenaryActionStable(a, o.frame) {
					t.Fatal("valid recruitment Collect was rejected")
				}
				after := o.frame
				after.id++
				after.image = loadTestImage(t, filepath.Join(dir, "recruit-roster.png"))
				if mercenaryActionStable(a, after) {
					t.Fatal("stale recruitment Collect would click Start Quest")
				}
			}
			assertRows(t, "collect", o.collect, tc.collect)
			assertRows(t, "start", o.start, tc.start)
			assertRows(t, "running", o.running, tc.running)
			assertRows(t, "dead", o.dead, nil)
		})
	}
}

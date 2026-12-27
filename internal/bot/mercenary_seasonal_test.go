package bot

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"testing"
	"time"

	"clicker-heroes-bot/internal/achievementgoal"

	xdraw "golang.org/x/image/draw"
)

func mercenarySeasonalScreen(t *testing.T, selected int) image.Image {
	t.Helper()
	regular := loadTestImage(t, "../../testdata/mercenary-quests-random-skill.png")
	recruitment := loadTestImage(t, "../../testdata/mercenary-recruitment.png")
	b := regular.Bounds()
	screen := image.NewRGBA(b)
	draw.Draw(screen, b, regular, b.Min, draw.Src)

	// Match the recorded Clickmas layout using existing quest text and controls.
	rect := func(left, top, right, bottom int) image.Rectangle {
		return image.Rectangle{Min: mercenaryPoint(b, left, top), Max: mercenaryPoint(b, right, bottom)}
	}
	title := rect(279, 95, 721, 124)
	narrow := title
	narrow.Min.X += 13
	narrow.Max.X -= 13
	draw.Draw(screen, title, image.NewUniform(regular.At(title.Min.X, title.Min.Y)), image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(screen, narrow, regular, title, draw.Src, nil)

	clear := rect(203, 124, 601, 877)
	draw.Draw(screen, clear, image.NewUniform(regular.At(clear.Min.X, clear.Min.Y)), image.Point{}, draw.Src)
	for i, top := range []int{127, 275, 426, 577, 728} {
		card := rect(203, top, 601, top+146)
		switch i {
		case 0:
			draw.Draw(screen, card, image.NewUniform(color.RGBA{85, 117, 180, 255}), image.Point{}, draw.Src)
		case 1:
			draw.Draw(screen, card, recruitment, mercenaryPoint(b, 203, 200), draw.Src)
		default:
			draw.Draw(screen, card, regular, mercenaryPoint(b, 203, []int{352, 503, 654}[i-2]), draw.Src)
		}
		if selected >= 0 && selected != i {
			draw.Draw(screen, card, image.NewUniform(color.RGBA{A: 204}), image.Point{}, draw.Over)
		}
	}
	if selected >= 0 {
		selectedFrame := loadTestImage(t, "../../testdata/mercenary-selected.png")
		buttons := rect(645, 457, 775, 671)
		draw.Draw(screen, buttons, selectedFrame, buttons.Min, draw.Src)
	}
	return screen
}

func TestMercenarySeasonalQuestOCR(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		selected int
	}{
		{"offer", -1},
		{"recruitment", 1},
		{"ruby", 3},
		{"seasonal present", 0},
	} {
		for _, divisor := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/1/%d", tc.name, divisor), func(t *testing.T) {
				im := mercenarySeasonalScreen(t, tc.selected)
				if divisor > 1 {
					scaled := image.NewRGBA(image.Rectangle{Max: im.Bounds().Size().Div(divisor)})
					xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), im, im.Bounds(), draw.Src, nil)
					im = scaled
				}
				game, err := recognizedGame(im)
				if err != nil || !game.questDialog {
					t.Fatalf("quest dialog context=%+v err=%v", game, err)
				}
				o, err := readMercenaryObservation(ctx, gameFrame{image: im, context: game})
				if tc.selected == 0 {
					if err == nil || err.Error() != "unsupported seasonal mercenary quest selected" || o.selected != 0 || o.readable || o.okay != (image.Point{}) {
						t.Fatalf("seasonal quest accepted: %+v err=%v", o, err)
					}
					return
				}
				if err != nil || !o.readable || o.selected != tc.selected || len(o.quests) != 5 || o.quests[0] != (mercenaryQuest{}) {
					t.Fatalf("unexpected quest observation %+v err=%v", o, err)
				}
				if tc.selected < 0 {
					if p, err := readMercenaryQuestOkay(ctx, im); err == nil || p != (image.Point{}) {
						t.Fatalf("Reroll-only offer returned an Okay target at %v", p)
					}
					if chooseMercenaryQuest(o.quests) != 1 || chooseMercenaryQuestForGoal(o.quests, achievementgoal.QuestPriority{}, false) != 3 {
						t.Fatalf("unexpected recruitment or ruby choice: %+v", o.quests)
					}
				} else if o.okay != mercenaryPoint(im.Bounds(), 710, 480) {
					t.Fatalf("unexpected Okay target %v", o.okay)
				}
				for _, choice := range []struct {
					index    int
					reward   string
					duration time.Duration
					y        int
				}{{1, "recruitment", 8 * time.Hour, 347}, {3, "rubies", 2 * time.Hour, 649}} {
					if tc.selected >= 0 && tc.selected != choice.index {
						continue
					}
					q := o.quests[choice.index]
					if q.reward != choice.reward || q.duration != choice.duration || q.point != mercenaryPoint(im.Bounds(), 400, choice.y) {
						t.Fatalf("quest %d at wrong row: %+v", choice.index, q)
					}
				}
			})
		}
	}
}

func TestMercenarySeasonalStabilityChecksBottomQuest(t *testing.T) {
	im := mercenarySeasonalScreen(t, -1)
	b := im.Bounds()
	frame := gameFrame{image: im, context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: b}}
	action := gameAction{frame: frame, point: mercenaryPoint(b, 400, 800), mercenary: mercenaryCommand{step: selectMercenaryQuest, quest: 4}}
	if !mercenaryActionStable(action, frame) {
		t.Fatal("unchanged bottom seasonal offer was rejected")
	}
	changed := image.NewRGBA(b)
	draw.Draw(changed, b, im, b.Min, draw.Src)
	region := image.Rectangle{Min: mercenaryPoint(b, 258, 805), Max: mercenaryPoint(b, 595, 810)}
	draw.Draw(changed, region, image.White, image.Point{}, draw.Src)
	current := frame
	current.image = changed
	if mercenaryActionStable(action, current) {
		t.Fatal("changed bottom quest could still be selected")
	}
	action.mercenary.quest = 0
	action.point = mercenaryPoint(b, 400, 196)
	if mercenaryActionStable(action, frame) {
		t.Fatal("unsupported seasonal quest could be selected")
	}
}

package bot

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"os"
	"testing"
	"time"
)

func TestMercenaryRecoverySpecificNativeDialogs(t *testing.T) {
	for _, divisor := range []int{1, 2, 4} {
		for _, test := range []struct {
			path string
			want mercenaryRecoveryMethod
		}{{"../../testdata/mercenary-bury.png", mercenaryRecoveryBury}, {"../../testdata/mercenary-revive.png", mercenaryRecoveryRubies},
			{"../../testdata/mercenary-paid-hire.png", mercenaryRecoverySkip}, {"../../testdata/mercenary-dead.png", mercenaryRecoverySkip},
			{"../../testdata/mercenary-after-bury.png", mercenaryRecoverySkip}, {"../../testdata/mercenary-recruitment.png", mercenaryRecoverySkip}} {
			im := mercenaryScaled(t, test.path, divisor)
			if got := mercenaryRecoveryControls(im).method; got != test.want {
				t.Fatalf("%s scale 1/%d method=%d want=%d", test.path, divisor, got, test.want)
			}
		}
	}
}

func TestMercenaryRecoveryNativePriceTraitsAndRebuiltRoster(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	for _, divisor := range []int{1, 2} {
		dead := mercenaryScaled(t, "../../testdata/mercenary-dead.png", divisor)
		row := mercenaryRows(dead)[1]
		card, err := readMercenaryDeadCard(context.Background(), dead, row)
		if err != nil || card.traits != (mercenaryRecoveryTraits{Known: true, Level: 10, RubyBonusPercent: 8}) || card.revive == (image.Point{}) || card.bury == (image.Point{}) {
			t.Fatalf("scale 1/%d dead card=%+v err=%v", divisor, card, err)
		}
		if _, err := readMercenaryDeadCard(context.Background(), dead, mercenaryRows(dead)[0]); err == nil {
			t.Fatal("living mercenary accepted by dead-traits reader")
		}
		prompt, err := readMercenaryRecoveryPrompt(context.Background(), mercenaryScaled(t, "../../testdata/mercenary-revive.png", divisor))
		if err != nil || prompt == nil || prompt.budget != (mercenaryRecoveryBudget{Known: true, Cost: 680, Rubies: 4039}) {
			t.Fatalf("scale 1/%d revive prompt=%+v err=%v", divisor, prompt, err)
		}
		rebuilt, err := readMercenaryObservation(context.Background(), gameFrame{image: mercenaryScaled(t, "../../testdata/mercenary-after-bury.png", divisor)})
		if err != nil || !rebuilt.readable || len(rebuilt.dead) != 0 || len(rebuilt.collect) != 2 || len(rebuilt.running) != 1 || !rebuilt.bottom {
			t.Fatalf("scale 1/%d post-burial roster=%+v err=%v", divisor, rebuilt, err)
		}
		quest, err := readMercenaryObservation(context.Background(), gameFrame{image: mercenaryScaled(t, "../../testdata/mercenary-recruitment.png", divisor)})
		if err != nil || quest.quests[0].reward != "recruitment" || quest.quests[0].duration != 8*time.Hour || chooseMercenaryQuest(quest.quests) != 0 {
			t.Fatalf("scale 1/%d free recruitment=%+v err=%v", divisor, quest.quests, err)
		}
	}
}

func TestMercenaryRecoveryConfirmationRejectsChangedPriceAndWallet(t *testing.T) {
	im := loadTestImage(t, "../../testdata/mercenary-revive.png")
	c := gameContext{known: true, mercenaries: true, mercenaryDialog: true, bounds: im.Bounds()}
	frame := gameFrame{image: im, context: c}
	a := gameAction{frame: frame, point: mercenaryPoint(im.Bounds(), 406, 548), mercenary: mercenaryCommand{step: confirmMercenaryRecovery, recovery: mercenaryRecoveryRubies}}
	if !mercenaryActionStable(a, frame) {
		t.Fatal("unchanged native paid prompt rejected")
	}
	for _, region := range []image.Rectangle{
		{Min: mercenaryPoint(im.Bounds(), 318, 416), Max: mercenaryPoint(im.Bounds(), 683, 460)},
		{Min: mercenaryPoint(im.Bounds(), 39, 303), Max: mercenaryPoint(im.Bounds(), 145, 334)},
	} {
		changed := image.NewRGBA(im.Bounds())
		draw.Draw(changed, changed.Bounds(), im, im.Bounds().Min, draw.Src)
		draw.Draw(changed, region, image.NewUniform(color.Black), image.Point{}, draw.Src)
		frame.image = changed
		if mercenaryActionStable(a, frame) {
			t.Fatalf("changed confirmation region accepted: %v", region)
		}
	}
	frame.image = loadTestImage(t, "../../testdata/mercenary-paid-hire.png")
	if mercenaryActionStable(a, frame) {
		t.Fatal("paid Hire accepted as revive")
	}
}

func TestMercenaryRecoveryRequiresTheExpectedPrompt(t *testing.T) {
	paid := loadTestImage(t, "../../testdata/mercenary-revive.png")
	b := paid.Bounds()
	frame := gameFrame{image: paid, context: gameContext{known: true, mercenaries: true, mercenaryDialog: true, bounds: b}}
	for _, step := range []mercenaryStep{confirmMercenaryRecovery, cancelMercenaryRecovery} {
		a := gameAction{frame: frame, point: mercenaryPoint(b, 406, 548), mercenary: mercenaryCommand{step: step, recovery: mercenaryRecoveryBury}}
		if step == cancelMercenaryRecovery {
			a.point = mercenaryPoint(b, 594, 548)
		}
		if mercenaryActionStable(a, frame) {
			t.Fatalf("step %d for burial passed on paid revival", step)
		}
	}

	// Identical controls do not make No a safe escape from an unknown prompt.
	unknown := image.NewRGBA(b)
	draw.Draw(unknown, b, paid, b.Min, draw.Src)
	message := image.Rectangle{Min: mercenaryPoint(b, 310, 406), Max: mercenaryPoint(b, 690, 470)}
	draw.Draw(unknown, message, image.White, image.Point{}, draw.Src)
	frame.image = unknown
	if c, err := recognizedGame(unknown); err != nil || c.known {
		t.Fatalf("changed dialog exposed a background control: %+v %v", c, err)
	}
	if _, ok, err := navigationControl(frame, navigationRecovery); err != nil || ok {
		t.Fatalf("declined a changed dialog after interruption: ok=%v err=%v", ok, err)
	}
}

func TestMercenaryRecoveryChecksEachButtonAtItsTarget(t *testing.T) {
	for _, tc := range []struct {
		file   string
		method mercenaryRecoveryMethod
	}{
		{"mercenary-revive.png", mercenaryRecoveryRubies},
		{"mercenary-bury.png", mercenaryRecoveryBury},
	} {
		for _, divisor := range []int{1, 2} {
			frame := mercenaryScaled(t, "../../testdata/"+tc.file, divisor)
			b := frame.Bounds()
			yes, no := mercenaryPoint(b, 406, 548), mercenaryPoint(b, 594, 548)
			ctx := gameContext{known: true, mercenaries: true, mercenaryDialog: true, bounds: b}
			original := gameFrame{image: frame, context: ctx}
			if p, ok, err := navigationControl(original, navigationRecovery); err != nil || !ok || p != no {
				t.Fatalf("%s /%d: expected the native No button, got %v, %v", tc.file, divisor, p, err)
			}
			// Preserve the message and both captions. Only their locations change.
			half := image.Pt(100/divisor, 50/divisor)
			left, right := image.Rectangle{Min: yes.Sub(half), Max: yes.Add(half)}, image.Rectangle{Min: no.Sub(half), Max: no.Add(half)}
			changed := image.NewRGBA(b)
			draw.Draw(changed, b, frame, b.Min, draw.Src)
			// Shift No without moving Yes. Both words are still on the same row.
			draw.Draw(changed, right, image.White, image.Point{}, draw.Src)
			draw.Draw(changed, right.Sub(image.Pt(100/divisor, 0)), frame, right.Min, draw.Src)
			if _, ok, _ := navigationControl(gameFrame{image: changed, context: ctx}, navigationRecovery); ok {
				t.Errorf("%s /%d: navigation accepted a displaced No button", tc.file, divisor)
			}
			draw.Draw(changed, b, frame, b.Min, draw.Src)
			draw.Draw(changed, left, frame, right.Min, draw.Src)
			draw.Draw(changed, right, frame, left.Min, draw.Src)
			swapped := gameFrame{image: changed, context: ctx}
			if _, ok, _ := navigationControl(swapped, navigationRecovery); ok {
				t.Errorf("%s /%d: navigation accepted a swapped Yes and No", tc.file, divisor)
			}
			if c, err := recognizedGame(changed); err != nil || c.known {
				t.Errorf("%s /%d: swapped buttons yielded an actionable screen: %+v %v", tc.file, divisor, c, err)
			}
			for _, step := range []mercenaryStep{confirmMercenaryRecovery, cancelMercenaryRecovery} {
				a := gameAction{frame: original, point: yes, mercenary: mercenaryCommand{step: step, recovery: tc.method}}
				wrong := no
				if step == cancelMercenaryRecovery {
					a.point, wrong = no, yes
				}
				if !mercenaryActionStable(a, original) || mercenaryActionStable(a, swapped) {
					t.Errorf("%s /%d: step %d did not require the original button", tc.file, divisor, step)
				}
				a.point = wrong
				if mercenaryActionStable(a, original) {
					t.Errorf("%s /%d: step %d accepted the opposite button", tc.file, divisor, step)
				}
			}
		}
	}
}

func TestMercenaryRecoveryTraitsRequireKnownBonus(t *testing.T) {
	for _, test := range []struct {
		level, bonus string
		want         mercenaryRecoveryTraits
	}{{"Demigod + 2", "+8% rubies from quests", mercenaryRecoveryTraits{Known: true, Level: 10, RubyBonusPercent: 8}},
		{"Rookie", "+7.5% gold from\r\nquests", mercenaryRecoveryTraits{Known: true, Level: 2}},
		{"Noob", "+20% recruitment quest speed", mercenaryRecoveryTraits{Known: true, Level: 1}},
		{"Demigod + 12", "Extra lives: 2", mercenaryRecoveryTraits{Known: true, Level: 20, ExtraLives: 2}}} {
		got, ok := parseMercenaryTraits(test.level, test.bonus)
		if !ok || got != test.want {
			t.Fatalf("level=%q bonus=%q got=%+v ok=%t", test.level, test.bonus, got, ok)
		}
	}
	for _, test := range [][2]string{{"Demigod +", "+8% rubies from quests"}, {"Demigod", ""}, {"Demigod", "+8% unknown bonus"},
		{"Demigod", "Extra lives: ?"}, {"Demigod", "Extra lives: 7"}, {"Demigod", "+8000% rubies from quests"}, {"Demigod + 1", "+0% rubies from quests"}} {
		if got, ok := parseMercenaryTraits(test[0], test[1]); ok || got.Known {
			t.Fatalf("unreadable traits accepted: %v -> %+v", test, got)
		}
	}
}

func TestMercenaryRecoveryUnreadableDeadTraitsRemainDeferred(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	for _, divisor := range []int{1, 2, 4} {
		dead := mercenaryScaled(t, "../../testdata/mercenary-dead.png", divisor)
		row := mercenaryRows(dead)[1]
		if divisor != 4 {
			// An obscured bonus must not be interpreted as a card without ruby
			// bonuses or remaining lives, even when its level is readable.
			obscured := image.NewRGBA(dead.Bounds())
			draw.Draw(obscured, obscured.Bounds(), dead, dead.Bounds().Min, draw.Src)
			w, h := dead.Bounds().Dx(), dead.Bounds().Dy()
			region := image.Rect(w*92/1000, row.Y+h*20/1000, w*220/1000, row.Y+h*60/1000)
			draw.Draw(obscured, region, image.NewUniform(color.Black), image.Point{}, draw.Src)
			dead = obscured
		}
		// At 640x360, accept only the true traits or a safe refusal; do not
		// require OCR to keep failing if recognition improves.
		card, err := readMercenaryDeadCard(context.Background(), dead, row)
		if divisor == 4 && err == nil {
			if card.traits != (mercenaryRecoveryTraits{Known: true, Level: 10, RubyBonusPercent: 8}) {
				t.Fatalf("misread small dead card=%+v", card)
			}
			continue
		}
		if err == nil || card.traits.Known || card.revive != (image.Point{}) || card.bury != (image.Point{}) {
			t.Fatalf("scale 1/%d ambiguous dead card=%+v err=%v", divisor, card, err)
		}
	}
}

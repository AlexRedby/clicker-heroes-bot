package ancientcalc

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

const testSaveJSON = `{"heroSouls":"123.5","heroSoulsSacrificed":4,"highestFinishedZonePersist":"42","ancientSoulsTotal":7,"numWorldResets":"3","transcendent":true,"ancients":{"ancients":{"1":{"level":"2","spentHeroSouls":"9"}}},"outsiders":{"outsiders":{"1":{"level":0}}}}`

func encodeModernSave(t *testing.T, raw bool) []byte {
	t.Helper()
	var b bytes.Buffer
	var w io.WriteCloser
	if raw {
		w, _ = flate.NewWriter(&b, flate.DefaultCompression)
	} else {
		w = zlib.NewWriter(&b)
	}
	if _, err := w.Write([]byte(testSaveJSON)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	header := "7a990d405d2c6fb93aa8fbb0ec1a3b23"
	if raw {
		header = "7e8bb5a89f2842ac4af01b3b7e228592"
	}
	return []byte(header + base64.StdEncoding.EncodeToString(b.Bytes()))
}

func TestDecodeAncientSaveModernFormats(t *testing.T) {
	for _, raw := range []bool{false, true} {
		save, err := decodeAncientSave(context.Background(), encodeModernSave(t, raw))
		if err != nil {
			t.Fatal(err)
		}
		if save.HeroSouls != "123.5" || save.Ancients.Ancients["1"].Level != "2" || save.Ancients.Ancients["1"].SpentHeroSouls != "9" {
			t.Fatalf("decoded save: %+v", save)
		}
	}
}

func TestDecodeAncientSaveLegacySprinkle(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(testSaveJSON))
	var noisy bytes.Buffer
	for _, c := range encoded {
		noisy.WriteByte(byte(c))
		noisy.WriteByte('x')
	}
	clean := []byte(encoded)
	h := md5.Sum(append(clean, []byte("af0ik392jrmt0nsfdghy0")...))
	exported := append(noisy.Bytes(), []byte("Fe12NAfA3R6z4k0z"+hex.EncodeToString(h[:]))...)
	if _, err := decodeAncientSave(context.Background(), exported); err != nil {
		t.Fatal(err)
	}
	exported[len(exported)-1] ^= 1
	if _, err := decodeAncientSave(context.Background(), exported); err == nil {
		t.Fatal("bad legacy checksum accepted")
	}
}

func TestDecodeAncientSaveRejectsMalformedAndCancelled(t *testing.T) {
	cases := [][]byte{
		[]byte("{}"),
		[]byte("7a990d405d2c6fb93aa8fbb0ec1a3b23!!!!"),
		[]byte(`{"heroSouls":1,"heroSoulsSacrificed":1,"highestFinishedZonePersist":1,"ancientSoulsTotal":1,"ancients":{"ancients":null},"outsiders":{"outsiders":{}}}`),
	}
	for _, input := range cases {
		if _, err := decodeAncientSave(context.Background(), input); err == nil {
			t.Fatalf("malformed save accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := decodeAncientSave(ctx, encodeModernSave(t, false))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

type cancelAfterInitialCheck struct {
	context.Context
	err   error
	done  chan struct{}
	calls int
}

func (c *cancelAfterInitialCheck) Done() <-chan struct{} {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	return c.done
}
func (c *cancelAfterInitialCheck) Err() error {
	if c.calls < 2 {
		return nil
	}
	return c.err
}

func TestDecodeAncientSaveCancellationDuringInflate(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "canceled", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, raw := range []bool{false, true} {
				ctx := &cancelAfterInitialCheck{Context: context.Background(), err: tc.err, done: make(chan struct{})}
				close(ctx.done)
				_, err := decodeAncientSave(ctx, encodeModernSave(t, raw))
				if !errors.Is(err, tc.err) {
					t.Fatalf("raw=%t: cancellation error = %v", raw, err)
				}
			}
		})
	}
}

func TestInflateAncientSaveRejectsMalformedCompressed(t *testing.T) {
	for _, raw := range []bool{false, true} {
		_, err := inflateAncientSave(context.Background(), []byte{0, 0, 0, 0}, raw)
		if err == nil || err.Error() != "invalid compressed save" {
			t.Fatalf("raw=%t: malformed compressed save error = %v", raw, err)
		}
	}
}

func TestDecodedSaveSharesExportAcrossIndependentReaders(t *testing.T) {
	data := receiptFixture(t, false, func(s map[string]any) {
		s["achievements"] = map[string]bool{"7": true}
		s["autoclickers"], s["rubies"] = 3, 42
		s["heroCollection"] = "invalid roster"
		s["items"] = "invalid inventory"
	})
	// The digest includes bytes the envelope decoder accepts as decoration.
	data = append([]byte(" \ufeff"), data...)
	data = append(data, '\n')
	wantHash := fmt.Sprintf("%x", sha256.Sum256(data))
	ctx := t.Context()
	decoded := DecodeSave(ctx, data)
	clear(data)

	if got := decoded.SaveHash(); got != wantHash {
		t.Fatalf("save hash %q, want %q", got, wantHash)
	}
	if s, err := decoded.ReadAchievementState(ctx); err != nil || !s.Earned[7] {
		t.Fatalf("achievement ownership: %v, %v", s.Earned, err)
	}
	if s, err := decoded.ReadRubyState(ctx); err != nil || s.Rubies != 42 || s.AutoClickers != 3 {
		t.Fatalf("ruby wallet: %v, %v", s, err)
	}
	if p, err := decoded.PlanStartup(ctx); !errors.Is(err, ErrHeroSetupUnsupported) || p.PassiveReady {
		t.Fatalf("invalid startup roster: %v, %v", p, err)
	}
	if p, err := decoded.CalculateGilds(ctx, "0"); err == nil || !p.PreviewOnly {
		t.Fatalf("invalid gild roster: %v, %v", p, err)
	}
	if _, err := decoded.PreviewRelics(ctx); err == nil {
		t.Fatal("invalid inventory accepted")
	}
	if s, err := decoded.ReadAscensionState(ctx); err != nil || s.SaveHash != wantHash {
		t.Fatalf("Ascension facts hash: %q, %v", s.SaveHash, err)
	}
	if s, err := decoded.ReadTranscensionState(ctx); err != nil || s.SaveHash != wantHash {
		t.Fatalf("Transcension facts hash: %q, %v", s.SaveHash, err)
	}
	if p, err := decoded.PreviewTranscension(ctx); err != nil || p.SaveHash != wantHash {
		t.Fatalf("Transcension preview hash: %q, %v", p.SaveHash, err)
	}
	if p, err := decoded.Calculate(ctx, "0", 1, false); err != nil || len(p.Rows) == 0 {
		t.Fatalf("Ancient allocation: %v", err)
	}
}

func TestDecodedSaveErrorsAndCancellation(t *testing.T) {
	ctx := t.Context()
	for _, decoded := range []*DecodedSave{nil, {}, DecodeSave(ctx, nil), DecodeSave(ctx, []byte("invalid"))} {
		if _, err := decoded.ReadAchievementState(ctx); err == nil {
			t.Fatal("invalid decoded export returned achievement facts")
		}
	}
	data := encodeModernSave(t, true)
	decoded := DecodeSave(ctx, data)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := decoded.ReadRubyState(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
	if _, err := DecodeSave(canceled, data).PreviewRelics(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled decode: %v", err)
	}
	if _, err := decoded.decodeAncientSave(ctx); err != nil {
		t.Fatalf("canceled read contaminated the shared export: %v", err)
	}
}

func TestDecodedSavePreservesEmptyPayloadValidation(t *testing.T) {
	var compressed bytes.Buffer
	if err := zlib.NewWriter(&compressed).Close(); err != nil {
		t.Fatal(err)
	}
	data := []byte("7a990d405d2c6fb93aa8fbb0ec1a3b23" + base64.StdEncoding.EncodeToString(compressed.Bytes()))
	decoded := DecodeSave(t.Context(), data)
	if _, err := decoded.PlanStartup(t.Context()); err == nil || err.Error() != "hero setup payload is not complete JSON" {
		t.Fatalf("startup validation: %v", err)
	}
	if _, err := decoded.ReadAchievementState(t.Context()); err == nil || err.Error() != "invalid achievement save JSON object" {
		t.Fatalf("achievement validation: %v", err)
	}
}

// Model one compressed export used for Ascension and a Transcension receipt.
// Both paths include decompression, validation and the same calculations.
func BenchmarkSaveReaders(b *testing.B) {
	data, err := os.ReadFile("testdata/prestige-save.txt")
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"standalone", "shared"} {
		b.Run(mode, func(b *testing.B) {
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				var save *DecodedSave
				read := func() *DecodedSave {
					if save == nil || mode == "standalone" {
						save = DecodeSave(ctx, data)
					}
					return save
				}
				if _, err := read().ReadAscensionState(ctx); err != nil {
					b.Fatal(err)
				}
				if _, err := read().ReadTranscensionState(ctx); err != nil {
					b.Fatal(err)
				}
				if _, err := read().PreviewTranscension(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckMaxRunes(t *testing.T) {
	t.Parallel()
	exact := strings.Repeat("猫", MaxTitleRunes)
	if err := CheckMaxRunes("title", "  "+exact+"  ", MaxTitleRunes); err != nil {
		t.Fatalf("expected exact boundary (%d runes) to pass, got %v", MaxTitleRunes, err)
	}
	over := strings.Repeat("猫", MaxTitleRunes+1)
	err := CheckMaxRunes("title", over, MaxTitleRunes)
	if !errors.Is(err, ErrFieldTooLong) {
		t.Fatalf("expected ErrFieldTooLong for %d runes, got %v", MaxTitleRunes+1, err)
	}
	if !strings.Contains(err.Error(), "title") || !strings.Contains(err.Error(), "200") {
		t.Fatalf("expected field name and limit in error message, got %q", err.Error())
	}
}

func TestCheckMaxBytes(t *testing.T) {
	t.Parallel()
	if err := CheckMaxBytes("text", strings.Repeat("a", 16), 16); err != nil {
		t.Fatalf("expected exact byte limit to pass, got %v", err)
	}
	if err := CheckMaxBytes("text", strings.Repeat("a", 17), 16); !errors.Is(err, ErrFieldTooLong) {
		t.Fatalf("expected ErrFieldTooLong, got %v", err)
	}
}

func TestClipRunesAndBytes(t *testing.T) {
	t.Parallel()
	if got, clipped := ClipRunes("你好世界", 4); clipped || got != "你好世界" {
		t.Fatalf("unexpected clip at exact boundary: got=%q clipped=%v", got, clipped)
	}
	got, clipped := ClipRunes("你好世界！", 4)
	if !clipped || got != "你好世界…" {
		t.Fatalf("unexpected rune clip: got=%q clipped=%v", got, clipped)
	}

	s := strings.Repeat("中", 10) // 30 bytes
	clippedBytes, ok := ClipBytes(s, 10)
	if !ok || !utf8.ValidString(clippedBytes) || !strings.HasSuffix(clippedBytes, "…") {
		t.Fatalf("expected valid UTF-8 clipped string, got %q (ok=%v)", clippedBytes, ok)
	}
	if gotTrimmed := strings.TrimSuffix(clippedBytes, "…"); len(gotTrimmed) > 10 {
		t.Fatalf("clipped prefix exceeded 10 bytes: %d", len(gotTrimmed))
	}
}

func TestSanitizeAgentAvatar(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x*37 + y*73) % 256),
				G: uint8((x*53 + y*19) % 256),
				B: uint8((x*11 ^ y*97) % 256),
				A: 255,
			})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	validPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	if len(validPNG) <= MaxTitleRunes {
		t.Fatalf("expected PNG data URL > %d runes, got %d", MaxTitleRunes, len(validPNG))
	}

	cases := []struct {
		name    string
		avatar  string
		wantErr bool
	}{
		{"empty", "", false},
		{"builtin_path", "/avatars/family/opus55.webp", false},
		{"valid_png_data_url", validPNG, false},
		{"svg_data_url", "data:image/svg+xml,<svg/>", true},
		{"uppercase_data_svg", "DATA:image/svg+xml,<svg/>", true},
		{"corrupt_png_data_url", "data:image/png;base64,AAAA", true},
		{"oversized_data_url", "data:image/png;base64," + strings.Repeat("A", MaxAgentAvatarBytes+32), true},
		{"oversized_plain_path", strings.Repeat("a", MaxTitleRunes+1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SanitizeAgentAvatar(tc.avatar)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
		})
	}
}

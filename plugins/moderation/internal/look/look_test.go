package look

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// poster 是一张带二维码的海报，at 是二维码的位置和大小。
func poster(t *testing.T, w, h int, text string, at image.Rectangle) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{250, 240, 200, 255}), image.Point{}, draw.Src)
	if text != "" {
		code, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, at.Dx(), at.Dy(), nil)
		if err != nil {
			t.Fatal(err)
		}
		draw.Draw(img, at, code, image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpen(t *testing.T) {
	const want = "https://t.me/+AbCdEf"
	for name, path := range map[string]string{
		"整张都是":  poster(t, 400, 400, want, image.Rect(0, 0, 400, 400)),
		"海报的角落": poster(t, 2400, 3200, want, image.Rect(1900, 2700, 2300, 3100)),
	} {
		p, err := Open(path)
		if err != nil || !slices.Contains(p.Codes, want) {
			t.Errorf("%s：应认出二维码：%v %v", name, p.Codes, err)
			continue
		}
		if small, err := p.DataURL(); err != nil || !strings.HasPrefix(small, "data:image/jpeg;base64,") || len(small) > 1<<20 {
			t.Errorf("%s：给模型看的图片不对：%d %v", name, len(small), err)
		}
	}
	if p, err := Open(poster(t, 300, 200, "", image.Rectangle{})); err != nil || len(p.Codes) != 0 {
		t.Errorf("没有二维码：%v %v", p.Codes, err)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	if err := os.WriteFile(bad, []byte("不是图片"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); err == nil {
		t.Error("坏文件应返回错误")
	}
}

func TestTooLarge(t *testing.T) {
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewGray(image.Rect(0, 0, 6000, 6000))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "big.png")
	if err := os.WriteFile(path, big.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrTooLarge) {
		t.Errorf("应说太大：%v", err)
	}
}

package redact

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

func TestGIFStripsMetadataWithoutChangingAnimation(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	a := image.NewPaletted(image.Rect(0, 0, 2, 1), palette)
	b := image.NewPaletted(image.Rect(0, 0, 2, 1), palette)
	a.SetColorIndex(0, 0, 1)
	b.SetColorIndex(1, 0, 1)
	var animation bytes.Buffer
	if err := gif.EncodeAll(&animation, &gif.GIF{
		Image: []*image.Paletted{a, b}, Delay: []int{20, 30}, LoopCount: 3,
		Disposal: []byte{gif.DisposalBackground, gif.DisposalPrevious},
	}); err != nil {
		t.Fatal(err)
	}
	plain := animation.Bytes()
	data := append([]byte(nil), plain[:len(plain)-1]...)
	data = append(data, "\x21\xfe\x08GPS=home\x00\x21\xff\x0bXMP DataXMP\x06camera\x00\x3btrailing private text"...)
	got, mime, ext, err := Media(data)
	if err != nil || mime != "image/gif" || ext != ".gif" || !bytes.Equal(got, plain) {
		t.Fatalf("应去掉附加文字而不改变帧、延时或循环：%q %q %v\n%x", mime, ext, err, got)
	}
	incomplete := append(append([]byte(nil), plain[:len(plain)-1]...), "\x21\xfe\x08GPS=home"...)
	if got, _, _, err := Media(incomplete); !errors.Is(err, ErrFormat) || len(got) != 0 {
		t.Fatalf("不能把读不完的元数据当作已经清洗：%q %v", got, err)
	}
}
